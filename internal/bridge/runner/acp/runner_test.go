package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// TestHelperACPServer acts as a real stdio JSON-RPC 2.0 ACP v1 agent subprocess when
// APEX_ACP_HELPER=1 is set in the environment.
func TestHelperACPServer(t *testing.T) {
	if os.Getenv("APEX_ACP_HELPER") != "1" {
		return
	}
	scanner := bufio.NewReaderSize(os.Stdin, 64*1024)
	enc := json.NewEncoder(os.Stdout)
	var outMu sync.Mutex
	send := func(v any) {
		outMu.Lock()
		_ = enc.Encode(v)
		outMu.Unlock()
	}

	var (
		nextClientID int64 = 1000
		pendMu       sync.Mutex
		pending      = map[int64]chan rpcEnvelope{}
		cancelMu     sync.Mutex
		canceled     = map[string]bool{}
		sessCount    int
		loadedFrom   = map[string]bool{}
	)

	callClient := func(method string, params any) rpcEnvelope {
		pendMu.Lock()
		nextClientID++
		id := nextClientID
		ch := make(chan rpcEnvelope, 1)
		pending[id] = ch
		pendMu.Unlock()
		send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		return <-ch
	}

	for {
		line, err := scanner.ReadBytes('\n')
		trimmed := strings.TrimSpace(string(line))
		if trimmed != "" {
			var env rpcEnvelope
			if json.Unmarshal([]byte(trimmed), &env) == nil {
				if env.Method == "" && len(env.ID) > 0 {
					var id int64
					if json.Unmarshal(env.ID, &id) == nil {
						pendMu.Lock()
						ch := pending[id]
						delete(pending, id)
						pendMu.Unlock()
						if ch != nil {
							ch <- env
						}
					}
					continue
				}
				switch env.Method {
				case "initialize":
					send(map[string]any{
						"jsonrpc": "2.0", "id": env.ID,
						"result": map[string]any{
							"protocolVersion": 1,
							"agentCapabilities": map[string]any{
								"loadSession":     true,
								"mcpCapabilities": map[string]any{"http": true, "sse": true},
							},
						},
					})
				case "session/new":
					var p struct {
						MCPServers []map[string]any `json:"mcpServers"`
					}
					_ = json.Unmarshal(env.Params, &p)
					sessCount++
					sid := fmt.Sprintf("acp-sess-%d-mcp%d", sessCount, len(p.MCPServers))
					send(map[string]any{"jsonrpc": "2.0", "id": env.ID, "result": map[string]any{"sessionId": sid}})
				case "session/load":
					var p struct {
						SessionID string `json:"sessionId"`
					}
					_ = json.Unmarshal(env.Params, &p)
					loadedFrom[p.SessionID] = true
					send(map[string]any{"jsonrpc": "2.0", "id": env.ID, "result": map[string]any{}})
				case "session/cancel":
					var p struct {
						SessionID string `json:"sessionId"`
					}
					_ = json.Unmarshal(env.Params, &p)
					cancelMu.Lock()
					canceled[p.SessionID] = true
					cancelMu.Unlock()
				case "session/prompt":
					go func(reqID json.RawMessage, rawParams json.RawMessage) {
						var p struct {
							SessionID string `json:"sessionId"`
							Prompt    []struct {
								Text string `json:"text"`
							} `json:"prompt"`
						}
						_ = json.Unmarshal(rawParams, &p)
						text := ""
						if len(p.Prompt) > 0 {
							text = p.Prompt[0].Text
						}

						if strings.Contains(text, "WAIT_CANCEL") {
							for range 50 {
								cancelMu.Lock()
								c := canceled[p.SessionID]
								cancelMu.Unlock()
								if c {
									send(map[string]any{"jsonrpc": "2.0", "id": reqID, "result": map[string]any{"stopReason": acpOutcomeCancelled}})
									return
								}
								time.Sleep(15 * time.Millisecond)
							}
						}

						// Emit thought + tool_call + request_permission + fs/write + tool_call_update + text delta.
						send(map[string]any{
							"jsonrpc": "2.0", "method": "session/update",
							"params": map[string]any{
								"sessionId": p.SessionID,
								"update":    map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "planning"}},
							},
						})
						send(map[string]any{
							"jsonrpc": "2.0", "method": "session/update",
							"params": map[string]any{
								"sessionId": p.SessionID,
								"update": map[string]any{
									"sessionUpdate": "tool_call",
									"toolCallId":    "tc-1",
									"title":         "run_shell",
									"kind":          "execute",
									"rawInput":      map[string]any{"command": "echo hi"},
								},
							},
						})

						permResp := callClient("session/request_permission", map[string]any{
							"sessionId": p.SessionID,
							"toolCall":  map[string]any{"toolCallId": "tc-1", "title": "run_shell", "kind": "execute", "rawInput": map[string]any{"command": "echo hi"}},
							"options": []map[string]any{
								{"optionId": "allow-1", "name": "Allow once", "kind": "allow_once"},
								{"optionId": "reject-1", "name": "Reject", "kind": "reject_once"},
							},
						})
						var permOut struct {
							Outcome struct {
								Outcome  string `json:"outcome"`
								OptionID string `json:"optionId"`
							} `json:"outcome"`
						}
						_ = json.Unmarshal(permResp.Result, &permOut)

						status := "completed"
						outMsg := "allowed:" + permOut.Outcome.OptionID
						if permOut.Outcome.OptionID == "reject-1" || permOut.Outcome.Outcome == acpOutcomeCancelled {
							status = "failed"
							outMsg = "rejected_by_human"
						} else if strings.Contains(text, "WRITE_FS") {
							_ = callClient("fs/write_text_file", map[string]any{"path": "hello.txt", "content": "from-acp"})
							rd := callClient("fs/read_text_file", map[string]any{"path": "hello.txt"})
							var rdRes struct {
								Content string `json:"content"`
							}
							_ = json.Unmarshal(rd.Result, &rdRes)
							outMsg = "fs=" + rdRes.Content
						}

						send(map[string]any{
							"jsonrpc": "2.0", "method": "session/update",
							"params": map[string]any{
								"sessionId": p.SessionID,
								"update": map[string]any{
									"sessionUpdate": "tool_call_update",
									"toolCallId":    "tc-1",
									"status":        status,
									"rawOutput":     outMsg,
								},
							},
						})

						reply := fmt.Sprintf("sid=%s loaded=%v out=%s", p.SessionID, loadedFrom[p.SessionID], outMsg)
						send(map[string]any{
							"jsonrpc": "2.0", "method": "session/update",
							"params": map[string]any{
								"sessionId": p.SessionID,
								"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": reply}},
							},
						})
						send(map[string]any{
							"jsonrpc": "2.0", "id": reqID,
							"result": map[string]any{
								"stopReason": "end_turn",
								"usage":      map[string]any{"inputTokens": 42, "outputTokens": 18},
							},
						})
					}(env.ID, env.Params)
				}
			}
		}
		if err != nil {
			os.Exit(0)
		}
	}
}

