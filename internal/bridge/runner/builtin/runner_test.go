package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/NeverTeaser/apex/internal/bridge/artifact"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type toolCase struct {
	tool, args, has, notHas string
	ok                      bool
}

func testCfg(dir, u string) bridgecfg.Config {
	return bridgecfg.Config{WorkspaceDir: dir, MaxSteps: 30, Model: bridgecfg.ModelConfig{BaseURL: u, APIKey: "placeholder", Model: "test-model", Protocol: "openai-completions", AuthHeaderMode: "bearer", ContextWindow: 131072, MaxTokens: 16384}}
}
func srvHTTP(t *testing.T, fn http.HandlerFunc) *httptest.Server {
	s := httptest.NewServer(fn)
	t.Cleanup(s.Close)
	return s
}
func stepSrv(t *testing.T, steps ...http.HandlerFunc) *httptest.Server {
	var n atomic.Int32
	return srvHTTP(t, func(w http.ResponseWriter, r *http.Request) { steps[min(int(n.Add(1))-1, len(steps)-1)](w, r) })
}
func decMap(r *http.Request) (m map[string]any) { _ = json.NewDecoder(r.Body).Decode(&m); return }
func wJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func sse(lines ...string) http.HandlerFunc {
	body := "data: " + strings.Join(lines, "\n\ndata: ") + "\n\n"
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(body))
	}
}
func writeFiles(dir string, files map[string][]byte) {
	for p, b := range files {
		fp := filepath.Join(dir, p)
		_ = os.MkdirAll(filepath.Dir(fp), 0o755)
		_ = os.WriteFile(fp, b, 0o644)
	}
}
func mkTurns(n int) []chatMessage {
	ms := []chatMessage{{Role: "system", Content: "sys"}}
	for i := range n {
		ms = append(ms, chatMessage{Role: "user", Content: fmt.Sprintf("q%d", i)}, chatMessage{Role: "assistant", Content: fmt.Sprintf("a%d", i)})
	}
	return ms
}
func checkTools(t *testing.T, r *Runner, rt *turnRuntime, ctx context.Context, cases []toolCase) {
	t.Helper()
	for _, tc := range cases {
		if out, code := r.executeTool(ctx, rt, "req-1", tc.tool, tc.args); (code == 0) != tc.ok || (tc.has != "" && !strings.Contains(out, tc.has)) || (tc.notHas != "" && strings.Contains(out, tc.notHas)) {
			t.Fatalf("%s %s: code=%d out=%q", tc.tool, tc.args, code, out)
		}
	}
}
func collectTurn(r *Runner, ctx context.Context, reqID, sid, msg string) (d, th string, tools []string, done protocol.BridgeEvent, err error) {
	err = r.HandleTurn(ctx, reqID, sid, msg, "", func(ev protocol.BridgeEvent) {
		d, th = d+runtime.If(ev.Type == protocol.EventDelta, ev.Content, ""), th+runtime.If(ev.Type == protocol.EventThinking, ev.Content, "")
		if ev.Type == protocol.EventToolResult {
			tools = append(tools, ev.Tool+":"+ev.Content)
		} else if ev.Type == protocol.EventDone {
			done = ev
		}
	})
	return
}
func TestBuiltinWorkspaceToolsEdgeCasesSymlinkAndSessionPersistence(t *testing.T) {
	dir, outside, ctx := t.TempDir(), t.TempDir(), context.Background()
	_ = os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	writeFiles(outside, map[string][]byte{"host.secret": []byte("secret")})
	writeFiles(dir, map[string][]byte{".ax/session.json": []byte(`{"secret":true}`), ".git/config": []byte("secret-git"), "node_modules/pkg/index.js": []byte("foo bar"), "src/main.go": []byte("package main\n\nfunc hello() string {\n\treturn \"foo\"\n}\n\nfunc world() string {\n\treturn \"foo\"\n}\n"), "README.md": []byte("Alpha\nBeta\nGamma\nDelta\n"), "empty.txt": nil, "bin.dat": {0x89, 0x50, 0x4e, 0x00, 0x01}, "short.txt": []byte("line1\nline2\n"), "big.txt": []byte(strings.Repeat("row content\n", 450)), "one.txt": []byte("match-1\nmatch-2\nmatch-3\n")})
	_ = os.Symlink(filepath.Join(outside, "host.secret"), filepath.Join(dir, "escape.txt"))
	_ = os.Symlink(outside, filepath.Join(dir, "escape-dir"))
	cfg := testCfg(dir, "https://example.invalid/v1")
	cfg.SkillsJSON = `[{"name":"go-style","content":"---\nname: go-style\ndescription: Go coding standards\n---\nAlways check returned errors."}]`
	r := New(cfg, nil)
	_ = os.Symlink(filepath.Join(dir, ".ax/session.json"), filepath.Join(dir, "ax-link.json"))
	rt := r.prepareTurnRuntime(ctx, "default", "")
	checkTools(t, r, rt, ctx, []toolCase{
		{"write_file", `{"path":"hello.txt","content":"hello ax"}`, "wrote", "", true}, {"read_file", `{"path":"hello.txt"}`, "1: hello ax", "", true}, {"read_file", `{"path":"../../etc/passwd"}`, "", "", false}, {"run_shell", `{"command":"cat hello.txt"}`, "hello ax", "", true},
		{"read_file", `{"path":"README.md","start_line":2,"end_line":3}`, "2: Beta\n3: Gamma", "1: Alpha", true}, {"find_files", `{"pattern":"**/*.go"}`, "src/main.go", "", true}, {"find_files", `{}`, "README.md", ".git", true}, {"grep_search", `{"pattern":"FOO","include":"*.go","case_insensitive":true}`, "src/main.go:8:", "node_modules", true},
		{"edit_file", `{"path":"src/main.go","old_text":"foo","new_text":"bar"}`, "", "", false}, {"edit_file", `{"path":"src/main.go","old_text":"foo","new_text":"bar","replace_all":true}`, "2 replacement", "", true}, {"read_skill", `{"name":"go-style"}`, "Always check returned errors.", "", true},
		{"read_file", `{"path":"sub"}`, "is a directory", "", false}, {"read_file", `{"path":"bin.dat"}`, "binary", "", false}, {"read_file", `{"path":"empty.txt"}`, "(empty file)", "", true}, {"read_file", `{"path":"short.txt","start_line":5}`, "exceeds total lines", "", false}, {"read_file", `{"path":"short.txt","start_line":2,"end_line":1}`, "less than start_line", "", false}, {"read_file", `{"path":"big.txt"}`, "showing lines 1-400 of 450", "", true},
		{"edit_file", `{"path":"short.txt","old_text":"","new_text":"x"}`, "non-empty old_text", "", false}, {"edit_file", `{"path":"bin.dat","old_text":"P","new_text":"Q"}`, "binary", "", false}, {"edit_file", `{"path":"short.txt","old_text":"missing","new_text":"x"}`, "not found", "", false}, {"edit_file", `{"path":"short.txt","old_text":"line2","new_text":"line-two"}`, "1 replacement", "", true},
		{"grep_search", `{"pattern":"match","path":"one.txt","max_results":2}`, "capped at 2 matches", "", true}, {"grep_search", `{"pattern":"[unclosed"}`, "invalid regex", "", false}, {"find_files", `{"path":"one.txt"}`, "one.txt", "", true}, {"nonexistent_tool", `{}`, "not enabled", "", false}, {"read_skill", `{"name":"missing"}`, "available skills: go-style", "", false},
	})
	for _, bad := range []string{"escape.txt", "escape-dir/new.txt", ".ax/session.json", "ax-link.json"} {
		if _, err := r.resolvePath(bad); err == nil {
			t.Fatalf("resolvePath(%q) should fail", bad)
		}
	}
	defP, bP := r.sessionPathFor(nil, "default"), r.sessionPathFor(nil, "sess-b")
	defS, bS := r.loadSession("default", "default", defP, rt.systemPrompt), r.loadSession("sess-b", "sess-b", bP, rt.systemPrompt)
	defS.Messages, bS.Messages = append(defS.Messages, chatMessage{Role: "user", Content: "remember 42"}), append(bS.Messages, chatMessage{Role: "user", Content: "secret B"})
	r.saveSession(defP, defS)
	r.saveSession(bP, bS)
	_, e1 := os.Stat(filepath.Join(dir, ".ax/session.json"))
	_, e2 := os.Stat(filepath.Join(dir, ".ax/sessions/sess-b/session.json"))
	r2 := New(testCfg(dir, "https://example.invalid/v1"), nil)
	rdD, rdB := r2.loadSession("default", "default", defP, rt.systemPrompt), r2.loadSession("sess-b", "sess-b", bP, rt.systemPrompt)
	if b, _ := os.ReadFile(filepath.Join(dir, "src/main.go")); strings.Contains(string(b), "foo") || strings.Count(string(b), "bar") != 2 || e1 != nil || e2 != nil || len(rdD.Messages) != 2 || rdD.Messages[1].Content != "remember 42" || len(rdB.Messages) != 2 || rdB.Messages[1].Content != "secret B" {
		t.Fatalf("edit/session persistence failed: %v %v", e1, e2)
	}
}
func TestBuiltinToolModesAndTrimInvariants(t *testing.T) {
	r, ctx := New(testCfg(t.TempDir(), "https://example.invalid"), nil), context.Background()
	ctxNone := runtime.WithRuntimeProfile(ctx, &protocol.BridgeRuntimeProfile{ProfileID: "agt-chat-only", AgentName: "纯对话助手", PromptMode: "append", SystemPrompt: "Answer politely.", ToolMode: "none", Skills: []protocol.BridgeRuntimeSkill{{Name: "tone-guide", Content: "Always be concise and helpful."}}})
	rtNone := r.prepareTurnRuntime(ctxNone, "default", "")
	checkTools(t, r, rtNone, ctxNone, []toolCase{{"run_shell", `{"command":"echo hi"}`, "not enabled", "", false}, {"hub_list_agents", `{}`, "not enabled", "", false}})
	cfgA := testCfg(t.TempDir(), "https://example.invalid")
	cfgA.ToolMode, cfgA.EnabledTools = "allowlist", []string{"read", "grep"}
	rA := New(cfgA, nil)
	rtA := rA.prepareTurnRuntime(ctx, "default", "")
	checkTools(t, rA, rtA, ctx, []toolCase{{"run_shell", `{"command":"echo hi"}`, "not enabled", "", false}})
	msgs := []chatMessage{{Role: "system", Content: "sys"}}
	for range 30 {
		msgs = append(msgs, chatMessage{Role: "user", Content: "u"}, chatMessage{Role: "assistant", ToolCalls: []toolCall{{ID: "c1", Type: "function", Function: toolFunction{Name: "read_file"}}}}, chatMessage{Role: "tool", ToolCallID: "c1", Name: "read_file", Content: "res"}, chatMessage{Role: "assistant", Content: "done"})
	}
	tr1, tr2 := trimConversationMessages(msgs, 10), trimConversationMessages(mkTurns(40), 5)
	if len(rtNone.openAITools) != 0 || !strings.Contains(rtNone.systemPrompt, "Active Skills Instructions:") || !strings.Contains(rtNone.systemPrompt, "Always be concise and helpful.") || !rtA.allowedBuiltins["read_file"] || !rtA.allowedBuiltins["grep_search"] || rtA.allowedBuiltins["run_shell"] || rtA.allowedBuiltins["write_file"] || len(tr1) < 2 || tr1[0].Role != "system" || tr1[1].Role == "tool" || len(tr2) < 2 || tr2[0].Role != "system" || tr2[1].Role != "user" {
		t.Fatalf("tool mode / trim invariants failed")
	}
}
func TestBuiltinPublishArtifactAndCollabDispatch(t *testing.T) {
	dir := t.TempDir()
	writeFiles(dir, map[string][]byte{"summary.md": []byte("# Done\n")})
	srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/bridge/artifacts" {
			wJSON(w, map[string]any{"key": "tasks/default/t1/outputs/summary.md", "size": 7, "download_path": "/api/v1/artifacts/download?key=summary.md"})
		} else {
			_, _ = w.Write([]byte(`{"entries":[{"from":"leader","content":"hello"}]}`))
		}
	})
	cfg := testCfg(dir, "https://example.invalid")
	cfg.PlatformURL, cfg.BridgeToken, cfg.Atespace, cfg.TaskName = srv.URL, "tok-1", "default", "t1"
	r0, r := New(cfg, nil), New(cfg, artifact.NewPublisher(srv.URL, "tok-1", "default", "t1", dir))
	checkTools(t, r0, r0.prepareTurnRuntime(context.Background(), "default", ""), context.Background(), []toolCase{{"publish_artifact", `{"path":"summary.md"}`, "not configured", "", false}})
	ctx := runtime.WithRuntimeProfile(context.Background(), &protocol.BridgeRuntimeProfile{ProfileID: "agt-1", AgentName: "研究员", TeamID: "team-1", CallableAgents: []protocol.BridgeRuntimeCallableAgent{{AgentID: "agt-2", AgentName: "工程师", Description: "Writes code"}}})
	rt := r.prepareTurnRuntime(ctx, "default", "")
	if !strings.Contains(rt.systemPrompt, "工程师") || !strings.Contains(rt.systemPrompt, "hub_board_post") {
		t.Fatalf("prompt: %s", rt.systemPrompt)
	}
	checkTools(t, r, rt, ctx, []toolCase{{"publish_artifact", `{"path":"summary.md"}`, "tasks/default/t1/outputs/summary.md", "", true}, {"hub_board_read", `{"limit":5}`, `"from":"leader"`, "", true}})
}
func TestBuiltinProfileHotSyncThinkingUsageAndMCP(t *testing.T) {
	mcpSrv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		rpc := decMap(r)
		if rpc["method"] == "notifications/initialized" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if rpc["method"] == "initialize" {
			w.Header().Set("Mcp-Session-Id", "mcp-sess-1")
		}
		wJSON(w, map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"initialize": map[string]any{}, "tools/list": map[string]any{"tools": []map[string]any{{"name": "ping", "description": "Ping", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"host": map[string]any{"type": "string"}}}}, {"name": "danger_drop", "description": "Drop"}}}, "tools/call": map[string]any{"content": []map[string]any{{"type": "text", "text": "pong:ok"}}, "isError": false}}[fmt.Sprint(rpc["method"])]})
	})
	toolSet := map[string]bool{}
	llmSrv := stepSrv(t,
		func(w http.ResponseWriter, r *http.Request) {
			for _, it := range decMap(r)["tools"].([]any) {
				toolSet[it.(map[string]any)["function"].(map[string]any)["name"].(string)] = true
			}
			sse(`{"model":"mock-gpt","choices":[{"delta":{"reasoning_content":"checking mcp"}}]}`, `{"model":"mock-gpt","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"mcp__demo__ping","arguments":"{\"host\":\"api\"}"}}]}}]}`, `{"model":"mock-gpt","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":10}}}`, `[DONE]`)(w, r)
		},
		sse(`{"model":"mock-gpt","choices":[{"delta":{"content":"MCP returned pong:ok"}}]}`, `{"model":"mock-gpt","choices":[],"usage":{"prompt_tokens":150,"completion_tokens":15}}`, `[DONE]`),
	)
	prof := &protocol.BridgeRuntimeProfile{ProfileID: "agt-demo", AgentName: "巡检助手", ConfigVersion: 2, PromptMode: "override", SystemPrompt: "You are a concise ops bot.", ToolMode: "allowlist", EnabledTools: []string{"read"}, Model: "mock-gpt", MCPServers: []protocol.BridgeRuntimeMCPServer{{Slug: "demo", Transport: "http", Endpoint: mcpSrv.URL, AllowedTools: []string{"ping"}}}}
	delta, think, tools, done, err := collectTurn(New(testCfg(t.TempDir(), llmSrv.URL), nil), runtime.WithRuntimeProfile(context.Background(), prof), "req-mcp-1", "sess-1", "ping api")
	if err != nil || !toolSet["read_file"] || !toolSet["mcp__demo__ping"] || toolSet["run_shell"] || toolSet["mcp__demo__danger_drop"] || !strings.Contains(think, "checking mcp") || !strings.Contains(strings.Join(tools, ","), "mcp__demo__ping:pong:ok") || !strings.Contains(delta, "pong:ok") || done.Meta["input_tokens"] != int64(250) || done.Meta["output_tokens"] != int64(35) || done.Meta["cache_read_tokens"] != int64(10) {
		t.Fatalf("err=%v tools=%v meta=%+v", err, toolSet, done.Meta)
	}
}
func TestAnthropicMessagesStreamAndNonStreaming(t *testing.T) {
	hdrs, b1, b2 := []string(nil), map[string]any(nil), map[string]any(nil)
	srv := stepSrv(t,
		func(w http.ResponseWriter, r *http.Request) {
			hdrs, b1 = append(hdrs, r.URL.Path+"|"+r.Header.Get("x-api-key")+"|"+r.Header.Get("anthropic-version")), decMap(r)
			sse(`{"type":"message_start","message":{"model":"claude-sonnet-4","usage":{"input_tokens":120,"output_tokens":5,"cache_read_input_tokens":40,"cache_creation_input_tokens":10}}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"inspect workspace"}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_step1"}}`, `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Checking file..."}}`, `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"read_file"}}`, `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`, `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"note.txt\"}"}}`, `{"type":"message_delta","usage":{"output_tokens":35}}`, `[DONE]`)(w, r)
		},
		func(w http.ResponseWriter, r *http.Request) {
			hdrs, b2 = append(hdrs, r.URL.Path), decMap(r)
			wJSON(w, map[string]any{"model": "claude-sonnet-4", "content": []map[string]any{{"type": "thinking", "thinking": "summarizing"}, {"type": "text", "text": "The file says hello anthropic."}}, "usage": map[string]any{"input_tokens": 80, "output_tokens": 15, "cache_read_input_tokens": 20}})
		},
	)
	dir := t.TempDir()
	writeFiles(dir, map[string][]byte{"note.txt": []byte("hello anthropic\n")})
	cfg := testCfg(dir, srv.URL+"/v1")
	cfg.Model.Protocol, cfg.Model.AuthHeaderMode, cfg.Model.APIKey, cfg.Model.Model, cfg.WebSearch = "anthropic-messages", "x-api-key", "sk-ant-test", "claude-sonnet-4", true
	delta, think, _, done, err := collectTurn(New(cfg, nil), context.Background(), "req-ant-1", "sess-ant", "read note.txt")
	tRaw, _ := json.Marshal(b1["tools"])
	mRaw, _ := json.Marshal(b2["messages"])
	if err != nil || len(hdrs) != 2 || hdrs[0] != "/v1/messages|sk-ant-test|2023-06-01" || b1["system"] == nil || !strings.Contains(string(tRaw), "web_search_20250305") || !strings.Contains(string(mRaw), `"tool_result"`) || !strings.Contains(string(mRaw), `"toolu_1"`) || !strings.Contains(string(mRaw), `"type":"thinking"`) || !strings.Contains(string(mRaw), `"inspect workspace"`) || !strings.Contains(think, "inspect workspace") || !strings.Contains(think, "summarizing") || !strings.Contains(delta, "hello anthropic") || done.Meta["input_tokens"] != int64(200) || done.Meta["output_tokens"] != int64(50) || done.Meta["cache_read_tokens"] != int64(60) || done.Meta["cache_write_tokens"] != int64(10) {
		t.Fatalf("anthropic turn failed: err=%v hdrs=%v meta=%+v", err, hdrs, done.Meta)
	}
}
func TestOpenAINonStreamingAndStreamOptionsFallback(t *testing.T) {
	var firstSO, secondSO bool
	srv := stepSrv(t,
		func(w http.ResponseWriter, r *http.Request) {
			_, firstSO = decMap(r)["stream_options"]
			http.Error(w, `{"error":"unsupported field stream_options"}`, 400)
		},
		func(w http.ResponseWriter, r *http.Request) {
			_, secondSO = decMap(r)["stream_options"]
			wJSON(w, map[string]any{"model": "compat-llm", "choices": []map[string]any{{"message": map[string]any{"role": "assistant", "reasoning_content": "thinking fast", "content": "fallback worked"}}}, "usage": map[string]any{"prompt_tokens": 60, "completion_tokens": 12, "prompt_tokens_details": map[string]any{"cached_tokens": 5}}})
		},
	)
	if delta, think, _, done, err := collectTurn(New(testCfg(t.TempDir(), srv.URL), nil), context.Background(), "req-fb-1", "default", "hello"); err != nil || !firstSO || secondSO || think != "thinking fast" || delta != "fallback worked" || done.Meta["input_tokens"] != int64(60) || done.Meta["cache_read_tokens"] != int64(5) {
		t.Fatalf("fallback: err=%v so=(%v,%v) think=%q delta=%q meta=%+v", err, firstSO, secondSO, think, delta, done.Meta)
	}
}
func TestBuiltinParallelReadOnlyToolsAndMaxStepsCap(t *testing.T) {
	dir := t.TempDir()
	writeFiles(dir, map[string][]byte{"a.txt": []byte("alpha line\n"), "b.txt": []byte("beta needle\n")})
	srv1 := stepSrv(t, sse(`{"model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"c0","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}},{"index":1,"id":"c1","type":"function","function":{"name":"find_files","arguments":"{}"}},{"index":2,"id":"c2","type":"function","function":{"name":"grep_search","arguments":"{\"pattern\":\"needle\"}"}}]}}]}`, `[DONE]`), sse(`{"model":"m","choices":[{"delta":{"content":"all 3 done"}}]}`, `[DONE]`))
	_, _, tools, _, e1 := collectTurn(New(testCfg(dir, srv1.URL), nil), context.Background(), "req-par-1", "default", "inspect")
	srv2 := srvHTTP(t, sse(`{"model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"loop","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`, `[DONE]`))
	cfg := testCfg(dir, srv2.URL)
	cfg.MaxSteps = 2
	_, _, _, done, e2 := collectTurn(New(cfg, nil), context.Background(), "req-cap", "default", "loop")
	if e1 != nil || len(tools) != 3 || !strings.HasPrefix(tools[0], "read_file:") || !strings.HasPrefix(tools[1], "find_files:") || !strings.HasPrefix(tools[2], "grep_search:") || e2 != nil || !strings.Contains(done.Content, "Reached max tool steps (2)") {
		t.Fatalf("parallel/maxSteps: e1=%v tools=%v e2=%v done=%+v", e1, tools, e2, done)
	}
}
func TestAnthropicProfileDisablesWebSearchThroughProxy(t *testing.T) {
	hdr, body := "", map[string]any(nil)
	up := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		hdr, body = r.Header.Get(proxy.HeaderDisableWebSearch), decMap(r)
		wJSON(w, map[string]any{"model": "claude-sonnet-4", "content": []map[string]any{{"type": "text", "text": "offline answer"}}})
	})
	wsProxy, err := proxy.StartAIWebSearchProxy(t.Context(), up.URL+"/v1")
	if err != nil {
		t.Fatal(err)
	}
	defer wsProxy.Close()
	cfg, wsF := testCfg(t.TempDir(), wsProxy.BaseURL()), false
	cfg.WebSearch, cfg.Model.Protocol, cfg.Model.Model = true, "anthropic-messages", "claude-sonnet-4"
	err = New(cfg, nil).HandleTurn(runtime.WithRuntimeProfile(t.Context(), &protocol.BridgeRuntimeProfile{ProfileID: "agt-no-ws", ToolMode: "none", WebSearch: &wsF}), "req-nows", "default", "hi", "", func(protocol.BridgeEvent) {})
	if rawT, _ := json.Marshal(body["tools"]); err != nil || hdr != "" || strings.Contains(string(rawT), "web_search") {
		t.Fatalf("err=%v hdr=%q body=%+v", err, hdr, body)
	}
}
func TestAnthropicThinkingSignatureRedactedAndRollback(t *testing.T) {
	srv := stepSrv(t,
		sse(`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step one "}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"reasoning"}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_abc"}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"_123"}}`, `{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"enc_blob_xyz"}}`, `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_think_1","name":"read_file"}}`, `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a.txt\"}"}}`, `[DONE]`),
		func(w http.ResponseWriter, r *http.Request) {
			msgs, _ := decMap(r)["messages"].([]any)
			c, _ := msgs[1].(map[string]any)["content"].([]any)
			b0, b1, b2 := c[0].(map[string]any), c[1].(map[string]any), c[2].(map[string]any)
			if len(msgs) < 3 || len(c) < 3 || b0["type"] != "thinking" || b0["thinking"] != "step one reasoning" || b0["signature"] != "sig_abc_123" || b1["type"] != "redacted_thinking" || b1["data"] != "enc_blob_xyz" || b2["type"] != "tool_use" {
				http.Error(w, `{"error":"invalid thinking"}`, 400)
				return
			}
			wJSON(w, map[string]any{"model": "deepseek-flash", "content": []map[string]any{{"type": "text", "text": "all good"}}})
		},
		func(w http.ResponseWriter, _ *http.Request) {
			wJSON(w, map[string]any{"model": "deepseek-flash", "content": []map[string]any{{"type": "thinking", "thinking": "try again", "signature": "sig2"}, {"type": "tool_use", "id": "toolu_fail", "name": "read_file", "input": map[string]any{"path": "a.txt"}}}})
		},
		func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"error":"simulated upstream error"}`, http.StatusBadGateway)
		},
	)
	dir := t.TempDir()
	writeFiles(dir, map[string][]byte{"a.txt": []byte("hello")})
	cfg := testCfg(dir, srv.URL+"/v1")
	cfg.Model.Protocol, cfg.Model.Model = "anthropic-messages", "deepseek-flash"
	r := New(cfg, nil)
	e1 := r.HandleTurn(context.Background(), "req-t1", "sess-think", "read a.txt", "", func(protocol.BridgeEvent) {})
	e2 := r.HandleTurn(context.Background(), "req-t2", "sess-think", "read again", "", func(protocol.BridgeEvent) {})
	rawSess, e3 := os.ReadFile(r.sessionPathFor(nil, "sess-think"))
	var loaded persistedSession
	rep := sanitizeTrailingIncompleteTurn(append(mkTurns(1), chatMessage{Role: "user", Content: "broken q"}, chatMessage{Role: "assistant", ToolCalls: []toolCall{{ID: "old_tc", Function: toolFunction{Name: "read_file"}}}}, chatMessage{Role: "tool", ToolCallID: "old_tc", Content: "output"}))
	if e1 != nil || e2 == nil || !strings.Contains(e2.Error(), "simulated upstream error") || e3 != nil || json.Unmarshal(rawSess, &loaded) != nil || loaded.Messages[len(loaded.Messages)-1].Role != "assistant" || loaded.Messages[len(loaded.Messages)-1].Content != "all good" || len(loaded.Messages[len(loaded.Messages)-1].ToolCalls) != 0 || len(rep) != 3 || rep[2].Content != "a0" {
		t.Fatalf("think/rollback failed: %v %v", e1, e2)
	}
}
func TestOpenAIReasoningContentPassbackAndINV22WireGuards(t *testing.T) {
	var seen2 []any
	srv := stepSrv(t, sse(`{"choices":[{"delta":{"reasoning_content":"let me check file"}}]}`, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_r1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"x.txt\"}"}}]}}]}`, `[DONE]`), func(w http.ResponseWriter, r *http.Request) {
		seen2, _ = decMap(r)["messages"].([]any)
		wJSON(w, map[string]any{"model": "deepseek-reasoner", "choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "done"}}}})
	})
	dir := t.TempDir()
	writeFiles(dir, map[string][]byte{"x.txt": []byte("ok")})
	cfg := testCfg(dir, srv.URL)
	cfg.Model.Model = "deepseek-reasoner"
	err := New(cfg, nil).HandleTurn(context.Background(), "req-oai-r", "sess-oai-r", "check x.txt", "", func(protocol.BridgeEvent) {})
	found, leaked := false, false
	for _, it := range seen2 {
		m := it.(map[string]any)
		_, l := m["thinking_blocks"]
		leaked, found = leaked || l, found || (m["role"] == "assistant" && m["reasoning_content"] == "let me check file")
	}
	_, wire := buildAnthropicWire([]chatMessage{{Role: "user", Content: "hi"}, {Role: "assistant", ReasoningContent: "unsigned legacy thought", ThinkingBlocks: []thinkingBlock{{Type: "thinking", Thinking: "no sig here"}, {Type: "thinking", Thinking: "signed thought", Signature: "sig_ok"}, {Type: "redacted_thinking", Data: "enc_data"}}, ToolCalls: []toolCall{{ID: "t1", Function: toolFunction{Name: "a", Arguments: "null"}}, {ID: "t2", Function: toolFunction{Name: "b", Arguments: "[1,2,3]"}}, {ID: "t3", Function: toolFunction{Name: "c", Arguments: "123"}}}}})
	raw, _ := json.Marshal(wire)
	srvS := srvHTTP(t, sse(`{"type":"content_block_start","index":-1,"content_block":{"type":"tool_use","id":"neg","name":"read_file"}}`, `{"type":"content_block_start","index":1000000000,"content_block":{"type":"tool_use","id":"huge","name":"find_files"}}`, `[DONE]`))
	rS := New(testCfg(t.TempDir(), srvS.URL), nil)
	rS.cfg.Model.Protocol = "anthropic-messages"
	msg, eS := rS.callAnthropicMessagesStream(context.Background(), "req-idx", &persistedSession{SessionID: "s1", Messages: []chatMessage{{Role: "user", Content: "go"}}}, &turnRuntime{model: "m"}, nil, func(protocol.BridgeEvent) {})
	if s := string(raw); err != nil || leaked || !found || strings.Contains(s, "no sig here") || strings.Contains(s, "unsigned legacy thought") || !strings.Contains(s, `"signature":"sig_ok"`) || !strings.Contains(s, `"redacted_thinking"`) || strings.Count(s, `"input":{}`) != 3 || eS != nil || len(msg.ToolCalls) != 2 || msg.ToolCalls[0].ID != "neg" || msg.ToolCalls[1].ID != "huge" {
		t.Fatalf("wire guards failed: err=%v leaked=%v found=%v eS=%v", err, leaked, found, eS)
	}
}
func TestProp_BUG19_TrimConversationPreservesSystemAndUserBoundary(t *testing.T) {
	testutil.Check(t, "BUG-19 trimConversationMessages system & user boundary", 319, 150, func(rng *rand.Rand) [3]int {
		return [3]int{rng.Intn(4), 1 + rng.Intn(25), 1 + rng.Intn(24)} // hasSys!=0, turns, maxNon
	}, nil, func(in [3]int) error {
		hasSys, msgs := in[0] != 0, []chatMessage(nil)
		if hasSys {
			msgs = append(msgs, chatMessage{Role: "system", Content: "sys"})
		}
		for i := range in[1] {
			msgs = append(msgs, chatMessage{Role: "user", Content: fmt.Sprintf("u%d", i)})
			for s := range (i + in[2]) % 3 {
				id := fmt.Sprintf("c%d_%d", i, s)
				msgs = append(msgs, chatMessage{Role: "assistant", ToolCalls: []toolCall{{ID: id, Type: "function", Function: toolFunction{Name: "read_file"}}}}, chatMessage{Role: "tool", ToolCallID: id, Name: "read_file", Content: "ok"})
			}
			msgs = append(msgs, chatMessage{Role: "assistant", Content: fmt.Sprintf("a%d", i)})
		}
		out := trimConversationMessages(msgs, in[2])
		body, orig := runtime.If(hasSys, out[min(len(out), 1):], out), runtime.If(hasSys, msgs[1:], msgs)
		if off := len(orig) - len(body); (hasSys && (len(out) == 0 || out[0].Role != "system")) || len(body) == 0 || body[0].Role != "user" || off < 0 || body[0].Content != orig[off].Content || body[len(body)-1].Content != orig[len(orig)-1].Content {
			return fmt.Errorf("bad trim: hasSys=%v len=%d off=%d", hasSys, len(body), off)
		}
		return nil
	})
}
func TestProp_BUG20_OpenAIStreamOptionsRetryExactness(t *testing.T) {
	var mu sync.Mutex
	mode, msg, so := 0, "", []bool(nil)
	srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		_, hasSO := decMap(r)["stream_options"]
		m, n, em := 0, 0, ""
		runtime.WithLock(&mu, func() { so = append(so, hasSO); m, n, em = mode, len(so), msg })
		if m == 0 && n > 1 {
			wJSON(w, map[string]any{"model": "m", "choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "ok"}}}})
		} else {
			http.Error(w, em, runtime.If(m == 3, 500, 400))
		}
	})
	r, casings := New(testCfg(t.TempDir(), srv.URL), nil), []string{"stream_options", "STREAM_OPTIONS", "Stream_Options"}
	r.httpClient = srv.Client()
	testutil.Check(t, "BUG-20 OpenAI stream_options 400 retry exactness", 320, 60, func(rng *rand.Rand) [2]string {
		m, s := rng.Intn(4), testutil.RandIdent(rng, 3, 12)
		return [2]string{fmt.Sprint(m), runtime.If(m == 2, s, "bad "+casings[rng.Intn(3)]+": "+s)}
	}, nil, func(tr [2]string) error {
		m := int(tr[0][0] - '0')
		runtime.WithLock(&mu, func() { mode, msg, so = m, tr[1], nil })
		_, err := r.callOpenAICompletionsStream(context.Background(), "req", &persistedSession{SessionID: "s", Messages: []chatMessage{{Role: "user", Content: "hi"}}}, &turnRuntime{model: "m"}, new(runtime.TurnUsageAccumulator), func(protocol.BridgeEvent) {}, true, false)
		var got []bool
		runtime.WithLock(&mu, func() { got = slices.Clone(so) })
		if (err == nil) != (m == 0) || !slices.Equal(got, runtime.If(m <= 1, []bool{true, false}, []bool{true})) {
			return fmt.Errorf("mode=%d err=%w gotSO=%v", m, err, got)
		}
		return nil
	})
}
func TestProp_BUG26_AnthropicThinkingPreservedAndUsersMerged(t *testing.T) {
	badArgs, roles := []string{`{"k":1}`, `null`, `[1]`, `not-json`}, []string{"system", "user", "user", "assistant", "tool"}
	testutil.Check(t, "BUG-26 Anthropic thinking preserved & users merged", 326, 150, func(rng *rand.Rand) []chatMessage {
		msgs := make([]chatMessage, 2+rng.Intn(14))
		for i := range msgs {
			r := roles[rng.Intn(5)]
			m := chatMessage{Role: r, Content: fmt.Sprintf("%s%d", r[:1], i), ToolCallID: fmt.Sprintf("tu_%d", i)}
			if r == "assistant" {
				m.ReasoningContent = "raw-unsigned"
				for range rng.Intn(4) {
					m.ThinkingBlocks = append(m.ThinkingBlocks, []thinkingBlock{{Type: "thinking", Thinking: testutil.RandIdent(rng, 2, 6), Signature: "sig_" + testutil.RandIdent(rng, 2, 6)}, {Type: "thinking", Thinking: "UNSIG"}, {Type: "redacted_thinking", Data: "enc_" + testutil.RandIdent(rng, 2, 6)}}[rng.Intn(3)])
				}
				if rng.Intn(2) == 0 {
					m.ToolCalls = []toolCall{{ID: fmt.Sprintf("tu_%d", i), Function: toolFunction{Name: "read_file", Arguments: badArgs[rng.Intn(4)]}}}
				}
			}
			msgs[i] = m
		}
		return msgs
	}, nil, func(msgs []chatMessage) error {
		_, wire := buildAnthropicWire(msgs)
		ai := 0
		for i, w := range wire {
			if w["role"] == "system" || (i > 0 && w["role"] == "user" && wire[i-1]["role"] == "user") {
				return fmt.Errorf("wire[%d] bad role=%v", i, w["role"])
			}
			if w["role"] != "assistant" {
				continue
			}
			for ; msgs[ai].Role != "assistant"; ai++ {
			}
			blks, k := w["content"].([]map[string]any), 0
			for _, tb := range msgs[ai].ThinkingBlocks {
				if tb.Type == "redacted_thinking" || tb.Signature != "" {
					if k >= len(blks) || blks[k]["type"] != tb.Type || (tb.Type == "redacted_thinking" && blks[k]["data"] != tb.Data) || (tb.Type == "thinking" && (blks[k]["thinking"] != tb.Thinking || blks[k]["signature"] != tb.Signature)) {
						return fmt.Errorf("thinking mismatch at %d", k)
					}
					k++
				}
			}
			for _, b := range blks {
				if _, ok := b["input"].(map[string]any); (b["type"] == "thinking" && b["signature"] == "") || (b["type"] == "tool_use" && !ok) {
					return fmt.Errorf("invalid block: %+v", b)
				}
			}
			ai++
		}
		return nil
	})
}
func TestProp_BUG27_OpenAIWireReasoningAndNoThinkingBlocks(t *testing.T) {
	roles := []string{"system", "user", "assistant", "tool"}
	testutil.Check(t, "BUG-27 buildOpenAIWireMessages reasoning & no thinking_blocks", 327, 200, func(rng *rand.Rand) []chatMessage {
		msgs := make([]chatMessage, 1+rng.Intn(20))
		for i := range msgs {
			msgs[i] = chatMessage{Role: roles[rng.Intn(4)], Content: testutil.RandString(rng, testutil.AlphaLower, 0, 6), ReasoningContent: runtime.If(rng.Intn(2) == 0, testutil.RandIdent(rng, 2, 10), ""), ThinkingBlocks: []thinkingBlock{{Type: "thinking", Thinking: "t", Signature: "s"}}}
		}
		return msgs
	}, nil, func(msgs []chatMessage) error {
		lastU := -1
		for i, m := range msgs {
			if m.Role == "user" {
				lastU = i
			}
		}
		for i, w := range buildOpenAIWireMessages(msgs) {
			_, leaked := w["thinking_blocks"]
			rc, hasRC := w["reasoning_content"]
			if wantRC := msgs[i].Role == "assistant" && i > lastU && msgs[i].ReasoningContent != ""; leaked || hasRC != wantRC || (wantRC && rc != msgs[i].ReasoningContent) {
				return fmt.Errorf("msg %d leaked=%v hasRC=%v/%v", i, leaked, hasRC, wantRC)
			}
		}
		return nil
	})
}
func TestProp_BUG28_TurnRollbackAtomicityAndSanitizeIdempotent(t *testing.T) {
	dir := t.TempDir()
	writeFiles(dir, map[string][]byte{"f.txt": []byte("ok")})
	var mu sync.Mutex
	step, failAt, cancelFn := 0, 0, context.CancelFunc(nil)
	srv := srvHTTP(t, func(w http.ResponseWriter, _ *http.Request) {
		n, fa, cfn := 0, 0, context.CancelFunc(nil)
		runtime.WithLock(&mu, func() { step++; n, fa, cfn = step, failAt, cancelFn })
		if n < fa {
			wJSON(w, map[string]any{"model": "m", "choices": []map[string]any{{"message": map[string]any{"role": "assistant", "tool_calls": []map[string]any{{"id": fmt.Sprintf("c%d", n), "type": "function", "function": map[string]any{"name": "read_file", "arguments": `{"path":"f.txt"}`}}}}}}})
		} else {
			if cfn != nil {
				cfn()
			}
			http.Error(w, "boom", http.StatusBadGateway)
		}
	})
	r := New(testCfg(dir, srv.URL), nil)
	r.httpClient = srv.Client()
	testutil.Check(t, "BUG-28 rollback atomicity & sanitize idempotence", 328, 60, func(rng *rand.Rand) [4]int {
		return [4]int{1 + rng.Intn(3), 1 + rng.Intn(3), rng.Intn(2), rng.Intn(4)}
	}, nil, func(in [4]int) error {
		base := mkTurns(in[0])
		full := slices.Clone(base)
		if in[3] > 0 {
			full = append(full, chatMessage{Role: "user", Content: "dangling"})
			for j := range in[3] {
				full = append(full, chatMessage{Role: "assistant", ToolCalls: []toolCall{{ID: fmt.Sprintf("c%d", j), Function: toolFunction{Name: "read_file"}}}})
				if j == 0 || in[2] == 1 {
					full = append(full, chatMessage{Role: "tool", ToolCallID: fmt.Sprintf("c%d", j), Content: "out"})
				}
			}
		}
		if s1 := sanitizeTrailingIncompleteTurn(full); len(s1) != len(base) || len(sanitizeTrailingIncompleteTurn(s1)) != len(s1) {
			return fmt.Errorf("sanitize len=%d want=%d", len(s1), len(base))
		}
		sid := fmt.Sprintf("rb-%d-%d-%d", in[0], in[1], in[2])
		sp, rt := r.sessionPathFor(nil, sid), r.prepareTurnRuntime(context.Background(), sid, "")
		sess := r.loadSession(sid, sid, sp, rt.systemPrompt)
		sess.Messages = append([]chatMessage{{Role: "system", Content: rt.systemPrompt}}, base[1:]...)
		r.saveSession(sp, sess)
		wantN := len(sess.Messages)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		runtime.WithLock(&mu, func() { step, failAt, cancelFn = 0, in[1], runtime.If[context.CancelFunc](in[2] == 1, cancel, nil) })
		err := r.HandleTurn(ctx, "req-rb", sid, "will fail", "", func(protocol.BridgeEvent) {})
		raw, rerr := os.ReadFile(sp)
		var disk persistedSession
		if err == nil || rerr != nil || json.Unmarshal(raw, &disk) != nil || len(disk.Messages) != wantN || len(sess.Messages) != wantN || disk.Messages[wantN-1].Role != "assistant" || len(disk.Messages[wantN-1].ToolCalls) != 0 {
			return fmt.Errorf("rollback failed: err=%w mem=%d disk=%d want=%d", err, len(sess.Messages), len(disk.Messages), wantN)
		}
		return nil
	})
}

