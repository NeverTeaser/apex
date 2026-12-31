package harness

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/mcpclient"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const RunnerName = "builtin-react"

var ErrOverloaded = errors.New("harness concurrency limit reached")

type (
	// SessionLocker serializes concurrent turns on the same session across replicas (e.g. Redis).
	SessionLocker interface {
		AcquireSessionLock(ctx context.Context, lockKey string, ttl time.Duration) (func(), error)
	}

	// SandboxToolExecutor is the M2 hook invoked lazily only when a turn calls a sandbox tool.
	SandboxToolExecutor interface {
		ExecuteTool(ctx context.Context, req SandboxToolCall) (output string, exitCode int, artifacts []protocol.ArtifactInfo)
	}

	SandboxToolCall struct {
		ReqID, Atespace, TaskName, SessionID string
		ToolName, ToolCallID, ToolArgs       string
		Skills                               []SkillDoc
		Env                                  map[string]string
		InputArtifacts                       []string
		OnStatus                             func(msg string)
		OnPhase                              func(ev protocol.BridgeEvent)
		OnToolOutput                         func(stream, chunk string)
	}

	SkillDoc struct {
		Name        string
		Description string
		Content     string
		BundleURL   string
	}

	TurnRequest struct {
		ReqID, Atespace, TaskName, SessionID string
		BrandName, DisplayName               string
		AgentDescription                     string
		ProfileID                            string
		UserMessage                          string
		UserAttachments                      []builtin.LLMAttachment
		ResponseFormat                       *protocol.ResponseFormat
		SuppressProgressPrompt               bool
		ModelCfg                             bridgecfg.ModelConfig
		Model                                string
		AuthHeaderName, AuthHeaderPrefix     string
		SystemPrompt, SessionSystemPrompt    string
		SessionSystemPromptMode              string
		ToolMode                             string
		EnabledTools                         []string
		DeniedTools                          []string
		ToolPermissions                      map[string]string
		WebSearch, WebSearchForced           bool
		MaxSteps, ContextMaxTurns            int
		History                              []domain.TranscriptMessage
		CompactionSummary                    string
		CompactedBefore                      *time.Time
		OnCompacted                          func(summary string, compactedBefore time.Time)
		Skills                               []SkillDoc
		Memories                             []protocol.BridgeRuntimeMemory
		MemoryLoader                         func(ctx context.Context, readKey string) (string, error)
		MCPServers                           []protocol.BridgeRuntimeMCPServer
		ApprovalTools                        []string
		ApprovalBroker                       *runtime.ApprovalBroker
		CollabTools                          []map[string]any
		CollabHint                           string
		CollabExec                           func(ctx context.Context, name, rawArgs string) (string, int)
		CustomTools                          []map[string]any
		CustomExec                           func(ctx context.Context, name, rawArgs string) (string, int)
		SandboxExec                          SandboxToolExecutor
		SessionEnv                           map[string]string
		InputArtifacts                       []string
	}

	Engine struct {
		httpClient *http.Client
		sem        chan struct{}
		localLocks runtime.SessionLockMap
		distLocker SessionLocker
	}
)

func isNilSessionLocker(l SessionLocker) bool {
	if l == nil {
		return true
	}
	v := reflect.ValueOf(l)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		return v.IsNil()
	default:
		return false
	}
}

func NewEngine(maxConcurrent int, locker SessionLocker) *Engine {
	if maxConcurrent <= 0 {
		maxConcurrent = 2500
	}
	if isNilSessionLocker(locker) {
		locker = nil
	}
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:        max(4096, maxConcurrent*2),
		MaxIdleConnsPerHost: max(1024, maxConcurrent),
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	return &Engine{
		httpClient: &http.Client{Timeout: 180 * time.Second, Transport: transport},
		sem:        make(chan struct{}, maxConcurrent),
		distLocker: locker,
	}
}

func (e *Engine) WithHTTPClient(c *http.Client) *Engine {
	if c != nil {
		e.httpClient = c
	}
	return e
}

func (e *Engine) ActiveCount() int { return len(e.sem) }

func (e *Engine) acquireSessionLock(ctx context.Context, key string) (func(), error) {
	if e.distLocker != nil {
		return e.distLocker.AcquireSessionLock(ctx, key, 60*time.Second)
	}
	return e.localLocks.Lock(key), nil
}

