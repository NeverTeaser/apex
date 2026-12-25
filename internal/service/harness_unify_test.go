package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestCustomTemplateWithBuiltinReactBaseRoutesToHarness(t *testing.T) {
	meta := testutil.NewMemMeta()
	meta.AutoTenant = true
	meta.Models["m1"] = domain.ModelConfig{ID: "m1", ModelID: "gpt-test", APIProtocol: "openai-completions", BaseURL: "https://ai.example/v1", GatewayName: "gw-1", IsShared: true}
	meta.Templates["sre-builtin"] = domain.AgentTemplate{
		ID:           "sre-builtin",
		Name:         "SRE Builtin",
		BaseRunner:   "builtin-react",
		DefaultModel: "tpl-model",
		SystemPrompt: "You are an SRE specialist.",
		Image:        "reg.local/custom-sre:v1",
		MCPJSON:      `{"mcpServers":{"ops":{"url":"https://ops.example/mcp"}}}`,
		IsShared:     true,
	}
	axFake := testutil.NewMemAX()
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "gw-1"}, axFake, nil, nil, NewSessionHub(), nil, "").
		WithMetadataStore(meta).
		WithHarnessEngine(harness.NewEngine(16, nil))

	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"}})
	resp, err := svc.CreateTask(ctx, domain.CreateTaskRequest{
		Name:          "sre-bot",
		Runner:        "sre-builtin",
		ModelConfigID: "m1",
		GatewayName:   "gw-1",
	})
	if err != nil {
		t.Fatalf("CreateTask custom builtin-react template failed: %v", err)
	}
	if resp["execution_mode"] != "harness" || len(axFake.Tasks) != 0 {
		t.Fatalf("expected custom builtin-react template to run in harness without AX task: resp=%+v axTasks=%+v", resp, axFake.Tasks)
	}
	ha, err := meta.GetHarnessAgent(ctx, "default", "sre-bot")
	if err != nil || ha == nil || ha.SystemPrompt != "You are an SRE specialist." || ha.Model != "tpl-model" || ha.Image != "reg.local/custom-sre:v1" || !strings.Contains(ha.MCPJSON, "ops.example") {
		t.Fatalf("unexpected persisted HarnessAgent: %+v err=%v", ha, err)
	}
}

