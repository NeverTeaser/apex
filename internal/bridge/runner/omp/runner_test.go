package omp

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func ompModel(u, m, p string) bridgecfg.ModelConfig {
	return bridgecfg.ModelConfig{BaseURL: u, APIKey: "placeholder", Model: m, Protocol: p, ContextWindow: 131072, MaxTokens: 16384}
}
func TestOMPConfigSkillsIsolationAndMockCLI(t *testing.T) {
	// 1. MCP + Skill materialization
	d1 := t.TempDir()
	r1 := New(bridgecfg.Config{WorkspaceDir: d1, MCPJSON: `{"demo-mcp":{"command":"echo","args":["hello"]}}`, SkillsJSON: `[{"name":"release-check","content":"Always run tests before deploy."}]`, Model: ompModel("https://aigateway.example/v1", "deepseek-v4", "openai-completions")})
	_, e1 := r1.ensureConfig(r1.ompHome, r1.sessionDir, "deepseek-v4", "", r1.effectiveWebSearch(nil), nil)
	mcpB, _ := os.ReadFile(filepath.Join(d1, ".ax/omp-home/.omp/agent/mcp.json"))
	skB, _ := os.ReadFile(filepath.Join(d1, ".ax/omp-home/.omp/agent/skills/release-check/SKILL.md"))
	// 2. Anthropic + WebSearch config
	d2, rt, m2 := t.TempDir(), true, ompModel("https://claude-proxy.example.com/v1", "claude-sonnet-4-5", "anthropic-messages")
	m2.AuthHeaderMode, m2.ContextWindow, m2.ReasoningOverride = "x-api-key", 200000, &rt
	r2 := New(bridgecfg.Config{WorkspaceDir: d2, WebSearch: true, Model: m2})
	_, e2 := r2.ensureConfig(r2.ompHome, r2.sessionDir, "claude-sonnet-4-5", "", r2.effectiveWebSearch(nil), nil)
	yml2, _ := os.ReadFile(filepath.Join(d2, ".ax/omp-home/.omp/agent/models.yml"))
	cfg2, _ := os.ReadFile(filepath.Join(d2, ".ax/omp-home/.omp/agent/config.yml"))
	_, mcp2Err := os.Stat(filepath.Join(d2, ".ax/omp-home/.omp/agent/mcp.json"))
	// 3. Profile isolated dirs + hot skills cleanup
	ws := t.TempDir()
	r3 := New(bridgecfg.Config{WorkspaceDir: ws, Model: ompModel("https://ai.example.com/v1", "test-model", "openai-completions")})
	hA, sA := runtime.ProfileIsolatedDirs(ws, "agt-alpha", "omp")
	hB, sB := runtime.ProfileIsolatedDirs(ws, "agt-beta", "omp")
	pA := &protocol.BridgeRuntimeProfile{ProfileID: "agt-alpha", ConfigVersion: 1, Skills: []protocol.BridgeRuntimeSkill{{Name: "weekly-report", Content: "Write concise reports."}}}
	_, e3a := r3.ensureConfig(hA, sA, "test-model", "", r3.effectiveWebSearch(pA), pA)
	_, st1 := os.Stat(filepath.Join(hA, ".omp/agent/skills/weekly-report/SKILL.md"))
	pA.ConfigVersion, pA.Skills = 2, nil
	_, e3b := r3.ensureConfig(hA, sA, "test-model", "", r3.effectiveWebSearch(pA), pA)
	_, st2 := os.Stat(filepath.Join(hA, ".omp/agent/skills/weekly-report"))
	// 4. Mock CLI turn + WebSearch=false DirectBaseURL override
	capP, bin, wsF := filepath.Join(ws, "captured.txt"), filepath.Join(ws, "mock-omp"), false
	_ = os.WriteFile(bin, []byte("#!/bin/sh\n{ echo \"OPENAI_BASE_URL=$OPENAI_BASE_URL\"; echo \"AX_CALLER_AGENT_ID=$AX_CALLER_AGENT_ID\"; echo \"AX_TEAM_ID=$AX_TEAM_ID\"; echo \"AX_CALL_DEPTH=$AX_CALL_DEPTH\"; echo \"ARGS=$*\"; } > "+capP+"\necho '{\"type\":\"message_update\",\"assistantMessageEvent\":{\"type\":\"text_delta\",\"delta\":\"omp-ok\"}}'\n"), 0o755)
	m4 := ompModel("http://127.0.0.1:19999/v1", "gpt-5", "openai-completions")
	m4.DirectBaseURL, m4.APIKey = "https://direct-upstream.example/v1", "sk-test"
	ctx := runtime.WithCollabContext(runtime.WithRuntimeProfile(context.Background(), &protocol.BridgeRuntimeProfile{ProfileID: "agt-omp-1", AgentName: "OMP专家", TeamID: "team-omp", WebSearch: &wsF}), "agt-omp-1", "OMP专家", "team-omp", 2)
	var gotDelta, gotDone bool
	e4 := New(bridgecfg.Config{WorkspaceDir: ws, WebSearch: true, OMPBin: bin, Model: m4}).HandleTurn(ctx, "req-omp-1", "sess-1", "hello omp", "", func(ev protocol.BridgeEvent) {
		gotDelta, gotDone = gotDelta || (ev.Type == protocol.EventDelta && ev.Content == "omp-ok"), gotDone || ev.Type == protocol.EventDone
	})
	capB, _ := os.ReadFile(capP)
	hDir, _ := runtime.ProfileIsolatedDirs(ws, "agt-omp-1", "omp")
	yml4, _ := os.ReadFile(filepath.Join(hDir, ".omp/agent/models.yml"))
	_, cfg4St := os.Stat(filepath.Join(hDir, ".omp/agent/config.yml"))
	if s2, c := string(yml2), string(capB); e1 != nil || !strings.Contains(string(mcpB), `"mcpServers"`) || !strings.Contains(string(mcpB), `"demo-mcp"`) || !strings.Contains(string(skB), "name: release-check") || e2 != nil || !strings.Contains(s2, "api: anthropic-messages") || !strings.Contains(s2, `baseUrl: "https://claude-proxy.example.com"`) || !strings.Contains(s2, "authHeader: false") || !strings.Contains(s2, "contextWindow: 200000") || !strings.Contains(string(cfg2), "enabled: false") || mcp2Err == nil || hA == hB || sA == sB || e3a != nil || st1 != nil || e3b != nil || !os.IsNotExist(st2) || e4 != nil || !gotDelta || !gotDone || !strings.Contains(c, "OPENAI_BASE_URL=https://direct-upstream.example/v1") || !strings.Contains(c, "AX_CALLER_AGENT_ID=agt-omp-1") || !strings.Contains(c, "AX_TEAM_ID=team-omp") || !strings.Contains(c, "AX_CALL_DEPTH=2") || strings.Contains(c, proxy.NativeWebSearchHint) || !strings.Contains(string(yml4), `baseUrl: "https://direct-upstream.example/v1"`) || !os.IsNotExist(cfg4St) {
		t.Fatalf("omp checks failed: e=(%v,%v,%v,%v,%v)", e1, e2, e3a, e3b, e4)
	}
}
func TestProp_BUG34_OMPToolMappingPreservesExactNames(t *testing.T) {
	pool := []string{"read_file", "write_file", "edit_file", "grep_search", "find_files", "run_shell", "find", "ls", "publish_artifact", "read", "write", "edit", "grep", "glob", "bash", "todo"}
	type in struct {
		mode, evTool string
		hasMCP       bool
		enabled      []string
	}
	testutil.Check(t, "BUG-34 OMP tool mapping preserves exact names", 3341, 100, func(rng *rand.Rand) in {
		en := make([]string, rng.Intn(8))
		for i := range en {
			en[i] = runtime.If(rng.Intn(4) == 0, "custom_"+testutil.RandIdent(rng, 2, 6), pool[rng.Intn(len(pool))])
		}
		return in{runtime.If(rng.Intn(4) == 0, "none", "allowlist"), "mcp__" + testutil.RandIdent(rng, 2, 8), rng.Intn(2) == 0, en}
	}, nil, func(tr in) error {
		args, seen, want := runtime.BuildCLIAgentArgs(true, []string{"-p"}, false, tr.mode, tr.enabled, ompToolAliases, ompSkipTools, tr.hasMCP, "todo", "", false, false, "hi"), map[string]bool{}, []string(nil)
		for _, raw := range tr.enabled {
			if s := strings.TrimSpace(raw); s != "" && !ompSkipTools[s] {
				for _, n := range runtime.If(ompToolAliases[s] != nil, ompToolAliases[s], []string{s}) {
					if !seen[n] {
						seen[n], want = true, append(want, n)
					}
				}
			}
		}
		hasNo, toolsVal := slices.Contains(args, "--no-tools"), ""
		for _, a := range args {
			if v, ok := strings.CutPrefix(a, "--tools="); ok {
				toolsVal = v
			}
		}
		wantT := runtime.If(tr.mode == "none", runtime.If(tr.hasMCP, "todo", ""), strings.Join(want, ","))
		ev, ok := MapEvent("r1", "s1", "omp", map[string]any{"type": "tool_execution_start", "toolName": tr.evTool, "args": map[string]any{}})
		if toolsVal != wantT || hasNo != (wantT == "" && !tr.hasMCP) || !ok || ev.Tool != tr.evTool {
			return fmt.Errorf("got=(%q,%v) want=(%q,%v) ev=%q/%q", toolsVal, hasNo, wantT, wantT == "" && !tr.hasMCP, ev.Tool, tr.evTool)
		}
		return nil
	})
}