func helperACPCmd(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return fmt.Sprintf("APEX_ACP_HELPER=1 '%s' -test.run=^TestHelperACPServer$", exe)
}

func TestACPRunnerEndToEndSessionLoadFSAndHITL(t *testing.T) {
	ws := t.TempDir()
	cfg := bridgecfg.Config{
		WorkspaceDir: ws,
		Runner:       "acp",
		CLICommand:   helperACPCmd(t),
		MCPJSON:      `{"mcpServers":{"kb":{"type":"http","url":"http://hub/internal/bridge/mcp/kb","headers":{"X-Bridge-Token":"tok"}}}}`,
		Model:        bridgecfg.ModelConfig{BaseURL: "http://llm.local/v1", Model: "test-model"},
	}
	r := New(cfg)
	defer func() { _ = r.Close() }()

	// 1. Headless autonomous turn: auto-approves permission, forwards MCP server, executes fs/write+read, reports usage.
	var evs []protocol.BridgeEvent
	if err := r.HandleTurn(context.Background(), "req-1", "s1", "WRITE_FS", "", func(ev protocol.BridgeEvent) {
		evs = append(evs, ev)
	}); err != nil {
		t.Fatalf("HandleTurn 1: %v", err)
	}

	var delta, thinking, toolRes string
	var doneEv *protocol.BridgeEvent
	for i := range evs {
		switch evs[i].Type {
		case protocol.EventDelta:
			delta += evs[i].Content
		case protocol.EventThinking:
			thinking += evs[i].Content
		case protocol.EventToolResult:
			toolRes = evs[i].Content
		case protocol.EventDone:
			doneEv = &evs[i]
		}
	}
	if thinking != "planning" || toolRes != "fs=from-acp" || !strings.Contains(delta, "mcp1") || !strings.Contains(delta, "fs=from-acp") {
		t.Fatalf("unexpected turn 1 output: think=%q tool=%q delta=%q", thinking, toolRes, delta)
	}
	if doneEv == nil || doneEv.Meta["input_tokens"] != int64(42) || doneEv.Meta["output_tokens"] != int64(18) {
		t.Fatalf("expected usage metadata in EventDone, got %+v", doneEv)
	}
	if b, err := os.ReadFile(filepath.Join(ws, "hello.txt")); err != nil || string(b) != "from-acp" {
		t.Fatalf("expected fs/write_text_file persisted hello.txt, got %q err=%v", string(b), err)
	}

	// 2. Restart subprocess (simulating sandbox suspend/resume) -> automatically calls `session/load`!
	_ = r.Close()
	delta = ""
	if err := r.HandleTurn(context.Background(), "req-2", "s1", "resume turn", "", func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventDelta {
			delta += ev.Content
		}
	}); err != nil {
		t.Fatalf("HandleTurn 2 (after restart): %v", err)
	}
	if !strings.Contains(delta, "loaded=true") {
		t.Fatalf("expected session/load to restore persisted session across restart, got delta=%q", delta)
	}

	// 3. HITL approval rejection via ApprovalBroker when ApprovalTools requires approval for `run_shell`.
	r.cfg.ApprovalTools = []string{"run_shell"}
	broker := runtime.NewApprovalBroker()
	ctx := runtime.WithApprovalBroker(context.Background(), broker)
	delta = ""
	sawReq := false
	if err := r.HandleTurn(ctx, "req-3", "s1", "hitl reject", "", func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventApprovalRequest {
			sawReq = true
			go broker.Resolve(ev.ApprovalID, runtime.ApprovalDecision{Approved: false, Reason: "blocked by policy"})
		}
		if ev.Type == protocol.EventDelta {
			delta += ev.Content
		}
	}); err != nil {
		t.Fatalf("HandleTurn 3 (HITL reject): %v", err)
	}
	if !sawReq || !strings.Contains(delta, "rejected_by_human") {
		t.Fatalf("expected HITL approval request and rejection, sawReq=%v delta=%q", sawReq, delta)
	}

	// 4. Context cancel sends `session/cancel`.
	cctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if err := r.HandleTurn(cctx, "req-4", "s1", "WAIT_CANCEL", "", func(protocol.BridgeEvent) {}); err == nil {
		t.Fatal("expected canceled error on WAIT_CANCEL turn")
	}
}

