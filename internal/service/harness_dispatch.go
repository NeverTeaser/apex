package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/service/turn"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (s *HubService) isHarnessRunActive(runID string) bool {
	if runID == "" {
		return false
	}
	s.harnessMu.Lock()
	_, ok := s.harnessCancels[runID]
	s.harnessMu.Unlock()
	return ok
}

func (s *HubService) cancelHarnessRun(ctx context.Context, runID string) bool {
	if runID == "" {
		return false
	}
	s.harnessMu.Lock()
	cancel, ok := s.harnessCancels[runID]
	s.harnessMu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
	if s.redis != nil {
		_ = s.redis.PublishCancel(ctx, runID)
	}
	return ok
}

// OpenRunRequest dispatches a synchronous/streaming request to either the in-process stateless
// harness engine (for HarnessAgents) or the remote AX sandbox bridge tunnel.
func (s *HubService) OpenRunRequest(ctx context.Context, atespace, taskName string, msg protocol.DownlinkMessage) (chan protocol.BridgeEvent, func(), error) {
	ns := s.normalizeAtespace(atespace)
	if s.harness != nil {
		if ha, err := s.getHarnessAgent(ctx, ns, taskName); err == nil && ha != nil {
			evCh, cleanup := s.hub.RegisterLocalRequest(msg.ReqID)
			s.startHarnessRun(ctx, *ha, msg)
			return evCh, cleanup, nil
		}
	}
	return s.hub.OpenRequest(ns, taskName, msg)
}

// DispatchAsyncRun dispatches an async request to either the in-process harness engine or AX bridge.
func (s *HubService) DispatchAsyncRun(ctx context.Context, atespace, taskName string, msg protocol.DownlinkMessage) error {
	ns := s.normalizeAtespace(atespace)
	if s.harness != nil {
		if ha, err := s.getHarnessAgent(ctx, ns, taskName); err == nil && ha != nil {
			s.startHarnessRun(ctx, *ha, msg)
			return nil
		}
	}
	return s.hub.DispatchAsync(ns, taskName, msg)
}

func (s *HubService) startHarnessRun(callerCtx context.Context, ha domain.HarnessAgent, dl protocol.DownlinkMessage) {
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(callerCtx), 20*time.Minute)
	s.harnessMu.Lock()
	s.harnessCancels[dl.ReqID] = cancel
	s.harnessMu.Unlock()

	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer func() {
			cancel()
			s.harnessMu.Lock()
			delete(s.harnessCancels, dl.ReqID)
			s.harnessMu.Unlock()
		}()
		s.executeHarnessTurn(runCtx, ha, dl)
	}()
}