// RunTurn executes a single stateless ReAct turn purely in memory without touching local disk
// or allocating an AX sandbox unless SandboxExec is invoked by a sandbox-bound tool call.
func (e *Engine) RunTurn(ctx context.Context, req TurnRequest, emit runtime.EmitFunc) error {
	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	case <-ctx.Done():
		return ctx.Err()
	default:
		timer := time.NewTimer(5 * time.Second)
		select {
		case e.sem <- struct{}{}:
			timer.Stop()
			defer func() { <-e.sem }()
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			return ErrOverloaded
		}
	}

	sid := runtime.NormalizeSessionKey(req.SessionID)
	lockKey := req.Atespace + ":" + req.TaskName + ":" + sid
	if strings.TrimSpace(req.ProfileID) != "" {
		lockKey += ":" + strings.TrimSpace(req.ProfileID)
	}
	unlock, err := e.acquireSessionLock(ctx, lockKey)
	if err != nil {
		return err
	}
	defer unlock()

	skills := normalizeSkills(req.Skills)
	skillMap := make(map[string]SkillDoc, len(skills))
	for _, sk := range skills {
		skillMap[strings.ToLower(sk.Name)] = sk
	}
	memories := runtime.ResolveMemorySlugs(req.Memories)
	memoryMap := make(map[string]protocol.BridgeRuntimeMemory, len(memories)*2)
	for _, m := range memories {
		memoryMap[m.Slug] = m
	}
	for _, m := range memories {
		if n := strings.ToLower(strings.TrimSpace(m.Name)); n != "" {
			if _, exists := memoryMap[n]; !exists {
				memoryMap[n] = m
			}
		}
	}

	remoteMCPs := filterRemoteMCPServers(req.MCPServers)
	var mcpSess *mcpclient.TurnSession
	if len(remoteMCPs) > 0 {
		mcpSess = mcpclient.NewTurnSession(ctx, "", remoteMCPs)
		defer mcpSess.Close()
	}

	allowedSandboxTools := resolveAllowedSandboxTools(req.ToolMode, req.EnabledTools, req.DeniedTools, req.ToolPermissions, req.ApprovalTools, req.SandboxExec != nil)
	openAITools := buildHarnessTools(len(skills) > 0, len(memories) > 0, req.CollabTools, req.CustomTools, mcpSess, allowedSandboxTools, req.ToolPermissions, req.ApprovalTools)
	sysPrompt := buildSystemPrompt(req, skills, memories, len(allowedSandboxTools) > 0)

	model := cmp.Or(strings.TrimSpace(req.Model), strings.TrimSpace(req.ModelCfg.Model))
	upstreamSID := proxy.BuildUpstreamSessionID(req.Atespace, req.TaskName, req.ProfileID, sid)
	budget := computeCompactionBudget(req.ModelCfg)
	compactor := newCompactionTracker(budget)
	msgs := e.prepareInitialTurnMessages(ctx, req, sysPrompt, model, upstreamSID, budget, emit)

	maxSteps := max(req.MaxSteps, 0)
	var usage runtime.TurnUsageAccumulator
	var loopGuard stuckLoopGuard
	emittedArtifacts := map[string]string{}

	for step := 0; maxSteps == 0 || step < maxSteps; step++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		stepNum := step + 1
		stepEmit := wrapStepEmit(stepNum, emit)
		if step > 0 {
			msgs = compactor.ensureStepBudget(ctx, e, req, model, upstreamSID, msgs, stepEmit)
		}
		callStream := func(m []builtin.LLMMessage, tools []map[string]any, clock *stepPhaseClock, sEmit runtime.EmitFunc) (builtin.LLMMessage, error) {
			return builtin.CallLLMStream(ctx, e.httpClient, builtin.LLMStreamRequest{
				ReqID:             req.ReqID,
				SessionID:         sid,
				UpstreamSessionID: upstreamSID,
				Atespace:          req.Atespace,
				TaskName:          req.TaskName,
				RunnerName:        RunnerName,
				ModelCfg:          req.ModelCfg,
				Model:             model,
				AuthHeaderName:    req.AuthHeaderName,
				AuthHeaderPrefix:  req.AuthHeaderPrefix,
				WebSearch:         req.WebSearch,
				WebSearchForced:   req.WebSearchForced,
				Messages:          m,
				Tools:             tools,
				ResponseFormat:    req.ResponseFormat,
			}, &usage, wrapStepPhaseEmit(clock, sEmit))
		}
		var stepClock stepPhaseClock
		msgTracker := newStepMessageTracker(req.ReqID, sid, stepNum)
		llmStart, usageBefore := time.Now(), usage
		msg, err := callStream(msgs, openAITools, &stepClock, msgTracker.wrapEmit(stepEmit))
		if err != nil && isContextOverflowError(err) {
			// Tier 3: Overflow recovery — aggressively micro-compact & summarize once and retry step.
			microCompactToolResults(msgs, 1)
			var compacted bool
			msgs, compacted = e.compactTurnMessages(ctx, req, model, upstreamSID, msgs, 2, stepEmit)
			if compacted {
				stepEmit(protocol.BridgeEvent{
					ReqID: req.ReqID, Type: protocol.EventStatus, Phase: "compaction", SessionID: sid, Runner: RunnerName,
					Content: "上下文超限，已自动压缩并重试…", Meta: map[string]any{"persist": true},
				})
				stepClock = stepPhaseClock{}
				msgTracker = newStepMessageTracker(req.ReqID, sid, stepNum)
				llmStart, usageBefore = time.Now(), usage
				msg, err = callStream(msgs, openAITools, &stepClock, msgTracker.wrapEmit(stepEmit))
			}
		}
		if err != nil {
			return err
		}
		emitLLMStepEvent(stepEmit, req.ReqID, sid, model, stepNum, llmStart, stepClock, usageBefore, usage, msg)
		msgs = append(msgs, msg)
		if len(msg.ToolCalls) == 0 {
			msgTracker.commit(stepEmit, "final", msg.Content)
			doneMeta := usage.ToDoneMeta(model)
			doneMeta["step_count"] = stepNum
			stepEmit(protocol.BridgeEvent{
				ReqID:     req.ReqID,
				Type:      protocol.EventDone,
				SessionID: sid,
				Runner:    RunnerName,
				Meta:      doneMeta,
			})
			return nil
		}
		// Publish pre-tool progress message BEFORE dispatching any tool call.
		if !msgTracker.commit(stepEmit, "progress", msg.Content) {
			emitSilentToolFallback(stepEmit, req.ReqID, sid, stepNum, msg.ToolCalls)
		}

		parallel := len(msg.ToolCalls) > 1 && !slices.ContainsFunc(msg.ToolCalls, func(tc builtin.LLMToolCall) bool {
			return !isReadOnlyHarnessTool(tc.Function.Name) || evaluateHarnessToolPolicy(req, tc.Function.Name) == runtime.ToolActionAsk
		})
		outs, codes := make([]string, len(msg.ToolCalls)), make([]int, len(msg.ToolCalls))
		durs := make([]int64, len(msg.ToolCalls))
		arts := make([][]protocol.ArtifactInfo, len(msg.ToolCalls))
		var wg sync.WaitGroup
		for i, tc := range msg.ToolCalls {
			stepEmit(protocol.BridgeEvent{
				ReqID:      req.ReqID,
				Type:       protocol.EventToolCall,
				Tool:       tc.Function.Name,
				ToolCallID: tc.ID,
				ToolInput:  tc.Function.Arguments,
				SessionID:  sid,
				Runner:     RunnerName,
			})
			runOne := func() {
				t0 := time.Now()
				policy := evaluateHarnessToolPolicy(req, tc.Function.Name)
				if policy == runtime.ToolActionDeny {
					outs[i], codes[i], durs[i] = fmt.Sprintf("tool %q is denied by tool permission policy", tc.Function.Name), 1, time.Since(t0).Milliseconds()
					return
				}
				if policy == runtime.ToolActionAsk && req.ApprovalBroker != nil {
					if deniedMsg, denied := requestToolApproval(ctx, req, sid, tc, stepEmit); denied {
						outs[i], codes[i], durs[i] = deniedMsg, 1, time.Since(t0).Milliseconds()
						return
					}
				}
				outs[i], codes[i], arts[i] = executeHarnessTool(ctx, req, sid, skillMap, memoryMap, mcpSess, allowedSandboxTools, tc.Function.Name, tc.ID, tc.Function.Arguments, stepEmit)
				durs[i] = time.Since(t0).Milliseconds()
			}
			if parallel {
				wg.Go(runOne)
			} else {
				runOne()
			}
		}
		wg.Wait()
		for i, tc := range msg.ToolCalls {
			for _, art := range arts[i] {
				a := art
				artKey := cmp.Or(a.Key, a.DownloadPath, a.Filename)
				artSig := fmt.Sprintf("%d:%s", a.Size, a.SHA256)
				if artKey != "" && emittedArtifacts[artKey] == artSig {
					continue
				}
				if artKey != "" {
					emittedArtifacts[artKey] = artSig
				}
				stepEmit(protocol.BridgeEvent{ReqID: req.ReqID, Type: protocol.EventArtifact, SessionID: sid, Runner: RunnerName, Artifact: &a})
			}
			stepEmit(protocol.BridgeEvent{
				ReqID:      req.ReqID,
				Type:       protocol.EventToolResult,
				Tool:       tc.Function.Name,
				ToolCallID: tc.ID,
				Content:    outs[i],
				ExitCode:   &codes[i],
				DurationMs: durs[i],
				SessionID:  sid,
				Runner:     RunnerName,
			})
			msgs = append(msgs, builtin.LLMMessage{Role: "tool", ToolCallID: tc.ID, Name: tc.Function.Name, Content: formatToolMessageContent(outs[i], codes[i])})
		}
		switch action, repeats := loopGuard.observe(msg.ToolCalls, outs, codes); action {
		case loopGuardOK:
			if note := loopGuard.softNudgeNote(); note != "" {
				msgs[len(msgs)-1].Content += note
			}
		case loopGuardWarn:
			msgs[len(msgs)-1].Content += loopGuardWarningNote(repeats)
			stepEmit(protocol.BridgeEvent{
				ReqID: req.ReqID, Type: protocol.EventStatus, SessionID: sid, Runner: RunnerName,
				Content: "检测到连续重复的工具调用，已提醒模型更换思路…",
			})
		case loopGuardStop:
			msgs[len(msgs)-1].Content += loopGuardStopNote(repeats)
			stepEmit(protocol.BridgeEvent{
				ReqID: req.ReqID, Type: protocol.EventStatus, SessionID: sid, Runner: RunnerName,
				Content: "检测到连续重复死循环，正在生成当前阶段总结…",
			})
			sumStep := stepNum + 1
			sumEmit := wrapStepEmit(sumStep, emit)
			sumTracker := newStepMessageTracker(req.ReqID, sid, sumStep)
			var sumClock stepPhaseClock
			sumStart, sumBefore := time.Now(), usage
			sumMsg, sumErr := builtin.CallLLMStream(ctx, e.httpClient, builtin.LLMStreamRequest{
				ReqID: req.ReqID, SessionID: sid, UpstreamSessionID: upstreamSID, Atespace: req.Atespace,
				TaskName: req.TaskName, RunnerName: RunnerName, ModelCfg: req.ModelCfg, Model: model,
				AuthHeaderName: req.AuthHeaderName, AuthHeaderPrefix: req.AuthHeaderPrefix,
				WebSearch: req.WebSearch, WebSearchForced: req.WebSearchForced, Messages: msgs, Tools: nil,
				ResponseFormat: req.ResponseFormat,
			}, &usage, wrapStepPhaseEmit(&sumClock, sumTracker.wrapEmit(sumEmit)))
			if sumErr != nil {
				return sumErr
			}
			emitLLMStepEvent(sumEmit, req.ReqID, sid, model, sumStep, sumStart, sumClock, sumBefore, usage, sumMsg)
			sumTracker.commit(sumEmit, "final", sumMsg.Content)
			doneMeta := usage.ToDoneMeta(model)
			doneMeta["step_count"] = sumStep
			sumEmit(protocol.BridgeEvent{
				ReqID:     req.ReqID,
				Type:      protocol.EventDone,
				SessionID: sid,
				Runner:    RunnerName,
				Meta:      doneMeta,
			})
			return nil
		}
	}

	emit(protocol.BridgeEvent{
		ReqID:     req.ReqID,
		Type:      protocol.EventError,
		SessionID: sid,
		Runner:    RunnerName,
		Error:     fmt.Sprintf("reached maximum step limit (%d)", maxSteps),
	})
	return nil
}