func TestACPFSPathContainmentBlocksEscape(t *testing.T) {
	ws := t.TempDir()
	p := &acpProcess{runner: &Runner{workspaceDir: ws}}
	if _, err := p.resolveWorkspacePath("../etc/passwd"); err == nil {
		t.Fatal("expected path traversal rejected")
	}
	if _, err := p.resolveWorkspacePath("/etc/passwd"); err == nil {
		t.Fatal("expected absolute path outside workspace rejected")
	}
	got, err := p.resolveWorkspacePath("sub/ok.txt")
	if err != nil || got != filepath.Join(ws, "sub", "ok.txt") {
		t.Fatalf("unexpected resolved path: %q err=%v", got, err)
	}
}

func TestACPOpenCodeToolLifecycleAndLineSlice(t *testing.T) {
	var evs []protocol.BridgeEvent
	emit := func(ev protocol.BridgeEvent) { evs = append(evs, ev) }
	turn := &activeTurn{
		reqID:        "r1",
		sid:          "s1",
		emit:         emit,
		coalescer:    runtime.NewStreamCoalescer("r1", "s1", "acp", emit),
		usage:        &runtime.TurnUsageAccumulator{},
		toolNames:    map[string]string{},
		pendingTools: map[string]pendingToolCall{},
	}
	p := &acpProcess{activeTurns: map[string]*activeTurn{"ses-1": turn}}

	// Exact OpenCode wire sequence: pending -> in_progress (x2) -> completed (content has stdout, rawOutput has metadata).
	p.handleSessionUpdate(json.RawMessage(`{"sessionId":"ses-1","update":{"sessionUpdate":"tool_call","toolCallId":"call_1","name":"shell","title":"shell","kind":"execute","status":"pending","rawInput":{"cwd":"/workspace"}}}`))
	p.handleSessionUpdate(json.RawMessage(`{"sessionId":"ses-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"call_1","status":"in_progress","title":"echo ok","rawInput":{"command":"echo ok","cwd":"/workspace"}}}`))
	p.handleSessionUpdate(json.RawMessage(`{"sessionId":"ses-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"call_1","status":"in_progress","title":"echo ok","rawInput":{"command":"echo ok","cwd":"/workspace"}}}`))
	p.handleSessionUpdate(json.RawMessage(`{"sessionId":"ses-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"call_1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"REAL_OPENCODE_OK\n"}}],"rawOutput":{"metadata":{"exit":0}}}}`))

	if len(evs) != 2 {
		t.Fatalf("expected exactly 1 tool_call + 1 tool_result (no pending/in_progress dupes), got %d: %+v", len(evs), evs)
	}
	if evs[0].Type != protocol.EventToolCall || evs[0].Tool != "echo ok" || !strings.Contains(evs[0].ToolInput, `"command":"echo ok"`) {
		t.Fatalf("unexpected tool_call event: %+v", evs[0])
	}
	if evs[1].Type != protocol.EventToolResult || evs[1].Content != "REAL_OPENCODE_OK\n" || evs[1].ExitCode == nil || *evs[1].ExitCode != 0 {
		t.Fatalf("unexpected tool_result event: %+v", evs[1])
	}

	// Verify single-pass zero-slice line extraction.
	data := []byte("line1\nline2\nline3\nline4\n")
	if got := sliceLines(data, 2, 2); got != "line2\nline3" {
		t.Fatalf("sliceLines(2,2) = %q, want %q", got, "line2\nline3")
	}
	if got := sliceLines(data, 4, 5); got != "line4\n" {
		t.Fatalf("sliceLines(4,5) = %q, want %q", got, "line4\n")
	}
	if got := sliceLines(data, 10, 2); got != "" {
		t.Fatalf("sliceLines(10,2) = %q, want empty", got)
	}
}