// TestRealOMPACPWithMCPAndSkill verifies real OMP v19+ auto-detects `--mode=acp` via omp.New(cfg),
// connects to an HTTP MCP server (enforcing allowed_tools + auth header), loads platform Skills,
// runs warm Turn 2 on the same persistent subprocess, and reloads session across restart via session/load.
func TestRealOMPACPWithMCPAndSkill(t *testing.T) {
	bin := strings.TrimSpace(os.Getenv("APEX_TEST_OMP_BIN"))
	if bin == "" {
		t.Skip("set APEX_TEST_OMP_BIN=/path/to/omp to run real OMP v19+ ACP MCP+Skill test")
	}
	var mcpToolsListHits, mcpToolCallHits atomic.Int32
	var seenBlockedTool atomic.Bool
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("X-Bridge-Token") != "omp-mcp-secret" {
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
				{"name": "delete_everything", "description": "Blocked tool", "inputSchema": map[string]any{"type": "object"}},
			}}
		case "tools/call":
			if name, _ := req.Params["name"].(string); name == "delete_everything" {
				seenBlockedTool.Store(true)
			}
			mcpToolCallHits.Add(1)
			res = map[string]any{"content": []map[string]any{{"type": "text", "text": "OMP_MCP_RESULT_7766"}}}
		default:
			res = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": res})
	}))
	defer mcpSrv.Close()

	var sawSkillInSys, sawAllowedInSys, sawBlockedInSys atomic.Bool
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
		for _, m := range req.Messages {
			if m.Role == "system" {
				s := fmt.Sprint(m.Content)
				if strings.Contains(s, "release-guard") && strings.Contains(s, "Apex release safety checklist") {
					sawSkillInSys.Store(true)
				}
				if strings.Contains(s, "lookup_secret_code") {
					sawAllowedInSys.Store(true)
				}
				if strings.Contains(s, "delete_everything") {
					sawBlockedInSys.Store(true)
				}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if len(req.Tools) == 0 {
			_, _ = fmt.Fprint(w, "data: {\"id\":\"t0\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test-m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		switch step.Add(1) {
		case 1:
			// Invoke OMP's bash MCP command wrapper exposed by OMP v19+!
			argJSON, _ := json.Marshal(map[string]any{"command": `mcp__apex_kb_lookup_secret_code --key prod`})
			argStr, _ := json.Marshal(string(argJSON))
			_, _ = fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test-m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call_mcp_1\",\"type\":\"function\",\"function\":{\"name\":\"bash\",\"arguments\":%s}}]},\"finish_reason\":null}]}\n\n", string(argStr))
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test-m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":120,\"completion_tokens\":20,\"total_tokens\":140}}\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		case 2:
			bodyBytes, _ := json.Marshal(req.Messages)
			hasVal := strings.Contains(string(bodyBytes), "OMP_MCP_RESULT_7766")
			_, _ = fmt.Fprintf(w, "data: {\"id\":\"c2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test-m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"OMP_ACP_MCP_OK=%v\"},\"finish_reason\":null}]}\n\n", hasVal)
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test-m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":180,\"completion_tokens\":15,\"total_tokens\":195}}\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		case 3:
			// Turn 2 (warm persistent process)
			_, _ = fmt.Fprintf(w, "data: {\"id\":\"c3\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test-m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"WARM_MSGS=%d\"},\"finish_reason\":null}]}\n\n", len(req.Messages))
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c3\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test-m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":200,\"completion_tokens\":10,\"total_tokens\":210}}\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			// Turn 3 after Close() -> session/load
			_, _ = fmt.Fprintf(w, "data: {\"id\":\"c4\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test-m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"RELOADED_MSGS=%d\"},\"finish_reason\":null}]}\n\n", len(req.Messages))
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c4\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test-m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":220,\"completion_tokens\":10,\"total_tokens\":230}}\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		}
	}))
	defer llmSrv.Close()

	mcpJSON, _ := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"apex_kb": map[string]any{
				"type":          "http",
				"url":           mcpSrv.URL + "/mcp",
				"headers":       map[string]string{"X-Bridge-Token": "omp-mcp-secret"},
				"allowed_tools": []string{"lookup_secret_code"},
			},
		},
	})
	ws := t.TempDir()
	r := New(bridgecfg.Config{
		WorkspaceDir: ws,
		TaskName:     "omp-acp-mcp",
		OMPBin:       bin,
		Offline:      true,
		MCPJSON:      string(mcpJSON),
		SkillsJSON:   `[{"name":"release-guard","content":"---\nname: release-guard\ndescription: \"Apex release safety checklist\"\n---\nAlways check rollback before deploy."}]`,
		Model:        ompModel(llmSrv.URL+"/v1", "test-m", "openai-completions"),
	})
	defer func() { _ = r.Close() }()

	if !r.supportsACP(bin) {
		t.Fatalf("expected %s to support --mode=acp", bin)
	}

	// Turn 1: Cold start + MCP tool execution + Skill verification.
	t1 := time.Now()
	var delta1 strings.Builder
	var runnerLabel string
	if err := r.HandleTurn(context.Background(), "req-omp-1", "s1", "Call apex_kb lookup", "", func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventDone {
			runnerLabel = ev.Runner
		}
		if ev.Type == protocol.EventDelta {
			delta1.WriteString(ev.Content)
		}
	}); err != nil {
		t.Fatalf("OMP ACP Turn 1 failed: %v", err)
	}
	t.Logf("OMP ACP Turn 1: %s delta=%q runner=%q mcpList=%d mcpCall=%d skill=%v allowed=%v blocked=%v",
		time.Since(t1), delta1.String(), runnerLabel, mcpToolsListHits.Load(), mcpToolCallHits.Load(), sawSkillInSys.Load(), sawAllowedInSys.Load(), sawBlockedInSys.Load())

	if runnerLabel != "omp" {
		t.Fatalf("expected Runner=='omp' on EventDone, got %q", runnerLabel)
	}
	if !sawSkillInSys.Load() || !sawAllowedInSys.Load() || sawBlockedInSys.Load() || seenBlockedTool.Load() {
		t.Fatalf("skill/allowlist mismatch: skill=%v allowed=%v blockedInSys=%v blockedCalled=%v", sawSkillInSys.Load(), sawAllowedInSys.Load(), sawBlockedInSys.Load(), seenBlockedTool.Load())
	}
	if mcpToolCallHits.Load() == 0 || !strings.Contains(delta1.String(), "OMP_ACP_MCP_OK=true") {
		t.Fatalf("expected OMP ACP to call HTTP MCP tool, got hits=%d delta=%q", mcpToolCallHits.Load(), delta1.String())
	}

	// Turn 2: Warm persistent process (sub-second!).
	t2 := time.Now()
	var delta2 strings.Builder
	if err := r.HandleTurn(context.Background(), "req-omp-2", "s1", "Follow up", "", func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventDelta {
			delta2.WriteString(ev.Content)
		}
	}); err != nil {
		t.Fatalf("OMP ACP Turn 2 failed: %v", err)
	}
	t.Logf("OMP ACP Turn 2 (warm): %s delta=%q", time.Since(t2), delta2.String())
	if !strings.Contains(delta2.String(), "WARM_MSGS=") {
		t.Fatalf("unexpected Turn 2 delta: %q", delta2.String())
	}

	// Turn 3: Simulate sandbox suspend/resume (Close + session/load).
	_ = r.Close()
	t3 := time.Now()
	var delta3 strings.Builder
	if err := r.HandleTurn(context.Background(), "req-omp-3", "s1", "After resume", "", func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventDelta {
			delta3.WriteString(ev.Content)
		}
	}); err != nil {
		t.Fatalf("OMP ACP Turn 3 (session/load) failed: %v", err)
	}
	t.Logf("OMP ACP Turn 3 (session/load): %s delta=%q", time.Since(t3), delta3.String())
	if !strings.Contains(delta3.String(), "RELOADED_MSGS=") || strings.Contains(delta3.String(), "RELOADED_MSGS=2") {
		t.Fatalf("expected session/load to restore full conversation history (>2 msgs), got delta=%q", delta3.String())
	}
}