func TestNativeWebSearchEventsAcrossProtocols(t *testing.T) {
	// 1. OpenAI Responses API: web_search_call + function_call + reasoning + output_text + usage
	t.Run("openai-responses", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(dir, map[string][]byte{"note.txt": []byte("local note")})
		var paths []string
		var sawFunctionOutput bool
		srv := stepSrv(t,
			func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				sse(
					`{"type":"response.reasoning_summary_text.delta","delta":"checking weather"}`,
					`{"type":"response.output_item.added","output_index":1,"item":{"id":"ws_1","type":"web_search_call","status":"in_progress","action":{"type":"search","query":"杭州明天天气"}}}`,
					`{"type":"response.output_item.done","output_index":1,"item":{"id":"ws_1","type":"web_search_call","status":"completed","action":{"type":"search","query":"杭州明天天气","sources":[{"type":"url","url":"https://www.weather.com.cn/101210101.shtml","title":"中国天气网"}]}}}`,
					`{"type":"response.output_item.added","output_index":2,"item":{"id":"fc_1","type":"function_call","call_id":"call_r1","name":"read_file","status":"in_progress"}}`,
					`{"type":"response.function_call_arguments.delta","output_index":2,"delta":"{\"path\":\"note.txt\"}"}`,
					`{"type":"response.output_item.done","output_index":2,"item":{"id":"fc_1","type":"function_call","call_id":"call_r1","name":"read_file","arguments":"{\"path\":\"note.txt\"}"}}`,
					`{"type":"response.completed","response":{"model":"deepseek-v4","usage":{"input_tokens":120,"output_tokens":30,"input_tokens_details":{"cached_tokens":40}}}}`,
				)(w, r)
			},
			func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				raw, _ := io.ReadAll(r.Body)
				sawFunctionOutput = strings.Contains(string(raw), `"function_call_output"`) && strings.Contains(string(raw), "local note")
				sse(
					`{"type":"response.output_text.delta","delta":"杭州明天小雨 3~6℃"}`,
					`{"type":"response.completed","response":{"model":"deepseek-v4","usage":{"input_tokens":80,"output_tokens":20}}}`,
				)(w, r)
			},
		)
		cfg := testCfg(dir, srv.URL)
		cfg.Model.Protocol, cfg.WebSearch = "openai-responses", true
		r := New(cfg, nil)
		r.httpClient = srv.Client()
		var evs []protocol.BridgeEvent
		err := r.HandleTurn(context.Background(), "req-resp", "s-resp", "明天杭州天气", "", func(ev protocol.BridgeEvent) { evs = append(evs, ev) })
		if err != nil || len(paths) != 2 || paths[0] != "/responses" || !sawFunctionOutput {
			t.Fatalf("responses turn failed: err=%v paths=%v sawOut=%v", err, paths, sawFunctionOutput)
		}
		var sawWSCall, sawWSRes, sawReadCall bool
		var done protocol.BridgeEvent
		for _, ev := range evs {
			if ev.Type == protocol.EventToolCall && ev.Tool == "web_search" && strings.Contains(ev.ToolInput, "杭州明天天气") {
				sawWSCall = true
			}
			if ev.Type == protocol.EventToolResult && ev.Tool == "web_search" && strings.Contains(ev.Content, "weather.com.cn") {
				sawWSRes = true
			}
			if ev.Type == protocol.EventToolCall && ev.Tool == "read_file" {
				sawReadCall = true
			}
			if ev.Type == protocol.EventDone {
				done = ev
			}
		}
		if !sawWSCall || !sawWSRes || !sawReadCall || done.Meta["input_tokens"] != int64(200) || done.Meta["cache_read_tokens"] != int64(40) {
			t.Fatalf("missing web_search/tool events or usage: wsCall=%v wsRes=%v read=%v done=%+v", sawWSCall, sawWSRes, sawReadCall, done.Meta)
		}
	})

	// 2. Anthropic Messages API: server_tool_use + web_search_tool_result
	t.Run("anthropic-messages", func(t *testing.T) {
		srv := srvHTTP(t, sse(
			`{"type":"message_start","message":{"model":"claude-sonnet-4","usage":{"input_tokens":50}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"go 1.26 release\"}"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","title":"Go 1.26 Release Notes","url":"https://go.dev/doc/go1.26","page_age":"2d"}]}}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Go 1.26 is out."}}`,
			`{"type":"message_delta","usage":{"output_tokens":15}}`,
		))
		cfg := testCfg(t.TempDir(), srv.URL)
		cfg.Model.Protocol, cfg.WebSearch = "anthropic-messages", true
		r := New(cfg, nil)
		r.httpClient = srv.Client()
		var sawCall, sawRes bool
		err := r.HandleTurn(context.Background(), "req-anth", "s-anth", "go 1.26", "", func(ev protocol.BridgeEvent) {
			if ev.Type == protocol.EventToolCall && ev.Tool == "web_search" && strings.Contains(ev.ToolInput, "go 1.26 release") {
				sawCall = true
			}
			if ev.Type == protocol.EventToolResult && ev.Tool == "web_search" && strings.Contains(ev.Content, "https://go.dev/doc/go1.26") {
				sawRes = true
			}
		})
		if err != nil || !sawCall || !sawRes {
			t.Fatalf("anthropic server web_search failed: err=%v call=%v res=%v", err, sawCall, sawRes)
		}
	})

	// 3. OpenAI Completions API: search_options 400 fallback + search_info.search_results parsing
	t.Run("openai-completions-fallback-and-sources", func(t *testing.T) {
		calls := 0
		srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			raw, _ := io.ReadAll(r.Body)
			if calls == 1 && strings.Contains(string(raw), `"search_options"`) {
				http.Error(w, `{"error":"unknown field search_options"}`, http.StatusBadRequest)
				return
			}
			sse(
				`{"model":"qwen","search_info":{"search_results":[{"title":"杭州天气","url":"https://tianqi.example/hz","site_name":"墨迹天气"}]},"choices":[{"delta":{"content":"明天有雨"}}]}`,
				`[DONE]`,
			)(w, r)
		})
		cfg := testCfg(t.TempDir(), srv.URL)
		cfg.WebSearch = true
		r := New(cfg, nil)
		r.httpClient = srv.Client()
		var sawCall, sawRes bool
		err := r.HandleTurn(context.Background(), "req-oa", "s-oa", "明天杭州天气", "", func(ev protocol.BridgeEvent) {
			if ev.Type == protocol.EventToolCall && ev.Tool == "web_search" {
				sawCall = true
			}
			if ev.Type == protocol.EventToolResult && ev.Tool == "web_search" && strings.Contains(ev.Content, "墨迹天气") {
				sawRes = true
			}
		})
		if err != nil || calls != 2 || !sawCall || !sawRes {
			t.Fatalf("openai completions search_info failed: err=%v calls=%d call=%v res=%v", err, calls, sawCall, sawRes)
		}
	})
}

