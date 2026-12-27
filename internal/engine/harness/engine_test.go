package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestEngineRunTurnSkillMemoryAndToolIsolation(t *testing.T) {
	var calls atomic.Int32
	var seenToolNames []string
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []map[string]any `json:"messages"`
			Tools    []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		step := calls.Add(1)
		if step == 1 {
			mu.Lock()
			for _, tool := range body.Tools {
				seenToolNames = append(seenToolNames, tool.Function.Name)
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc_1\",\"type\":\"function\",\"function\":{\"name\":\"read_skill\",\"arguments\":\"{\\\"name\\\":\\\"kb-sop\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"id\":\"tc_2\",\"type\":\"function\",\"function\":{\"name\":\"read_memory\",\"arguments\":\"{\\\"name\\\":\\\"release-notes\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		// Verify both tool outputs arrived cleanly in messages.
		raw, _ := json.Marshal(body.Messages)
		if !strings.Contains(string(raw), "SKILL-SECRET-STEP") || !strings.Contains(string(raw), "MEMORY-BODY-123") {
			http.Error(w, "missing tool results in step 2: "+string(raw), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":\"done with skill and memory\"}}],\"usage\":{\"prompt_tokens\":42,\"completion_tokens\":8}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	eng := NewEngine(64, nil)
	var events []protocol.BridgeEvent
	var evMu sync.Mutex
	err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID:       "req-1",
		Atespace:    "ai-infra",
		TaskName:    "kb-assistant",
		SessionID:   "s1",
		UserMessage: "check sop",
		ModelCfg:    bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "sk-test", Model: "mock-1"},
		History:     []domain.TranscriptMessage{{Role: "user", Content: "hi"}, {Role: "assistant", Content: "hello"}},
		Skills:      []SkillDoc{{Name: "kb-sop", Content: "Always follow SKILL-SECRET-STEP"}},
		Memories:    []protocol.BridgeRuntimeMemory{{ID: "m1", Slug: "release-notes", Name: "Release Notes", ReadKey: "rk-1", InjectMode: "on_demand"}},
		MemoryLoader: func(_ context.Context, rk string) (string, error) {
			if rk != "rk-1" {
				return "", fmt.Errorf("unexpected key %s", rk)
			}
			return "MEMORY-BODY-123", nil
		},
		MCPServers: []protocol.BridgeRuntimeMCPServer{
			{Slug: "bad-stdio", Transport: "stdio", Command: "/bin/sh"},
		},
	}, func(ev protocol.BridgeEvent) {
		evMu.Lock()
		events = append(events, ev)
		evMu.Unlock()
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	// INV-H1: run_shell and filesystem tools must NOT be exposed without SandboxExec.
	for _, tn := range seenToolNames {
		if sandboxToolSet[tn] {
			t.Fatalf("sandbox tool %q leaked into stateless harness without SandboxExec", tn)
		}
	}
	var gotDelta strings.Builder
	var gotDone bool
	for _, ev := range events {
		if ev.Type == protocol.EventDelta {
			gotDelta.WriteString(ev.Content)
		}
		if ev.Type == protocol.EventDone {
			gotDone = true
		}
	}
	if !gotDone || gotDelta.String() != "done with skill and memory" {
		t.Fatalf("unexpected events: done=%v delta=%q", gotDone, gotDelta.String())
	}
	if eng.localLocks.Len() != 0 {
		t.Fatalf("expected 0 leaked locks, got %d", eng.localLocks.Len())
	}
}

func TestEngineConcurrentSessionsNoBleedOrLockLeak(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		reply := body.Messages[len(body.Messages)-1].Content
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"model\":\"mock\",\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", "echo:"+reply)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	eng := NewEngine(128, nil)
	const n = 100
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Go(func() {
			msg := fmt.Sprintf("msg-%d", i)
			var out strings.Builder
			err := eng.RunTurn(context.Background(), TurnRequest{
				ReqID:       fmt.Sprintf("req-%d", i),
				Atespace:    "default",
				TaskName:    "shared-bot",
				SessionID:   fmt.Sprintf("sess-%d", i),
				UserMessage: msg,
				ModelCfg:    bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "sk-test", Model: "mock"},
			}, func(ev protocol.BridgeEvent) {
				if ev.Type == protocol.EventDelta {
					out.WriteString(ev.Content)
				}
			})
			if err != nil {
				errs <- err
				return
			}
			if out.String() != "echo:"+msg {
				errs <- fmt.Errorf("session %d bleed: got %q want %q", i, out.String(), "echo:"+msg)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if eng.localLocks.Len() != 0 {
		t.Fatalf("expected 0 leaked locks after 100 concurrent sessions, got %d", eng.localLocks.Len())
	}
}

type typedNilLockerStub struct{}

func (l *typedNilLockerStub) AcquireSessionLock(_ context.Context, _ string, _ time.Duration) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	return func() {}, nil
}

func TestEngineTypedNilLockerFallsBackToLocalLockAndEnforcesDeniedTools(t *testing.T) {
	var inFlight, maxOverlap int32
	var mu sync.Mutex
	var sawTools []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		inFlight++
		if inFlight > maxOverlap {
			maxOverlap = inFlight
		}
		if len(sawTools) == 0 {
			for _, tl := range body.Tools {
				sawTools = append(sawTools, tl.Function.Name)
			}
		}
		mu.Unlock()
		time.Sleep(40 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"model\":\"mock\",\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var nilStub *typedNilLockerStub
	eng := NewEngine(16, nilStub)
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for i := range 3 {
		wg.Go(func() {
			err := eng.RunTurn(context.Background(), TurnRequest{
				ReqID:       fmt.Sprintf("req-nil-%d", i),
				Atespace:    "default",
				TaskName:    "serial-bot",
				SessionID:   "same-sess",
				UserMessage: "hi",
				ModelCfg:    bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "sk-test", Model: "mock"},
				DeniedTools: []string{"run_shell"},
				SandboxExec: &noopSandboxExec{},
			}, func(protocol.BridgeEvent) {})
			if err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if maxOverlap != 1 {
		t.Fatalf("typed-nil locker bypassed local serialization: maxOverlap=%d want=1", maxOverlap)
	}
	for _, name := range sawTools {
		if name == "run_shell" {
			t.Fatalf("denied tool run_shell should not be exposed in tool schemas: %v", sawTools)
		}
	}
}

type noopSandboxExec struct{}

func (*noopSandboxExec) ExecuteTool(_ context.Context, _ SandboxToolCall) (string, int, []protocol.ArtifactInfo) {
	return "ok", 0, nil
}

func TestEngineDefaultPromptIdentityAndWebSearchHint(t *testing.T) {
	p1 := buildSystemPrompt(TurnRequest{BrandName: "MyHub", TaskName: "agent-1090", WebSearch: true}, nil, nil, false)
	if !strings.Contains(p1, "agent-1090") || !strings.Contains(p1, "MyHub") || strings.Contains(p1, "local sandbox") {
		t.Fatalf("unexpected direct harness prompt: %q", p1)
	}
	p2 := buildSystemPrompt(TurnRequest{BrandName: "MyHub", DisplayName: "Ops Bot", TaskName: "shared-builtin-react-runtime", WebSearch: true}, nil, nil, true)
	if !strings.Contains(p2, "Ops Bot") || !strings.Contains(p2, "local sandbox") {
		t.Fatalf("unexpected sandbox-enabled harness prompt: %q", p2)
	}
	p3 := buildSystemPrompt(TurnRequest{BrandName: "MyHub", TaskName: "sku-bot", AgentDescription: "负责查询车型配置与报价"}, nil, nil, false)
	if !strings.Contains(p3, "负责查询车型配置与报价") {
		t.Fatalf("expected agent description injected when system prompt is empty: %q", p3)
	}
	p4 := buildSystemPrompt(TurnRequest{BrandName: "MyHub", TaskName: "sku-bot", SystemPrompt: "Custom prompt", AgentDescription: "负责查询车型配置与报价"}, nil, nil, false)
	if !strings.Contains(p4, "Custom prompt") || strings.Contains(p4, "负责查询车型配置与报价") {
		t.Fatalf("agent description should not be injected when custom system prompt exists: %q", p4)
	}
	p5 := buildSystemPrompt(TurnRequest{BrandName: "MyHub", TaskName: "sku-bot", SessionSystemPrompt: "Session prompt", AgentDescription: "负责查询车型配置与报价"}, nil, nil, false)
	if !strings.Contains(p5, "Session prompt") || strings.Contains(p5, "负责查询车型配置与报价") {
		t.Fatalf("agent description should not be injected when session system prompt exists: %q", p5)
	}
	p6 := buildSystemPrompt(TurnRequest{BrandName: "MyHub", TaskName: "sku-bot", AgentDescription: "Stateless-brain managed agent hosted on Apex."}, nil, nil, false)
	if strings.Contains(p6, "Role description:") {
		t.Fatalf("generic placeholder description should not be injected: %q", p6)
	}
	p7 := buildSystemPrompt(TurnRequest{BrandName: "MyHub", TaskName: "sku-bot", SystemPrompt: "Base rules", SessionSystemPrompt: "Session addendum", SessionSystemPromptMode: "append"}, nil, nil, false)
	if !strings.Contains(p7, "Base rules") || !strings.Contains(p7, "Session addendum") || strings.Index(p7, "Base rules") >= strings.Index(p7, "Session addendum") {
		t.Fatalf("append mode must keep agent base prompt before session addendum: %q", p7)
	}
	p8 := buildSystemPrompt(TurnRequest{BrandName: "MyHub", TaskName: "sku-bot", SystemPrompt: "Base rules", SessionSystemPrompt: "Session override", SessionSystemPromptMode: "override"}, nil, nil, false)
	if !strings.Contains(p8, "Session override") || strings.Contains(p8, "Base rules") {
		t.Fatalf("override mode must replace agent base prompt: %q", p8)
	}
	p9 := buildSystemPrompt(TurnRequest{BrandName: "MyHub", TaskName: "sku-bot", AgentDescription: "负责查询车型配置与报价", SessionSystemPrompt: "只回答电池参数", SessionSystemPromptMode: "append"}, nil, nil, false)
	if !strings.Contains(p9, "负责查询车型配置与报价") || !strings.Contains(p9, "只回答电池参数") {
		t.Fatalf("append mode with default prompt must retain description and append session prompt: %q", p9)
	}
}

func TestEngineApprovalApproveRejectAndParallelReadOnlyTools(t *testing.T) {
	var executed atomic.Int32
	var step atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := step.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		switch n {
		case 1:
			fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"type\":\"function\",\"function\":{\"name\":\"run_shell\",\"arguments\":\"{\\\"command\\\":\\\"echo hi\\\"}\"}}]}}]}\n\n")
		case 2:
			fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"done1\"}}]}\n\n")
		case 3:
			fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c2\",\"type\":\"function\",\"function\":{\"name\":\"run_shell\",\"arguments\":\"{\\\"command\\\":\\\"rm -rf /\\\"}\"}}]}}]}\n\n")
		default:
			fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"done2\"}}]}\n\n")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	eng := NewEngine(16, nil)
	broker := runtime.NewApprovalBroker()
	sb := &countingSandboxExec{cnt: &executed}

	// 1. Approve run_shell -> sandbox executes once.
	err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID: "req-a1", Atespace: "default", TaskName: "bot", SessionID: "s1", UserMessage: "run",
		ModelCfg:      bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "m"},
		ApprovalTools: []string{"run_shell"}, ApprovalBroker: broker, SandboxExec: sb,
	}, func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventApprovalRequest {
			go broker.Resolve(ev.ApprovalID, runtime.ApprovalDecision{Approved: true})
		}
	})
	if err != nil || executed.Load() != 1 {
		t.Fatalf("approved turn failed: err=%v executed=%d", err, executed.Load())
	}

	// 2. Reject run_shell -> sandbox must NOT execute.
	var rejOut string
	err = eng.RunTurn(context.Background(), TurnRequest{
		ReqID: "req-a2", Atespace: "default", TaskName: "bot", SessionID: "s1", UserMessage: "danger",
		ModelCfg:      bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "m"},
		ApprovalTools: []string{"run_shell"}, ApprovalBroker: broker, SandboxExec: sb,
	}, func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventApprovalRequest {
			go broker.Resolve(ev.ApprovalID, runtime.ApprovalDecision{Approved: false, Reason: "blocked"})
		}
		if ev.Type == protocol.EventToolResult {
			rejOut = ev.Content
		}
	})
	if err != nil || executed.Load() != 1 || !strings.Contains(rejOut, "rejected by human reviewer") {
		t.Fatalf("rejected turn failed: err=%v executed=%d out=%q", err, executed.Load(), rejOut)
	}
}