func (s *HubService) resolveDirectModelConfig(ctx context.Context, ha domain.HarnessAgent, sessionModelConfigID, overrideModel, overrideEffort string) (bridgecfg.ModelConfig, string, string, string) {
	mcID := cmp.Or(strings.TrimSpace(sessionModelConfigID), strings.TrimSpace(ha.ModelConfigID))
	var mc *domain.ModelConfig
	if mcID != "" && s.meta != nil {
		if cand, err := s.meta.GetModelConfig(ctx, mcID); err == nil && cand != nil && s.canBindTenantResource(ha.Atespace, cand.TenantID, cand.IsShared) {
			mc = cand
		}
	}
	if mc == nil && s.meta != nil {
		if list, err := s.meta.ListModelConfigs(ctx); err == nil {
			for i := range list {
				if list[i].IsDefault && s.canBindTenantResource(ha.Atespace, list[i].TenantID, list[i].IsShared) {
					mc = &list[i]
					break
				}
			}
		}
	}
	baseURL := s.cfg.DefaultAIBaseURL
	modelName := cmp.Or(strings.TrimSpace(overrideModel), strings.TrimSpace(ha.Model), s.cfg.DefaultModel)
	proto, hdrName, hdrPrefix, secName, secKey := "openai-completions", "Authorization", "Bearer ", s.cfg.DefaultSecret, "api-key"
	ctxWin, maxTok := 131072, 16384
	var reasoning *bool
	reasoningEffort := ""
	if mc != nil {
		baseURL = defaultStr(mc.BaseURL, baseURL)
		modelName = cmp.Or(strings.TrimSpace(overrideModel), strings.TrimSpace(ha.Model), mc.ModelID, modelName)
		proto = defaultStr(mc.APIProtocol, proto)
		hdrName, hdrPrefix = resolveAuthHeader("", mc.HeaderName, mc.HeaderPrefix, true)
		secName = defaultStr(mc.SecretName, secName)
		if mc.ContextWindow > 0 {
			ctxWin = mc.ContextWindow
		}
		if mc.MaxTokens > 0 {
			maxTok = mc.MaxTokens
		}
		r := mc.Reasoning
		reasoning = &r
		reasoningEffort = strings.TrimSpace(mc.ReasoningEffort)
	}
	reasoningEffort = cmp.Or(strings.TrimSpace(overrideEffort), strings.TrimSpace(ha.ReasoningEffort), reasoningEffort)
	// INV-H4: resolve real API key directly from secret store in memory only; never persist to Redis.
	apiKey := ""
	if s.secrets != nil && secName != "" {
		if v, err := s.secrets.GetCredentialSecret(ctx, "default", secName, secKey); err == nil {
			apiKey = v
		}
	}
	authMode := pick(strings.EqualFold(hdrName, "x-api-key"), "x-api-key", "bearer")
	return bridgecfg.ModelConfig{
		BaseURL:           baseURL,
		APIKey:            apiKey,
		Model:             modelName,
		Protocol:          proto,
		AuthHeaderMode:    authMode,
		ContextWindow:     ctxWin,
		MaxTokens:         maxTok,
		ReasoningOverride: reasoning,
		ReasoningEffort:   reasoningEffort,
	}, modelName, hdrName, hdrPrefix
}

func (s *HubService) resolveHarnessSkillsAndMCP(ctx context.Context, ha domain.HarnessAgent, dl protocol.DownlinkMessage) ([]harness.SkillDoc, []protocol.BridgeRuntimeMCPServer) {
	var skills []harness.SkillDoc
	if len(dl.SessionSkills) > 0 {
		for _, sk := range dl.SessionSkills {
			skills = append(skills, harness.SkillDoc{Name: sk.Name, Content: sk.Content, BundleURL: sk.BundleURL})
		}
	} else if len(ha.SkillIDs) > 0 && s.meta != nil {
		sm := s.fetchSkillsByIDs(ctx, ha.SkillIDs)
		for _, sid := range ha.SkillIDs {
			if sk, ok := sm[strings.TrimSpace(sid)]; ok && s.canBindTenantResource(ha.Atespace, sk.TenantID, sk.IsShared) {
				skills = append(skills, harness.SkillDoc{Name: sk.Slug, Description: sk.Description, Content: sk.Content, BundleURL: s.SkillBundleDownloadURL(sk.BundleURL)})
			}
		}
	}

	var mcps []protocol.BridgeRuntimeMCPServer
	if len(dl.SessionMCPServers) > 0 {
		mcps = dl.SessionMCPServers
	} else {
		if len(ha.MCPBindings) > 0 && s.meta != nil {
			ids := make([]string, 0, len(ha.MCPBindings))
			for _, b := range ha.MCPBindings {
				ids = append(ids, b.MCPID)
			}
			mm := s.fetchMCPServersByIDs(ctx, ids)
			for _, b := range ha.MCPBindings {
				if m, ok := mm[strings.TrimSpace(b.MCPID)]; ok && m.Enabled && s.canBindTenantResource(ha.Atespace, m.TenantID, m.IsShared) {
					if srv, okSrv := s.buildDirectMCPServer(ctx, m, intersectAllowlists(m.DefaultAllowedTools, b.AllowedTools)); okSrv {
						mcps = append(mcps, srv)
					}
				}
			}
		}
		if extra := parseHarnessMCPJSON(ha.MCPJSON); len(extra) > 0 {
			mcps = append(mcps, extra...)
		}
	}
	return skills, mcps
}

