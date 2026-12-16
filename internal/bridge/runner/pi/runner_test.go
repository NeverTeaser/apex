package pi

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runner/omp"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func piModel(u, m, p string) bridgecfg.ModelConfig {
	return bridgecfg.ModelConfig{BaseURL: u, APIKey: "placeholder", Model: m, Protocol: p, ContextWindow: 131072, MaxTokens: 16384}
}
func TestPIConfigEventsAndMockCLI(t *testing.T) {
	d1, d2, ws := t.TempDir(), t.TempDir(), t.TempDir()
	r1 := New(bridgecfg.Config{WorkspaceDir: d1, SystemPrompt: "Be concise.", SkillsJSON: `{"code-review":"---\nname: code-review\ndescription: Review Go code\n---\nCheck errors."}`, Model: piModel("https://aigateway.example/v1", "deepseek-v4", "openai-completions")})
	e1 := r1.ensureConfig(r1.piHome, r1.sessionDir, "deepseek-v4", "", r1.effectiveWebSearch(nil), nil)
	mod1, _ := os.ReadFile(filepath.Join(d1, ".ax/pi-home/.pi/agent/models.json"))
	sk1, _ := os.ReadFile(filepath.Join(d1, ".ax/pi-home/.pi/agent/skills/code-review/SKILL.md"))
	ev, ok := omp.MapEvent("req-1", "sess-1", "pi", map[string]any{"type": "message_end", "message": map[string]any{"stopReason": "error", "errorMessage": "quota exceeded"}})
	m2 := piModel("https://claude-proxy.example.com/v1/messages", "claude-sonnet-4-5", "anthropic-messages")
	m2.AuthHeaderMode, m2.ContextWindow = "x-api-key", 200000
	r2 := New(bridgecfg.Config{WorkspaceDir: d2, Model: m2})
	e2 := r2.ensureConfig(r2.piHome, r2.sessionDir, "claude-sonnet-4-5", "", r2.effectiveWebSearch(nil), nil)
	mod2, _ := os.ReadFile(filepath.Join(d2, ".ax/pi-home/.pi/agent/models.json"))
	capP, bin, wsF := filepath.Join(ws, "captured.txt"), filepath.Join(ws, "mock-pi"), false
	_ = os.WriteFile(bin, []byte("#!/bin/sh\n{ echo \"OPENAI_BASE_URL=$OPENAI_BASE_URL\"; echo \"AX_CALLER_AGENT_ID=$AX_CALLER_AGENT_ID\"; echo \"AX_ALLOWED_COLLAB_AGENTS=$AX_ALLOWED_COLLAB_AGENTS\"; echo \"ARGS=$*\"; } > "+capP+"\necho '{\"type\":\"message_update\",\"assistantMessageEvent\":{\"type\":\"text_delta\",\"delta\":\"pi-ok\"}}'\n"), 0o755)
	m3 := piModel("http://127.0.0.1:19999/v1", "gpt-5", "openai-completions")
	m3.DirectBaseURL, m3.APIKey = "https://direct-pi.example/v1", "sk-test"
	ctx := runtime.WithCollabContext(runtime.WithRuntimeProfile(context.Background(), &protocol.BridgeRuntimeProfile{ProfileID: "agt-pi-1", AgentName: "Pi专家", WebSearch: &wsF, CallableAgents: []protocol.BridgeRuntimeCallableAgent{{AgentID: "agt-sub-1", AgentName: "子专家"}}}), "agt-pi-1", "Pi专家", "team-pi", 1)
	var gotDelta, gotDone bool
	e3 := New(bridgecfg.Config{WorkspaceDir: ws, WebSearch: true, PIBin: bin, Model: m3}).HandleTurn(ctx, "req-pi-1", "sess-1", "hello pi", "", func(ev protocol.BridgeEvent) {
		gotDelta, gotDone = gotDelta || (ev.Type == protocol.EventDelta && ev.Content == "pi-ok"), gotDone || ev.Type == protocol.EventDone
	})
	capB, _ := os.ReadFile(capP)
	hDir, _ := runtime.ProfileIsolatedDirs(ws, "agt-pi-1", "pi")
	mod3, _ := os.ReadFile(filepath.Join(hDir, ".pi/agent/models.json"))
	if s2, c := string(mod2), string(capB); e1 != nil || !strings.Contains(string(mod1), `"supportsDeveloperRole": false`) || !strings.Contains(string(mod1), `"axgateway"`) || !strings.Contains(string(sk1), "Review Go code") || !ok || ev.Type != protocol.EventError || ev.Error != "quota exceeded" || e2 != nil || !strings.Contains(s2, `"api": "anthropic-messages"`) || !strings.Contains(s2, `"baseUrl": "https://claude-proxy.example.com"`) || !strings.Contains(s2, `"authHeader": false`) || !strings.Contains(s2, `"supportsEagerToolInputStreaming": false`) || e3 != nil || !gotDelta || !gotDone || !strings.Contains(c, "OPENAI_BASE_URL=https://direct-pi.example/v1") || !strings.Contains(c, "AX_CALLER_AGENT_ID=agt-pi-1") || !strings.Contains(c, "AX_ALLOWED_COLLAB_AGENTS=agt-sub-1") || strings.Contains(c, proxy.NativeWebSearchHint) || !strings.Contains(string(mod3), `"baseUrl": "https://direct-pi.example/v1"`) {
		t.Fatalf("pi checks failed: e=(%v,%v,%v)", e1, e2, e3)
	}
}
func TestProp_BUG34_PIToolMappingPreservesExactNames(t *testing.T) {
	pool := []string{"glob", "find_files", "read_file", "write_file", "edit_file", "grep_search", "run_shell", "read", "grep", "find", "ls", "write", "edit", "bash", "unknown_x", "publish_artifact"}
	type in struct {
		mode, evTool string
		enabled      []string
	}
	testutil.Check(t, "BUG-34 PI tool mapping preserves exact names", 3342, 100, func(rng *rand.Rand) in {
		en := make([]string, rng.Intn(8))
		for i := range en {
			en[i] = pool[rng.Intn(len(pool))]
		}
		return in{runtime.If(rng.Intn(4) == 0, "none", "allowlist"), testutil.RandIdent(rng, 2, 12), en}
	}, nil, func(tr in) error {
		args, seen, want := runtime.BuildCLIAgentArgs(false, []string{"-p"}, false, tr.mode, tr.enabled, piAliases, nil, false, "", "", false, false, "hi"), map[string]bool{}, []string(nil)
		for _, raw := range tr.enabled {
			for _, n := range piAliases[strings.TrimSpace(raw)] {
				if !seen[n] {
					seen[n], want = true, append(want, n)
				}
			}
		}
		hasNo, toolsVal := slices.Contains(args, "--no-tools"), ""
		if idx := slices.Index(args, "--tools"); idx >= 0 && idx+1 < len(args) {
			toolsVal = args[idx+1]
		}
		wantT := runtime.If(tr.mode == "none", "", strings.Join(want, ","))
		ev, ok := runtime.MapAgentJSONLEvent("r1", "s1", "pi", map[string]any{"type": "tool_execution_end", "toolName": tr.evTool, "result": "ok"})
		if toolsVal != wantT || hasNo != (wantT == "") || !ok || ev.Tool != tr.evTool {
			return fmt.Errorf("got=(%q,%v) want=(%q,%v) ev=%q/%q", toolsVal, hasNo, wantT, wantT == "", ev.Tool, tr.evTool)
		}
		return nil
	})
}