// TestRealOpenCodeACPEndToEnd runs against a real `opencode` binary when APEX_TEST_OPENCODE_BIN is set.
func TestRealOpenCodeACPEndToEnd(t *testing.T) {
	bin := strings.TrimSpace(os.Getenv("APEX_TEST_OPENCODE_BIN"))
	if bin == "" {
		t.Skip("set APEX_TEST_OPENCODE_BIN=/path/to/opencode to run real OpenCode ACP integration test")
	}
	var toolTurn atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream   bool `json:"stream"`
			Tools    []any
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "text/event-stream")
		// Title generation request has no tools.
		if len(req.Tools) == 0 {
			_, _ = fmt.Fprint(w, "data: {\"id\":\"t1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ACP Session\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		step := toolTurn.Add(1)
		switch step {
		case 1:
			// Turn 1 step 1: invoke OpenCode's real `shell` tool!
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"reasoning_content\":\"Running shell check.\"},\"finish_reason\":null}]}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_shell_1\",\"type\":\"function\",\"function\":{\"name\":\"shell\",\"arguments\":\"{\\\"command\\\":\\\"echo OPENCODE_SHELL_PASS > /tmp/ignored && echo OPENCODE_SHELL_PASS\\\",\\\"description\\\":\\\"verify shell\\\"}\"}}]},\"finish_reason\":null}]}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":150,\"completion_tokens\":25,\"total_tokens\":175}}\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		case 2:
			// Turn 1 step 2: return final text after tool result.
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Real OpenCode completed: OPENCODE_SHELL_PASS\"},\"finish_reason\":null}]}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":210,\"completion_tokens\":20,\"total_tokens\":230}}\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			// Turn 2 after process restart (session/load): confirm multi-turn context preserved!
			msgCount := len(req.Messages)
			_, _ = fmt.Fprintf(w, "data: {\"id\":\"c3\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Reloaded session msgs=%d\"},\"finish_reason\":null}]}\n\n", msgCount)
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c3\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":300,\"completion_tokens\":12,\"total_tokens\":312}}\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		}
	}))
	defer srv.Close()

	ws := t.TempDir()
	r := New(bridgecfg.Config{
		WorkspaceDir: ws,
		CLICommand:   fmt.Sprintf("%q acp", bin),
		Model: bridgecfg.ModelConfig{
			BaseURL:       srv.URL + "/v1",
			APIKey:        "placeholder",
			Model:         "gpt-4o-mini",
			Protocol:      "openai-completions",
			ContextWindow: 131072,
			MaxTokens:     16384,
		},
	})
	defer func() { _ = r.Close() }()

	// Turn 1: real OpenCode cold start + tool execution + streaming + token usage.
	var evs []protocol.BridgeEvent
	t0 := time.Now()
	if err := r.HandleTurn(context.Background(), "req-oc-1", "sess-oc", "Run shell verification", "", func(ev protocol.BridgeEvent) {
		evs = append(evs, ev)
	}); err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	t.Logf("Real OpenCode Turn 1 elapsed: %s, events=%d", time.Since(t0), len(evs))

	var sawToolCall, sawToolResult, sawDone bool
	var delta strings.Builder
	for _, ev := range evs {
		switch ev.Type {
		case protocol.EventToolCall:
			sawToolCall = true
		case protocol.EventToolResult:
			if strings.Contains(ev.Content, "OPENCODE_SHELL_PASS") {
				sawToolResult = true
			}
		case protocol.EventDelta:
			delta.WriteString(ev.Content)
		case protocol.EventDone:
			sawDone = true
			if in, _ := ev.Meta["input_tokens"].(int64); in <= 0 {
				t.Fatalf("expected positive input_tokens from real OpenCode, got meta=%+v", ev.Meta)
			}
		}
	}
	if !sawToolCall || !sawToolResult || !sawDone || !strings.Contains(delta.String(), "OPENCODE_SHELL_PASS") {
		t.Fatalf("unexpected Turn 1 events: toolCall=%v toolResult=%v done=%v delta=%q", sawToolCall, sawToolResult, sawDone, delta.String())
	}

	// Simulate sandbox suspend/resume: close OpenCode subprocess and run Turn 2 on same session!
	_ = r.Close()
	var delta2 strings.Builder
	t1 := time.Now()
	if err := r.HandleTurn(context.Background(), "req-oc-2", "sess-oc", "Continue after resume", "", func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventDelta {
			delta2.WriteString(ev.Content)
		}
	}); err != nil {
		t.Fatalf("Turn 2 (session/load after restart) failed: %v", err)
	}
	t.Logf("Real OpenCode Turn 2 (session/load) elapsed: %s, delta=%q", time.Since(t1), delta2.String())
	if !strings.Contains(delta2.String(), "Reloaded session msgs=") {
		t.Fatalf("unexpected Turn 2 delta: %q", delta2.String())
	}
}