type countingSandboxExec struct{ cnt *atomic.Int32 }

func (c *countingSandboxExec) ExecuteTool(_ context.Context, _ SandboxToolCall) (string, int, []protocol.ArtifactInfo) {
	c.cnt.Add(1)
	return "executed", 0, nil
}

func TestProp_BUG19_BuildHistoryMessagesPreservesSystemAndUserBoundary(t *testing.T) {
	testutil.Check(t, "BUG-19 buildHistoryMessages system & user boundary", 319, 150, func(rng *rand.Rand) [2]int {
		return [2]int{1 + rng.Intn(40), 1 + rng.Intn(15)}
	}, nil, func(in [2]int) error {
		var hist []domain.TranscriptMessage
		for i := range in[0] {
			hist = append(hist,
				domain.TranscriptMessage{Role: "user", Content: fmt.Sprintf("u%d", i)},
				domain.TranscriptMessage{Role: "assistant", Content: fmt.Sprintf("a%d", i)},
			)
		}
		msgs := buildHistoryMessages("sys", hist, "latest", in[1])
		if len(msgs) < 2 || msgs[0].Role != "system" || msgs[1].Role != "user" || msgs[len(msgs)-1].Content != "latest" {
			return fmt.Errorf("bad history shape: len=%d first=%+v second=%+v", len(msgs), msgs[0], msgs[min(1, len(msgs)-1)])
		}
		return nil
	})
}