func TestPiThinkingEndFallbackWithoutDelta(t *testing.T) {
	mapper := runtime.NewAgentJSONLMapper("req-1", "s-1", "pi")
	// 1. thinking_start -> thinking_end (no thinking_delta) must emit EventThinking
	if _, ok := mapper(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_start", "contentIndex": float64(0)}}); ok {
		t.Fatal("thinking_start should not emit")
	}
	ev, ok := mapper(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_end", "contentIndex": float64(0), "content": "reasoned step"}})
	if !ok || ev.Type != protocol.EventThinking || ev.Content != "reasoned step" {
		t.Fatalf("expected thinking_end fallback, got ok=%v ev=%+v", ok, ev)
	}
	// 2. thinking_start -> thinking_delta -> thinking_end must NOT duplicate
	mapper(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_start", "contentIndex": float64(1)}})
	ev2, ok2 := mapper(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_delta", "contentIndex": float64(1), "delta": "part"}})
	if !ok2 || ev2.Type != protocol.EventThinking || ev2.Content != "part" {
		t.Fatalf("expected thinking_delta, got ok=%v ev=%+v", ok2, ev2)
	}
	if _, dup := mapper(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_end", "contentIndex": float64(1), "content": "part"}}); dup {
		t.Fatal("thinking_end must not duplicate after thinking_delta")
	}
}