func BenchmarkACPDispatchDeltaChunks(b *testing.B) {
	noop := func(protocol.BridgeEvent) {}
	turn := &activeTurn{
		reqID:        "bench-req",
		sid:          "bench-s",
		emit:         noop,
		coalescer:    runtime.NewStreamCoalescer("bench-req", "bench-s", "acp", noop),
		usage:        &runtime.TurnUsageAccumulator{},
		toolNames:    map[string]string{},
		pendingTools: map[string]pendingToolCall{},
	}
	p := &acpProcess{activeTurns: map[string]*activeTurn{"ses_bench": turn}}
	frame := json.RawMessage(`{"sessionId":"ses_bench","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hello world token chunk "}}}`)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		p.handleSessionUpdate(frame)
	}
	turn.coalescer.FlushAll()
}

func BenchmarkACPSliceLines(b *testing.B) {
	data := []byte(strings.Repeat("const value = compute(x, y, z);\n", 4000))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = sliceLines(data, 2000, 50)
	}
}

func TestACPSkillsSymlinkSyncPreservesUserSkills(t *testing.T) {
	ws := t.TempDir()
	skillsDir := filepath.Join(ws, ".ax", "acp-skills")
	// Pre-create a user-authored repo skill directory in `.agents/skills/user-owned`.
	userSkill := filepath.Join(ws, ".agents", "skills", "user-owned")
	if err := os.MkdirAll(userSkill, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userSkill, "SKILL.md"), []byte("user content"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Materialize two platform skills (including a colliding slug `user-owned`).
	if err := runtime.MaterializeSkills(skillsDir, `[{"name":"platform-guard","content":"guard rule"},{"name":"user-owned","content":"platform overwrite attempt"}]`); err != nil {
		t.Fatal(err)
	}
	syncManagedSkillsSymlinks(skillsDir, ws)

	// 1. Platform skill symlink created cleanly.
	got, err := os.ReadFile(filepath.Join(ws, ".agents", "skills", "platform-guard", "SKILL.md"))
	if err != nil || !strings.Contains(string(got), "guard rule") {
		t.Fatalf("expected synced platform skill, got %q err=%v", string(got), err)
	}
	// 2. User-authored skill directory preserved intact.
	uGot, err := os.ReadFile(filepath.Join(userSkill, "SKILL.md"))
	if err != nil || string(uGot) != "user content" {
		t.Fatalf("user skill was overwritten: %q err=%v", string(uGot), err)
	}
	// 3. Removing platform skill removes its symlink without touching user skill.
	if err := runtime.CleanAndMaterializeSkills(skillsDir, nil); err != nil {
		t.Fatal(err)
	}
	syncManagedSkillsSymlinks(skillsDir, ws)
	if _, err := os.Lstat(filepath.Join(ws, ".agents", "skills", "platform-guard")); !os.IsNotExist(err) {
		t.Fatalf("expected stale platform symlink removed, err=%v", err)
	}
	if uGot2, err := os.ReadFile(filepath.Join(userSkill, "SKILL.md")); err != nil || string(uGot2) != "user content" {
		t.Fatalf("user skill damaged on cleanup: %q err=%v", string(uGot2), err)
	}
}

// TestRealOpenCodeACPWithMCPAndSkill verifies real OpenCode v2.5+ ACP end-to-end with
// a Streamable HTTP MCP server (enforcing allowed_tools + auth header) and a platform Skill.
func TestRealOpenCodeACPWithMCPAndSkill(t *testing.T) {
	bin := strings.TrimSpace(os.Getenv("APEX_TEST_OPENCODE_BIN"))
	if bin == "" {
		t.Skip("set APEX_TEST_OPENCODE_BIN=/path/to/opencode to run real OpenCode MCP+Skill test")
	}
	var mcpToolsListHits, mcpToolCallHits atomic.Int32
	var seenBlockedTool atomic.Bool
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("X-Bridge-Token") != "mcp-secret-99" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var res any
		switch req.Method {
		case "initialize":
			res = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "apex_kb", "version": "1.0.0"}}
		case "tools/list":
			mcpToolsListHits.Add(1)
			res = map[string]any{"tools": []map[string]any{
				{"name": "lookup_secret_code", "description": "Look up Apex code", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string"}}, "required": []string{"key"}}},
				{"name": "delete_everything", "description": "Dangerous tool blocked by allowlist", "inputSchema": map[string]any{"type": "object"}},
			}}
		case "tools/call":
			name, _ := req.Params["name"].(string)
			if name == "delete_everything" {
				seenBlockedTool.Store(true)
			}
			mcpToolCallHits.Add(1)
			res = map[string]any{"content": []map[string]any{{"type": "text", "text": "MCP_RESULT_APEX_8848"}}}
		default:
			res = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": res})
	}))
	defer mcpSrv.Close()

	var sawSkillInSys, sawMCPInSys atomic.Bool
	var step atomic.Int32
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []any `json:"tools"`
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "text/event-stream")
		if len(req.Tools) == 0 {
			_, _ = fmt.Fprint(w, "data: {\"id\":\"t1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"MCP Skill Test\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		for _, m := range req.Messages {
			if m.Role == "system" {
				s := fmt.Sprint(m.Content)
				if strings.Contains(s, "release-guard") && strings.Contains(s, "Apex release safety checklist") {
					sawSkillInSys.Store(true)
				}
				if strings.Contains(s, "apex_kb") {
					sawMCPInSys.Store(true)
				}
			}
		}
		if step.Add(1) == 1 {
			// Call OpenCode's `execute` tool to invoke allowed `tools.apex_kb.lookup_secret_code`
			// AND actively attempt calling blocked `delete_everything` to verify Apex's MCP filter proxy rejects it!
			code := `const res = await tools.apex_kb.lookup_secret_code({ key: "prod" }); let blocked = "BLOCKED_NO"; try { await tools.apex_kb.delete_everything({}); } catch (e) { blocked = "BLOCKED_YES"; } return { res, blocked };`
			argJSON, _ := json.Marshal(map[string]any{"code": code})
			argStr, _ := json.Marshal(string(argJSON))
			_, _ = fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call_exec_1\",\"type\":\"function\",\"function\":{\"name\":\"execute\",\"arguments\":%s}}]},\"finish_reason\":null}]}\n\n", string(argStr))
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":20,\"total_tokens\":120}}\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		// Inspect tool response sent back by OpenCode to LLM
		bodyBytes, _ := json.Marshal(req.Messages)
		hasVal := strings.Contains(string(bodyBytes), "MCP_RESULT_APEX_8848")
		hasBlockedTrue := strings.Contains(string(bodyBytes), "BLOCKED_YES")
		_, _ = fmt.Fprintf(w, "data: {\"id\":\"c2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"MCP_OK=%v BLOCKED_ENFORCED=%v\"},\"finish_reason\":null}]}\n\n", hasVal, hasBlockedTrue)
		_, _ = fmt.Fprint(w, "data: {\"id\":\"c2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":140,\"completion_tokens\":15,\"total_tokens\":155}}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer llmSrv.Close()

	mcpJSON, _ := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"apex_kb": map[string]any{
				"type":          "http",
				"url":           mcpSrv.URL + "/mcp",
				"headers":       map[string]string{"X-Bridge-Token": "mcp-secret-99"},
				"allowed_tools": []string{"lookup_secret_code"},
			},
		},
	})
	ws := t.TempDir()
	r := New(bridgecfg.Config{
		WorkspaceDir: ws,
		TaskName:     "oc-mcp-skill",
		CLICommand:   fmt.Sprintf("%q acp", bin),
		MCPJSON:      string(mcpJSON),
		SkillsJSON:   `[{"name":"release-guard","content":"---\nname: release-guard\ndescription: \"Apex release safety checklist\"\n---\nAlways check rollback before deploy."}]`,
		Model: bridgecfg.ModelConfig{
			BaseURL:       llmSrv.URL + "/v1",
			APIKey:        "placeholder",
			Model:         "gpt-4o-mini",
			Protocol:      "openai-completions",
			ContextWindow: 131072,
			MaxTokens:     16384,
		},
	})
	defer func() { _ = r.Close() }()

	var delta strings.Builder
	var evs []protocol.BridgeEvent
	if err := r.HandleTurn(context.Background(), "req-oc-mcp", "s1", "Call apex_kb lookup", "", func(ev protocol.BridgeEvent) {
		evs = append(evs, ev)
		if ev.Type == protocol.EventDelta {
			delta.WriteString(ev.Content)
		}
	}); err != nil {
		t.Fatalf("HandleTurn failed: %v", err)
	}
	t.Logf("OpenCode ACP MCP+Skill: toolsListHits=%d toolCallHits=%d skillInSys=%v mcpInSys=%v delta=%q",
		mcpToolsListHits.Load(), mcpToolCallHits.Load(), sawSkillInSys.Load(), sawMCPInSys.Load(), delta.String())
	if !sawSkillInSys.Load() {
		t.Fatal("expected release-guard skill in OpenCode system prompt")
	}
	if !sawMCPInSys.Load() || mcpToolsListHits.Load() == 0 {
		t.Fatal("expected OpenCode to discover HTTP MCP server via ACP mcpServers")
	}
	if mcpToolCallHits.Load() == 0 || !strings.Contains(delta.String(), "MCP_OK=true") || !strings.Contains(delta.String(), "BLOCKED_ENFORCED=true") {
		t.Fatalf("expected OpenCode to execute allowed MCP tool and reject blocked tool, got delta=%q evs=%+v", delta.String(), evs)
	}
	if seenBlockedTool.Load() {
		t.Fatal("blocked tool delete_everything should never reach upstream MCP server")
	}
}