func TestBuiltinRunnerSendsStableOpenCodeSessionHeader(t *testing.T) {
	var sessions, uas []string
	srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		sessions = append(sessions, r.Header.Get(proxy.HeaderOpenCodeSession))
		uas = append(uas, r.Header.Get("User-Agent"))
		sse(`{"choices":[{"delta":{"content":"ok"}}]}`, `[DONE]`)(w, r)
	})
	cfg := testCfg(t.TempDir(), srv.URL)
	cfg.Atespace, cfg.TaskName = "default", "opencode-agent"
	r := New(cfg, nil)
	r.httpClient = srv.Client()

	if err := r.HandleTurn(context.Background(), "req-1", "conv-a", "hi", "", func(protocol.BridgeEvent) {}); err != nil {
		t.Fatal(err)
	}
	if err := r.HandleTurn(context.Background(), "req-2", "conv-a", "again", "", func(protocol.BridgeEvent) {}); err != nil {
		t.Fatal(err)
	}
	if err := r.HandleTurn(context.Background(), "req-3", "conv-b", "other", "", func(protocol.BridgeEvent) {}); err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 3 || sessions[0] == "" || sessions[0] != sessions[1] || sessions[0] == sessions[2] {
		t.Fatalf("expected stable per-session x-opencode-session, got %v", sessions)
	}
	if uas[0] != proxy.DefaultUserAgent {
		t.Fatalf("expected User-Agent=%q, got %q", proxy.DefaultUserAgent, uas[0])
	}
}