func TestMigrateLegacyBuiltinTasksUpgradesOnlyLegacyBuiltinAndPreservesConfig(t *testing.T) {
	axFake := &fakeCollabAXClient{tasks: map[string]map[string]any{
		"legacy-ephem": {
			"metadata": map[string]any{"name": "legacy-ephem", "atespace": "default", "labels": map[string]any{"runner": "builtin-react"}},
			"spec": map[string]any{
				"gateway":   map[string]any{"name": "ds-sw"},
				"workspace": map[string]any{"name": "platform-go-ws-500m-1gi"},
				"goal":      map[string]any{"text": "Old ephemeral bot"},
				"env": []any{
					map[string]any{"name": "AGENT_RUNNER", "value": "builtin-react"},
					map[string]any{"name": "AI_MODEL", "value": "deepseek-flash"},
					map[string]any{"name": "AI_MODEL_CONFIG_ID", "value": "ds"},
					map[string]any{"name": "AGENT_SYSTEM_PROMPT", "value": "Legacy prompt"},
					map[string]any{"name": "AI_WEB_SEARCH", "value": "true"},
					map[string]any{"name": "AX_TOOL_MODE", "value": "allowlist"},
					map[string]any{"name": "AX_ENABLED_TOOLS", "value": "read,grep"},
					map[string]any{"name": "AX_ENABLE_COLLAB", "value": "1"},
					map[string]any{"name": "AX_COLLAB_ALLOWED_AGENTS", "value": "worker-a,worker-b"},
					map[string]any{"name": "CUSTOM_FLAG", "value": "yes"},
				},
			},
		},
		"legacy-persist": {
			"metadata": map[string]any{"name": "legacy-persist", "atespace": "default"},
			"spec": map[string]any{
				"gateway":   map[string]any{"name": "ds-sw"},
				"workspace": map[string]any{"name": "my-custom-repo"},
				"env": []any{
					map[string]any{"name": "AGENT_RUNNER", "value": "builtin-react"},
				},
			},
		},
		"keep-omp": {
			"metadata": map[string]any{"name": "keep-omp", "atespace": "default", "labels": map[string]any{"runner": "omp"}},
			"spec":     map[string]any{"env": []any{map[string]any{"name": "AGENT_RUNNER", "value": "omp"}}},
		},
		"sbe-lazy-123": {
			"metadata": map[string]any{"name": "sbe-lazy-123", "atespace": "default", "labels": map[string]any{"apex.role": "lazy-sandbox", "runner": "tool-exec"}},
			"spec":     map[string]any{"env": []any{map[string]any{"name": "AGENT_RUNNER", "value": "tool-exec"}}},
		},
		"custom-cmd-bot": {
			"metadata": map[string]any{"name": "custom-cmd-bot", "atespace": "default"},
			"spec":     map[string]any{"commands": []any{"python3", "/app/worker.py"}, "env": []any{map[string]any{"name": "AGENT_RUNNER", "value": "builtin-react"}}},
		},
		"active-run-bot": {
			"metadata": map[string]any{"name": "active-run-bot", "atespace": "default"},
			"spec":     map[string]any{"env": []any{map[string]any{"name": "AGENT_RUNNER", "value": "builtin-react"}}},
		},
	}}
	meta := testutil.NewMemMeta()
	meta.AutoTenant = true
	meta.TaskOwners["default/legacy-ephem"] = domain.TaskOwnerRecord{Atespace: "default", TaskName: "legacy-ephem", OwnerID: "usr-1", OwnerUsername: "admin"}

	hub := NewSessionHub()
	_, unregActive := hub.RegisterBridge("default", "active-run-bot", "builtin-react")
	defer unregActive()
	_, cleanupActive, err := hub.OpenRequest("default", "active-run-bot", protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: "run-active", SessionID: "default"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupActive()

	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "ds-sw"}, axFake, nil, nil, hub, nil, "").
		WithMetadataStore(meta).
		WithHarnessEngine(harness.NewEngine(16, nil))

	n := svc.MigrateLegacyBuiltinTasks(context.Background())
	if n != 2 {
		t.Fatalf("expected 2 migrated legacy tasks, got %d", n)
	}
	ephem, err := meta.GetHarnessAgent(context.Background(), "default", "legacy-ephem")
	if err != nil || ephem == nil || ephem.WorkspaceName != "" || ephem.SystemPrompt != "Legacy prompt" || !ephem.WebSearch || !ephem.CollabEnabled || len(ephem.CollabTargets) != 2 || ephem.ToolMode != "allowlist" || ephem.Env["CUSTOM_FLAG"] != "yes" || ephem.OwnerUsername != "admin" {
		t.Fatalf("unexpected migrated legacy-ephem: %+v err=%v", ephem, err)
	}
	persist, err := meta.GetHarnessAgent(context.Background(), "default", "legacy-persist")
	if err != nil || persist == nil || persist.WorkspaceName != "my-custom-repo" {
		t.Fatalf("expected legacy-persist to preserve custom workspace, got %+v err=%v", persist, err)
	}
	if _, err := axFake.GetTask(context.Background(), "default", "keep-omp"); err != nil {
		t.Fatalf("keep-omp should remain untouched: %v", err)
	}
	if _, err := axFake.GetTask(context.Background(), "default", "sbe-lazy-123"); err != nil {
		t.Fatalf("sbe-lazy-123 should remain untouched: %v", err)
	}
	if _, err := axFake.GetTask(context.Background(), "default", "custom-cmd-bot"); err != nil {
		t.Fatalf("custom-cmd-bot should remain untouched: %v", err)
	}
	if _, err := axFake.GetTask(context.Background(), "default", "active-run-bot"); err != nil {
		t.Fatalf("active-run-bot with active run should remain untouched: %v", err)
	}
}