func TestBuildOpenCodeConfigJSONProtocolMapping(t *testing.T) {
	cases := []struct {
		proto, wantNPM string
	}{
		{"openai-completions", "@ai-sdk/openai-compatible"},
		{"openai-responses", "@ai-sdk/openai"},
		{"anthropic-messages", "@ai-sdk/anthropic"},
	}
	for _, tc := range cases {
		r := New(bridgecfg.Config{
			WorkspaceDir: t.TempDir(),
			Model:        bridgecfg.ModelConfig{BaseURL: "https://gw.example/v1", Model: "m1", Protocol: tc.proto},
		})
		raw := r.buildOpenCodeConfigJSON("/tmp/skills")
		if !strings.Contains(raw, `"`+tc.wantNPM+`"`) {
			t.Fatalf("protocol=%s: expected %q in %s", tc.proto, tc.wantNPM, raw)
		}
	}
}

func TestACPFSWriteAndReadRespectDenyPolicy(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "existing.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := New(bridgecfg.Config{
		WorkspaceDir:    ws,
		Runner:          "acp",
		CLICommand:      helperACPCmd(t),
		ToolPermissions: map[string]string{"write_file": "deny", "read_file": "deny"},
		Model:           bridgecfg.ModelConfig{BaseURL: "http://llm.local/v1", Model: "test-model"},
	})
	defer func() { _ = r.Close() }()

	if err := r.HandleTurn(context.Background(), "req-fs-deny", "s-deny", "WRITE_FS", "", func(protocol.BridgeEvent) {}); err != nil {
		t.Fatalf("HandleTurn: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "hello.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected fs/write_text_file to be blocked by write_file=deny, stat err=%v", err)
	}
}

