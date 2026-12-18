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
		ToolName, ToolArgs                   string
		Skills                               []SkillDoc
		Env                                  map[string]string
		OnStatus                             func(msg string)
	}

	SkillDoc struct {
		Name        string
		Description string
		Content     string
		BundleURL   string
	}

	TurnRequest struct {
		ReqID, Atespace, TaskName, SessionID string
		ProfileID                            string
		UserMessage                          string
		ModelCfg                             bridgecfg.ModelConfig
		Model                                string
		AuthHeaderName, AuthHeaderPrefix     string
		SystemPrompt, SessionSystemPrompt    string
		ToolMode                             string
		EnabledTools                         []string
		WebSearch, WebSearchForced           bool
		MaxSteps, ContextMaxTurns            int
		History                              []domain.TranscriptMessage
		Skills                               []SkillDoc
		Memories                             []protocol.BridgeRuntimeMemory
		MemoryLoader                         func(ctx context.Context, readKey string) (string, error)
		MCPServers                           []protocol.BridgeRuntimeMCPServer
		ApprovalTools                        []string
		ApprovalBroker                       *runtime.ApprovalBroker
		CollabTools                          []map[string]any
		CollabHint                           string
		CollabExec                           func(ctx context.Context, name, rawArgs string) (string, int)
		SandboxExec                          SandboxToolExecutor
		SessionEnv                           map[string]string
	}

	Engine struct {
		httpClient *http.Client
		sem        chan struct{}
		localLocks runtime.SessionLockMap
		distLocker SessionLocker
	}
)

func NewEngine(maxConcurrent int, locker SessionLocker) *Engine {
	if maxConcurrent <= 0 {
		maxConcurrent = 2500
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

	allowedSandboxTools := resolveAllowedSandboxTools(req.ToolMode, req.EnabledTools, req.SandboxExec != nil)
	openAITools := buildHarnessTools(len(skills) > 0, len(memories) > 0, req.CollabTools, mcpSess, allowedSandboxTools)
	sysPrompt := buildSystemPrompt(req, skills, memories)
	msgs := buildHistoryMessages(sysPrompt, req.History, req.UserMessage, req.ContextMaxTurns)

	model := cmp.Or(strings.TrimSpace(req.Model), strings.TrimSpace(req.ModelCfg.Model))
	upstreamSID := proxy.BuildUpstreamSessionID(req.Atespace, req.TaskName, req.ProfileID, sid)
	maxSteps := min(max(cmp.Or(req.MaxSteps, 30), 1), 100)
	approvalSet := toLowerSet(req.ApprovalTools)
	var usage runtime.TurnUsageAccumulator

	for step := 0; step < maxSteps; step++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg, err := builtin.CallLLMStream(ctx, e.httpClient, builtin.LLMStreamRequest{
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
			Messages:          msgs,
			Tools:             openAITools,
		}, &usage, emit)
		if err != nil {
			return err
		}
		msgs = append(msgs, msg)
		if len(msg.ToolCalls) == 0 {
			emit(protocol.BridgeEvent{
				ReqID:     req.ReqID,
				Type:      protocol.EventDone,
				SessionID: sid,
				Runner:    RunnerName,
				Meta:      usage.ToDoneMeta(model),
			})
			return nil
		}

		parallel := len(msg.ToolCalls) > 1 && !slices.ContainsFunc(msg.ToolCalls, func(tc builtin.LLMToolCall) bool {
			return !isReadOnlyHarnessTool(tc.Function.Name) || needsApproval(tc.Function.Name, approvalSet)
		})
		outs, codes := make([]string, len(msg.ToolCalls)), make([]int, len(msg.ToolCalls))
		arts := make([][]protocol.ArtifactInfo, len(msg.ToolCalls))
		var wg sync.WaitGroup
		for i, tc := range msg.ToolCalls {
			emit(protocol.BridgeEvent{
				ReqID:     req.ReqID,
				Type:      protocol.EventToolCall,
				Tool:      tc.Function.Name,
				ToolInput: tc.Function.Arguments,
				SessionID: sid,
				Runner:    RunnerName,
			})
			runOne := func() {
				if needsApproval(tc.Function.Name, approvalSet) && req.ApprovalBroker != nil {
					if deniedMsg, denied := requestToolApproval(ctx, req, sid, tc, emit); denied {
						outs[i], codes[i] = deniedMsg, 1
						return
					}
				}
				outs[i], codes[i], arts[i] = executeHarnessTool(ctx, req, sid, skillMap, memoryMap, mcpSess, allowedSandboxTools, tc.Function.Name, tc.Function.Arguments, emit)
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
				emit(protocol.BridgeEvent{ReqID: req.ReqID, Type: protocol.EventArtifact, SessionID: sid, Runner: RunnerName, Artifact: &a})
			}
			emit(protocol.BridgeEvent{
				ReqID:     req.ReqID,
				Type:      protocol.EventToolResult,
				Tool:      tc.Function.Name,
				Content:   outs[i],
				ExitCode:  &codes[i],
				SessionID: sid,
				Runner:    RunnerName,
			})
			msgs = append(msgs, builtin.LLMMessage{Role: "tool", ToolCallID: tc.ID, Name: tc.Function.Name, Content: outs[i]})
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