func requestToolApproval(ctx context.Context, req TurnRequest, sid string, tc builtin.LLMToolCall, emit runtime.EmitFunc) (string, bool) {
	var rb [6]byte
	_, _ = rand.Read(rb[:])
	aprID := "apr-" + hex.EncodeToString(rb[:])
	dec, err := req.ApprovalBroker.Request(ctx, aprID, 10*time.Minute, func() {
		emit(protocol.BridgeEvent{
			ReqID:      req.ReqID,
			Type:       protocol.EventApprovalRequest,
			ApprovalID: aprID,
			Tool:       tc.Function.Name,
			ToolCallID: tc.ID,
			ToolInput:  tc.Function.Arguments,
			SessionID:  sid,
			Runner:     RunnerName,
		})
	})
	if err != nil {
		return fmt.Sprintf("Tool %q canceled while awaiting approval: %v", tc.Function.Name, err), true
	}
	if !dec.Approved {
		reason := cmp.Or(strings.TrimSpace(dec.Reason), "rejected by reviewer")
		return fmt.Sprintf("Tool execution %q rejected by human reviewer: %s", tc.Function.Name, reason), true
	}
	return "", false
}

func (e *Engine) prepareInitialTurnMessages(ctx context.Context, req TurnRequest, sysPrompt, model, upstreamSID string, budget compactionBudget, emit runtime.EmitFunc) []builtin.LLMMessage {
	active := filterActiveTranscript(req.History, req.CompactedBefore)
	maxTurns := cmp.Or(req.ContextMaxTurns, 30)
	estTokens := estimateTextTokens(sysPrompt) + estimateTextTokens(req.CompactionSummary) + estimateTextTokens(req.UserMessage) + estimateTranscriptTokens("", active)
	needsCompact := len(active) > budget.tailRetention+1 && (estTokens >= budget.autoTrigger || len(active) > maxTurns*2)
	if !needsCompact {
		return buildHistoryMessagesWithAttachments(sysPrompt, req.CompactionSummary, req.CompactedBefore, req.History, req.UserMessage, req.UserAttachments, maxTurns)
	}
	cut := alignTranscriptCut(active, len(active)-budget.tailRetention)
	if cut <= 0 {
		return buildHistoryMessagesWithAttachments(sysPrompt, req.CompactionSummary, req.CompactedBefore, req.History, req.UserMessage, req.UserAttachments, maxTurns)
	}
	emit(protocol.BridgeEvent{
		ReqID: req.ReqID, Type: protocol.EventStatus, SessionID: req.SessionID, Runner: RunnerName,
		Content: "历史上下文较长，正在自动压缩摘要…",
	})
	older, retained := active[:cut], active[cut:]
	summary := e.summarizeSegment(ctx, req, model, upstreamSID, req.CompactionSummary, transcriptToWireMessages(older))
	cursor := older[len(older)-1].Timestamp.UTC()
	if cursor.IsZero() {
		cursor = time.Now().UTC()
	}
	if req.OnCompacted != nil {
		req.OnCompacted(summary, cursor)
	}
	emit(protocol.BridgeEvent{
		ReqID: req.ReqID, Type: protocol.EventStatus, SessionID: req.SessionID, Runner: RunnerName,
		Content: fmt.Sprintf("已自动压缩 %d 条较早消息", len(older)),
	})
	msgs := make([]builtin.LLMMessage, 0, len(retained)+3)
	if strings.TrimSpace(sysPrompt) != "" {
		msgs = append(msgs, builtin.LLMMessage{Role: "system", Content: sysPrompt})
	}
	msgs = append(msgs, formatSummaryMessage(summary))
	msgs = append(msgs, transcriptToWireMessages(retained)...)
	msgs = append(msgs, builtin.LLMMessage{Role: "user", Content: req.UserMessage, Attachments: req.UserAttachments})
	return msgs
}