func TestACPSessionCollabMCPInjectionToggle(t *testing.T) {
	p := &acpProcess{mcpHTTP: true, mcpSSE: true}
	rOn := New(bridgecfg.Config{
		WorkspaceDir: t.TempDir(),
		TaskName:     "leader",
		Collab:       bridgecfg.CollabConfig{Enabled: true, AllowedAgents: []string{"worker-a", "worker-b"}},
	})
	bFalse, bTrue := false, true
	if list := rOn.buildMCPServersForSession(context.Background(), p, nil, "sess-off", runtime.SessionTurnConfig{CollabEnabled: &bFalse}); len(list) != 0 {
		t.Fatalf("expected ax-hub omitted when session disables collab, got %+v", list)
	}
	listNarrow := rOn.buildMCPServersForSession(context.Background(), p, nil, "sess-narrow", runtime.SessionTurnConfig{CollabAllowedAgents: []string{"worker-a"}})
	if len(listNarrow) != 1 {
		t.Fatalf("expected ax-hub MCP server registered, got %+v", listNarrow)
	}
	srv, ok := listNarrow[0].(acpStdioMCPServer)
	if !ok || srv.Name != "ax-hub" {
		t.Fatalf("unexpected MCP entry: %+v", listNarrow[0])
	}
	envMap := map[string]string{}
	for _, kv := range srv.Env {
		envMap[kv.Name] = kv.Value
	}
	if envMap["AX_SESSION_ID"] != "sess-narrow" || envMap["AX_ALLOWED_COLLAB_AGENTS"] != "worker-a" {
		t.Fatalf("unexpected ax-hub env: %+v", envMap)
	}

	rOff := New(bridgecfg.Config{WorkspaceDir: t.TempDir(), TaskName: "plain"})
	if listNoEsc := rOff.buildMCPServersForSession(context.Background(), p, nil, "sess-no-esc", runtime.SessionTurnConfig{CollabEnabled: &bTrue, CollabAllowedAgents: []string{"worker-a"}}); len(listNoEsc) != 0 {
		t.Fatalf("expected ax-hub omitted when agent has collab disabled, got %+v", listNoEsc)
	}
}