type exitCodeSandboxExec struct{}

func (*exitCodeSandboxExec) ExecuteTool(_ context.Context, req SandboxToolCall) (string, int, []protocol.ArtifactInfo) {
	if strings.Contains(req.ToolArgs, "fail-with-stdout") {
		return "compiling...\nfound 1 error", 2, nil
	}
	return "all good", 0, nil
}

func TestEngineExposesNonZeroExitCodeAndRunShellSchema(t *testing.T) {
	var calls atomic.Int32
	var seenToolMsg string
	var sawWorkdirProp, sawBackgroundProp, sawShellJobTool bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			Tools []struct {
				Function struct {
					Name       string         `json:"name"`
					Parameters map[string]any `json:"parameters"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		n := calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			for _, tl := range body.Tools {
				if tl.Function.Name == "run_shell" {
					if props, _ := tl.Function.Parameters["properties"].(map[string]any); props != nil {
						_, sawWorkdirProp = props["workdir"]
						_, sawBackgroundProp = props["background"]
					}
				}
				if tl.Function.Name == "shell_job" {
					sawShellJobTool = true
				}
			}
			fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc_fail\",\"type\":\"function\",\"function\":{\"name\":\"run_shell\",\"arguments\":\"{\\\"command\\\":\\\"fail-with-stdout\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		seenToolMsg = body.Messages[len(body.Messages)-1].Content
		fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"saw failure\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	eng := NewEngine(4, nil)
	var uiContent string
	var uiExit int
	err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID:       "req-ec",
		Atespace:    "default",
		TaskName:    "coder",
		SessionID:   "s1",
		UserMessage: "run build",
		SandboxExec: &exitCodeSandboxExec{},
		ModelCfg:    bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "m"},
	}, func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventToolResult && ev.ExitCode != nil {
			uiContent = ev.Content
			uiExit = *ev.ExitCode
		}
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if !sawWorkdirProp || !sawBackgroundProp || !sawShellJobTool {
		t.Fatalf("expected run_shell(workdir, background) and shell_job schema: workdir=%v bg=%v job=%v", sawWorkdirProp, sawBackgroundProp, sawShellJobTool)
	}
	if denied := resolveAllowedSandboxTools("all", nil, []string{"run_shell"}, nil, nil, true); denied["run_shell"] || denied["shell_job"] {
		t.Fatalf("denying run_shell should also disable shell_job, got %v", denied)
	}
	if uiExit != 2 || uiContent != "compiling...\nfound 1 error" {
		t.Fatalf("expected UI tool_result to remain clean with structured exit code, got exit=%d content=%q", uiExit, uiContent)
	}
	if !strings.Contains(seenToolMsg, "found 1 error") || !strings.Contains(seenToolMsg, "[exit_code: 2]") {
		t.Fatalf("expected LLM tool message to include [exit_code: 2], got %q", seenToolMsg)
	}
}

type policyTestSandboxExec struct {
	mu    sync.Mutex
	calls []string
}

func (p *policyTestSandboxExec) ExecuteTool(_ context.Context, req SandboxToolCall) (string, int, []protocol.ArtifactInfo) {
	p.mu.Lock()
	p.calls = append(p.calls, req.ToolName)
	p.mu.Unlock()
	if req.ToolName == "find_files" {
		return "a.txt\nb.txt", 0, nil
	}
	return "SHELL_OK_APPROVED", 0, nil
}

func TestEngineToolPermissionsWildcardPrecedenceAndApproval(t *testing.T) {
	perms := map[string]string{
		"*":          "deny",
		"list_files": "allow",
		"run_shell":  "ask",
		"write_file": "deny",
	}
	allowed := resolveAllowedSandboxTools("all", nil, nil, perms, nil, true)
	if !allowed["find_files"] || !allowed["run_shell"] {
		t.Fatalf("expected specific allow/ask rules to override *:deny, got %v", allowed)
	}
	for _, hidden := range []string{"write_file", "edit_file", "read_file", "grep_search", "publish_artifact", "shell_job"} {
		if allowed[hidden] {
			t.Fatalf("expected %s to remain denied under *:deny, got %v", hidden, allowed)
		}
	}

	step := 0
	var sawTools []string
	var toolMsgs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		step++
		w.Header().Set("Content-Type", "text/event-stream")
		switch step {
		case 1:
			for _, tl := range body.Tools {
				sawTools = append(sawTools, tl.Function.Name)
			}
			// Call find_files (allow), write_file (hallucinated denied tool -> defense-in-depth deny), and run_shell (ask).
			fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc_1\",\"type\":\"function\",\"function\":{\"name\":\"find_files\",\"arguments\":\"{\\\"path\\\":\\\".\\\"}\"}},{\"index\":1,\"id\":\"tc_2\",\"type\":\"function\",\"function\":{\"name\":\"write_file\",\"arguments\":\"{\\\"path\\\":\\\"x\\\",\\\"content\\\":\\\"y\\\"}\"}},{\"index\":2,\"id\":\"tc_3\",\"type\":\"function\",\"function\":{\"name\":\"run_shell\",\"arguments\":\"{\\\"command\\\":\\\"echo hi\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			for _, m := range body.Messages {
				if m.Role == "tool" {
					toolMsgs = append(toolMsgs, m.Content)
				}
			}
			fmt.Fprint(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"ALL_DONE\"}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}
	}))
	defer srv.Close()

	broker := runtime.NewApprovalBroker()
	sb := &policyTestSandboxExec{}
	eng := NewEngine(4, nil)
	approvalCount := 0
	err := eng.RunTurn(context.Background(), TurnRequest{
		ReqID:           "req-perm",
		Atespace:        "default",
		TaskName:        "guarded",
		SessionID:       "s1",
		UserMessage:     "test permissions",
		ToolPermissions: perms,
		ApprovalBroker:  broker,
		SandboxExec:     sb,
		ModelCfg:        bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "m"},
	}, func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventApprovalRequest {
			approvalCount++
			if ev.Tool != "run_shell" {
				t.Errorf("unexpected approval requested for tool %q", ev.Tool)
			}
			go broker.Resolve(ev.ApprovalID, runtime.ApprovalDecision{Approved: true, Reason: "ok"})
		}
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if approvalCount != 1 {
		t.Fatalf("expected exactly 1 approval (for run_shell), got %d", approvalCount)
	}
	if len(sawTools) != 2 || !slices.Contains(sawTools, "find_files") || !slices.Contains(sawTools, "run_shell") {
		t.Fatalf("expected exposed schema [run_shell, find_files], got %v", sawTools)
	}
	if len(sb.calls) != 2 || sb.calls[0] != "find_files" || sb.calls[1] != "run_shell" {
		t.Fatalf("expected sandbox calls [find_files, run_shell], got %v", sb.calls)
	}
	if !slices.ContainsFunc(toolMsgs, func(s string) bool { return strings.Contains(s, "denied by tool permission policy") }) {
		t.Fatalf("expected defense-in-depth policy deny message for hallucinated write_file, got %v", toolMsgs)
	}
}