func (s *HubService) buildDirectMCPServer(ctx context.Context, m domain.MCPServer, allowed []string) (protocol.BridgeRuntimeMCPServer, bool) {
	tr := strings.ToLower(strings.TrimSpace(m.Transport))
	if tr != "http" && tr != "sse" {
		return protocol.BridgeRuntimeMCPServer{}, false
	}
	ep := strings.TrimSpace(m.Endpoint)
	if ep == "" {
		return protocol.BridgeRuntimeMCPServer{}, false
	}
	hdrs := s.buildMCPHeaders(ctx, m, nil, false)
	return protocol.BridgeRuntimeMCPServer{
		Slug:         m.Slug,
		Transport:    tr,
		Endpoint:     ep,
		Headers:      hdrs,
		AllowedTools: allowed,
	}, true
}

func (s *HubService) executeHarnessTurn(ctx context.Context, ha domain.HarnessAgent, dl protocol.DownlinkMessage) {
	ns, sid, reqID := ha.Atespace, defaultStr(dl.SessionID, "default"), dl.ReqID

	// Session config overrides and persisted compaction state resolved cleanly from store.
	var sessModelCfgID, sessSysPrompt, sessSysPromptMode, sessEffort, compactionSummary string
	var sessCollabEnabled *bool
	var sessCollabAllowed []string
	var compactedBefore *time.Time
	var sessMaxSteps int
	if scStore, ok := s.meta.(sessionConfigStore); ok {
		if sc, err := scStore.GetSessionConfig(ctx, ns, ha.Name, sid); err == nil && sc != nil {
			sessModelCfgID, sessSysPrompt, sessSysPromptMode, sessEffort, sessMaxSteps = sc.ModelConfigID, sc.SystemPrompt, sc.SystemPromptMode, sc.ReasoningEffort, sc.MaxSteps
			sessCollabEnabled, sessCollabAllowed = sc.CollabEnabled, sc.CollabAllowedAgents
			compactionSummary, compactedBefore = sc.CompactionSummary, sc.CompactedBefore
		}
	}
	sessSysPrompt = cmp.Or(strings.TrimSpace(dl.SessionSystemPrompt), strings.TrimSpace(sessSysPrompt))
	sessSysPromptMode = cmp.Or(strings.TrimSpace(dl.SessionSystemPromptMode), strings.TrimSpace(sessSysPromptMode))
	if dl.SessionCollabEnabled != nil {
		sessCollabEnabled = dl.SessionCollabEnabled
	}
	if len(dl.SessionCollabAllowedAgents) > 0 {
		sessCollabAllowed = dl.SessionCollabAllowedAgents
	}
	effectiveEffort := cmp.Or(strings.TrimSpace(dl.ReasoningEffort), strings.TrimSpace(sessEffort))

	// Load transcript history directly from PostgreSQL without touching disk; fetch slightly more
	// than ContextMaxTurns*2 so pre-turn auto-compaction can summarize older messages cleanly.
	var history []domain.TranscriptMessage
	if s.meta != nil {
		maxMsgs := max(ha.ContextMaxTurns*2+20, 120)
		if msgs, err := s.meta.ListTranscript(ctx, ns, ha.Name, sid, maxMsgs); err == nil {
			history = msgs
		}
	}

	var onCompacted func(summary string, cursor time.Time)
	if cs, ok := s.meta.(sessionCompactionStore); ok {
		onCompacted = func(summary string, cursor time.Time) {
			cctx, ccancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer ccancel()
			_ = cs.SaveSessionCompaction(cctx, ns, ha.Name, sid, summary, cursor)
		}
	}

	modelCfg, modelName, hdrName, hdrPrefix := s.resolveDirectModelConfig(ctx, ha, sessModelCfgID, dl.Model, effectiveEffort)
	skills, mcps := s.resolveHarnessSkillsAndMCP(ctx, ha, dl)

	var memLoader func(context.Context, string) (string, error)
	if ms, ok := s.meta.(memoryStore); ok {
		memLoader = func(lctx context.Context, readKey string) (string, error) {
			bodies, err := ms.ReadMemoryBodies(lctx, []string{readKey})
			if err != nil {
				return "", err
			}
			return bodies[readKey], nil
		}
	}

	// Delta write throttling: keep full event list + active turn in memory, only persist coarse events to PG.
	var evMu sync.Mutex
	var allEvents []domain.RunEventRecord
	var localSeq int
	var finalized bool
	var lastLiveSync time.Time
	turnEntry := &cachedRunTurn{createdUnix: time.Now().UnixNano(), lastActivity: time.Now().UTC(), tb: NewTurnBuilder(harness.RunnerName)}
	s.activeTurnCache.Set(reqID, turnEntry, 20*time.Minute)

	emit := func(ev protocol.BridgeEvent) {
		ev.Task, ev.Atespace, ev.ReqID = ha.Name, ns, reqID
		if ev.SessionID == "" {
			ev.SessionID = sid
		}
		if ev.Runner == "" {
			ev.Runner = harness.RunnerName
		}
		now := time.Now().UTC()
		ev.Timestamp = now

		persistStatus, _ := ev.Meta["persist"].(bool)
		isCoarse := (ev.Type != protocol.EventDelta && ev.Type != protocol.EventThinking && ev.Type != protocol.EventStatus && ev.Type != protocol.EventToolOutput) || (ev.Type == protocol.EventStatus && persistStatus)
		evMu.Lock()
		localSeq++
		seq := localSeq
		if isCoarse && s.meta != nil {
			if dbSeq, err := s.meta.AppendRunEvent(ctx, reqID, ev); err == nil && dbSeq > 0 {
				seq = max(seq, dbSeq)
				localSeq = seq
			} else if err != nil {
				s.log.Warn("harness append run_event failed", "run_id", reqID, "type", ev.Type, "error", err)
			}
		}
		attachEventSeq(&ev, seq)
		allEvents = append(allEvents, domain.RunEventRecord{RunID: reqID, Seq: seq, EventType: ev.Type, Event: ev, CreatedAt: now})
		isTerm := ev.Type == protocol.EventDone || ev.Type == protocol.EventError
		shouldFinalize := isTerm && !finalized
		if shouldFinalize {
			finalized = true
		}
		eventsCopy := slices.Clone(allEvents)
		evMu.Unlock()

		var liveSnap *runLiveSnapshot
		turnEntry.mu.Lock()
		turnEntry.tb.Apply(ev)
		turnEntry.lastSeq = max(turnEntry.lastSeq, seq)
		turnEntry.lastActivity = now
		if isTerm {
			snap := turnEntry.tb.Snapshot(now)
			durMs := max(int64(0), now.UnixNano()-turnEntry.createdUnix) / int64(time.Millisecond)
			stepSum := turn.SummarizeTurn(snap.Steps, snap.Artifacts, durMs)
			if ev.Summary == "" {
				ev.Summary = stepSum
			}
			if ev.DurationMs == 0 {
				ev.DurationMs = durMs
			}
			meta := maps.Clone(ev.Meta)
			if meta == nil {
				meta = map[string]any{}
			}
			meta["step_summary"] = stepSum
			ev.Meta = meta
		} else if s.redis != nil && (ev.Type == protocol.EventDelta || ev.Type == protocol.EventThinking) && now.Sub(lastLiveSync) >= 1500*time.Millisecond {
			lastLiveSync = now
			snap := turnEntry.tb.Snapshot(now)
			liveSnap = buildLiveRunSnapshot(snap, seq, now)
		}
		turnEntry.mu.Unlock()

		if s.redis != nil {
			if isCoarse {
				if raw, merr := json.Marshal(ev); merr == nil {
					_ = s.redis.AppendRunStream(ctx, reqID, seq, raw, 10*time.Minute)
				}
			}
			if isTerm {
				s.clearLiveRunSnapshot(reqID)
			} else if liveSnap != nil {
				s.saveLiveRunSnapshot(reqID, *liveSnap)
			}
		}
		if ev.Type == protocol.EventApprovalRequest {
			s.recordApprovalRequest(ctx, ev)
		}
		if shouldFinalize && s.meta != nil {
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			if run, err := s.meta.GetRun(fctx, reqID); err == nil && run != nil {
				status, errMsg := "completed", ""
				if ev.Type == protocol.EventError {
					canceled, _ := ev.Meta["canceled"].(bool)
					status, errMsg = pick(canceled, "canceled", "failed"), pick(canceled, defaultStr(ev.Error, "canceled"), ev.Error)
				}
				if _, _, cerr := s.completeRun(fctx, run, eventsCopy, finishRunSpec{
					status: status, errMsg: errMsg, withMetrics: true, appendTranscript: true,
				}); cerr != nil {
					s.log.Warn("harness complete run failed", "run_id", reqID, "status", status, "error", cerr)
				}
			}
			cancel()
		}
		s.emitRunEvent(ev, seq, now)
	}

	maxSteps := cmp.Or(dl.MaxSteps, sessMaxSteps, ha.MaxSteps)
	envMerged := maps.Clone(ha.Env)
	if len(dl.SessionEnv) > 0 {
		if envMerged == nil {
			envMerged = map[string]string{}
		}
		maps.Copy(envMerged, dl.SessionEnv)
	}

	var sbExec harness.SandboxToolExecutor
	if strings.ToLower(strings.TrimSpace(ha.ToolMode)) != "none" {
		sbExec = s.newLazySandboxExecutor(ha)
	}
	approvalTools, deniedTools := mergeHarnessPermissions(ha)
	collabTools, collabHint, collabExec := s.buildHarnessCollabWithSession(ha, dl, sessCollabEnabled, sessCollabAllowed)
	userMsg := dl.Content
	llmAtts, attErr := s.ResolveAttachmentsForLLM(ctx, ns, dl.Attachments)
	if attErr != nil {
		emit(protocol.BridgeEvent{
			ReqID: reqID, Type: protocol.EventError, SessionID: sid, Runner: harness.RunnerName, Error: fmt.Sprint(attErr),
		})
		return
	}
	if sbExec != nil && len(dl.InputArtifacts) > 0 {
		if paths := formatSandboxInputPaths(dl.InputArtifacts); len(paths) > 0 {
			if len(dl.Attachments) > 0 {
				userMsg = fmt.Sprintf("[附件已随消息直接提供，纯看图或文档理解请直接回答，无需启动沙箱；仅当需要代码解析、裁剪、转换或导出文件时，再调用沙箱工具读取：%s]\n\n%s", strings.Join(paths, ", "), userMsg)
			} else {
				userMsg = fmt.Sprintf("[上游交接产物将在首次沙箱工具调用时同步至：%s]\n\n%s", strings.Join(paths, ", "), userMsg)
			}
		}
	}
	err := s.harness.RunTurn(ctx, harness.TurnRequest{
		ReqID:                   reqID,
		Atespace:                ns,
		TaskName:                ha.Name,
		BrandName:               s.BrandName(),
		DisplayName:             ha.Name,
		AgentDescription:        ha.Description,
		SessionID:               sid,
		UserMessage:             userMsg,
		UserAttachments:         llmAtts,
		ResponseFormat:          dl.ResponseFormat,
		ModelCfg:                modelCfg,
		Model:                   modelName,
		AuthHeaderName:          hdrName,
		AuthHeaderPrefix:        hdrPrefix,
		SystemPrompt:            ha.SystemPrompt,
		SessionSystemPrompt:     sessSysPrompt,
		SessionSystemPromptMode: sessSysPromptMode,
		ToolMode:                ha.ToolMode,
		EnabledTools:            ha.EnabledTools,
		DeniedTools:             deniedTools,
		WebSearch:               ha.WebSearch,
		MaxSteps:                maxSteps,
		ContextMaxTurns:         cmp.Or(ha.ContextMaxTurns, 30),
		History:                 history,
		CompactionSummary:       compactionSummary,
		CompactedBefore:         compactedBefore,
		OnCompacted:             onCompacted,
		Skills:                  skills,
		Memories:                dl.Memories,
		MemoryLoader:            memLoader,
		MCPServers:              mcps,
		ApprovalTools:           approvalTools,
		ApprovalBroker:          s.harnessApprovals,
		CollabTools:             collabTools,
		CollabHint:              collabHint,
		CollabExec:              collabExec,
		SandboxExec:             sbExec,
		SessionEnv:              envMerged,
		InputArtifacts:          dl.InputArtifacts,
	}, emit)
	if err != nil {
		meta := map[string]any{}
		if errors.Is(err, context.Canceled) {
			meta["canceled"] = true
		}
		emit(protocol.BridgeEvent{
			ReqID:     reqID,
			Type:      protocol.EventError,
			SessionID: sid,
			Runner:    harness.RunnerName,
			Error:     fmt.Sprint(err),
			Meta:      meta,
		})
	}
}
