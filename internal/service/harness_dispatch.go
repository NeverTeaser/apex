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

func (s *HubService) resolveDirectModelConfig(ctx context.Context, ha domain.HarnessAgent, sessionModelConfigID, overrideModel string) (bridgecfg.ModelConfig, string, string, string) {
	mcID := cmp.Or(strings.TrimSpace(sessionModelConfigID), strings.TrimSpace(ha.ModelConfigID))
	var mc *domain.ModelConfig
	if mcID != "" && s.meta != nil {
		mc, _ = s.meta.GetModelConfig(ctx, mcID)
	}
	if mc == nil && s.meta != nil {
		mc, _ = s.resolveModelConfig(ctx, "")
	}
	baseURL := s.cfg.DefaultAIBaseURL
	modelName := cmp.Or(strings.TrimSpace(overrideModel), strings.TrimSpace(ha.Model), s.cfg.DefaultModel)
	proto, hdrName, hdrPrefix, secName, secKey := "openai-completions", "Authorization", "Bearer ", s.cfg.DefaultSecret, "api-key"
	ctxWin, maxTok := 131072, 16384
	var reasoning *bool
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
	}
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
	} else if len(ha.MCPBindings) > 0 && s.meta != nil {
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

	// Session config overrides (model_config_id, system_prompt, max_steps) resolved cleanly from store.
	var sessModelCfgID, sessSysPrompt string
	var sessMaxSteps int
	if scStore, ok := s.meta.(sessionConfigStore); ok {
		if sc, err := scStore.GetSessionConfig(ctx, ns, ha.Name, sid); err == nil && sc != nil {
			sessModelCfgID, sessSysPrompt, sessMaxSteps = sc.ModelConfigID, sc.SystemPrompt, sc.MaxSteps
		}
	}
	sessSysPrompt = cmp.Or(strings.TrimSpace(dl.SessionSystemPrompt), strings.TrimSpace(sessSysPrompt))

	// Load recent transcript history directly from PostgreSQL without touching disk.
	var history []domain.TranscriptMessage
	if s.meta != nil {
		maxMsgs := max(ha.ContextMaxTurns, 30) * 2
		if msgs, err := s.meta.ListTranscript(ctx, ns, ha.Name, sid, maxMsgs); err == nil {
			history = msgs
		}
	}

	modelCfg, modelName, hdrName, hdrPrefix := s.resolveDirectModelConfig(ctx, ha, sessModelCfgID, dl.Model)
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

		isCoarse := ev.Type != protocol.EventDelta && ev.Type != protocol.EventThinking && ev.Type != protocol.EventStatus
		evMu.Lock()
		localSeq++
		seq := localSeq
		if isCoarse && s.meta != nil {
			if dbSeq, err := s.meta.AppendRunEvent(ctx, reqID, ev); err == nil && dbSeq > 0 {
				seq = max(seq, dbSeq)
				localSeq = seq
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

		turnEntry.mu.Lock()
		turnEntry.tb.Apply(ev)
		turnEntry.lastSeq = max(turnEntry.lastSeq, seq)
		turnEntry.lastActivity = now
		turnEntry.mu.Unlock()

		if s.redis != nil {
			if raw, merr := json.Marshal(ev); merr == nil {
				_ = s.redis.AppendRunStream(ctx, reqID, seq, raw, 30*time.Minute)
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
				_, _, _ = s.completeRun(fctx, run, eventsCopy, finishRunSpec{
					status: status, errMsg: errMsg, withMetrics: true, appendTranscript: true,
				})
			}
			cancel()
		}
		s.emitRunEvent(ev, seq, now)
	}

	maxSteps := cmp.Or(dl.MaxSteps, sessMaxSteps, ha.MaxSteps, 30)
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
	err := s.harness.RunTurn(ctx, harness.TurnRequest{
		ReqID:               reqID,
		Atespace:            ns,
		TaskName:            ha.Name,
		SessionID:           sid,
		ProfileID:           dl.ProfileID,
		UserMessage:         dl.Content,
		ModelCfg:            modelCfg,
		Model:               modelName,
		AuthHeaderName:      hdrName,
		AuthHeaderPrefix:    hdrPrefix,
		SystemPrompt:        ha.SystemPrompt,
		SessionSystemPrompt: sessSysPrompt,
		ToolMode:            ha.ToolMode,
		EnabledTools:        ha.EnabledTools,
		WebSearch:           ha.WebSearch,
		MaxSteps:            maxSteps,
		ContextMaxTurns:     cmp.Or(ha.ContextMaxTurns, 30),
		History:             history,
		Skills:              skills,
		Memories:            dl.Memories,
		MemoryLoader:        memLoader,
		MCPServers:          mcps,
		ApprovalTools:       ha.ApprovalTools,
		ApprovalBroker:      s.harnessApprovals,
		SandboxExec:         sbExec,
		SessionEnv:          envMerged,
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