func TestCompactTaskSessionPersistsAndResetsOnClear(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":\"- Goal: keep deploy notes\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer llmSrv.Close()

	meta := testutil.NewMemMeta()
	meta.AutoTenant = true
	meta.Models["mc-1"] = domain.ModelConfig{ID: "mc-1", ModelID: "mock-1", APIProtocol: "openai-completions", BaseURL: llmSrv.URL, GatewayName: "gw-1", IsShared: true}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "gw-1"}, testutil.NewMemAX(), nil, nil, NewSessionHub(), nil, "").
		WithMetadataStore(meta).
		WithHarnessEngine(harness.NewEngine(16, nil))

	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"}})
	if _, err := svc.CreateTask(ctx, domain.CreateTaskRequest{Name: "compact-bot", Runner: "builtin-react", ModelConfigID: "mc-1", GatewayName: "gw-1"}); err != nil {
		t.Fatal(err)
	}
	for i := range 6 {
		_ = meta.AppendTranscriptTurn(ctx, "default", "compact-bot", "default",
			domain.TranscriptMessage{Role: "user", Content: fmt.Sprintf("user turn %d %s", i, strings.Repeat("info ", 40))},
			domain.TranscriptMessage{Role: "assistant", Content: fmt.Sprintf("assistant turn %d %s", i, strings.Repeat("reply ", 40))},
		)
	}

	res, err := svc.CompactTaskSession(ctx, "default", "compact-bot", "default", 2)
	if err != nil {
		t.Fatalf("CompactTaskSession failed: %v", err)
	}
	if !res.Compacted || res.CompactedMessages != 8 || res.RetainedMessages != 4 || res.CompactionCount != 1 || !strings.Contains(res.Summary, "keep deploy notes") {
		t.Fatalf("unexpected compaction result: %+v", res)
	}
	sc, err := svc.GetTaskSessionConfig(ctx, "default", "compact-bot", "default")
	if err != nil || sc.CompactionCount != 1 || sc.CompactedBefore == nil || !strings.Contains(sc.CompactionSummary, "keep deploy notes") {
		t.Fatalf("expected persisted session compaction config, got %+v err=%v", sc, err)
	}
	if err := svc.ClearTranscript(ctx, "default", "compact-bot", "default"); err != nil {
		t.Fatal(err)
	}
	scAfter, err := svc.GetTaskSessionConfig(ctx, "default", "compact-bot", "default")
	if err != nil || scAfter.CompactionCount != 0 || scAfter.CompactionSummary != "" || scAfter.CompactedBefore != nil {
		t.Fatalf("expected ClearTranscript to reset compaction state, got %+v err=%v", scAfter, err)
	}
}

func TestExternalRuntimesDeveloperOnlyPolicy(t *testing.T) {
	meta := testutil.NewMemMeta()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default", Name: "Default", IsDefault: true}
	_ = meta.UpsertTenantMember(context.Background(), "default", "usr-caller", "caller")
	_ = meta.UpsertTenantMember(context.Background(), "default", "usr-dev", "developer")
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "gw-1"}, testutil.NewMemAX(), nil, nil, NewSessionHub(), nil, "").
		WithMetadataStore(meta).
		WithHarnessEngine(harness.NewEngine(16, nil))

	callerCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "usr-caller", Username: "alice", Role: "member"}, AuthType: "session", Scopes: []string{"*"}})
	devCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "usr-dev", Username: "bob", Role: "member"}, AuthType: "session", Scopes: []string{"*"}})

	callerTpls := svc.ListTemplates(callerCtx)
	if len(callerTpls) != 1 || callerTpls[0].ID != "builtin-react" || callerTpls[0].DeveloperOnly {
		t.Fatalf("expected caller to see only builtin-react template, got %+v", callerTpls)
	}
	devTpls := svc.ListTemplates(devCtx)
	devOnlyCnt := 0
	for _, tpl := range devTpls {
		if tpl.DeveloperOnly {
			devOnlyCnt++
		}
	}
	if devOnlyCnt < 4 {
		t.Fatalf("expected developer to see external templates marked developer_only=true, got %+v", devTpls)
	}
}
