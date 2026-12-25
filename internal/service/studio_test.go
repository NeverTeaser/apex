package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func newFakeStudioMetaStore() *testutil.MemMeta {
	m := testutil.NewMemMeta()
	m.AutoTenant = true
	return m
}

func TestToolPresetAndMCPAllowlistIntersection(t *testing.T) {
	mode, tools := resolveToolPreset("readonly", nil)
	if mode != "allowlist" || len(tools) != 3 {
		t.Fatalf("unexpected readonly preset: mode=%q tools=%v", mode, tools)
	}
	got := intersectAllowlists([]string{"loki_query", "loki_labels"}, []string{"loki_query", "loki_delete"})
	if len(got) != 1 || got[0] != "loki_query" {
		t.Fatalf("unexpected intersection: %v", got)
	}
	disjoint := intersectAllowlists([]string{"loki_query"}, []string{"loki_delete"})
	if len(disjoint) != 1 || disjoint[0] != denyAllToolSentinel {
		t.Fatalf("expected deny-all sentinel on disjoint allowlists, got %v", disjoint)
	}
}

func TestDiscoverMCPServerTools(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		w.Header().Set("Content-Type", "application/json")
		if rpc.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "sess-123")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": map[string]any{}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": map[string]any{"tools": []map[string]any{{"name": "query_sql", "description": "Read-only SQL"}, {"name": "list_tables", "description": "Show tables"}}}})
	}))
	defer srv.Close()
	meta := newFakeStudioMetaStore()
	meta.MCPs["mcp-sql"] = domain.MCPServer{ID: "mcp-sql", Slug: "sql", Transport: "http", Endpoint: srv.URL, Enabled: true}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	tools, err := svc.DiscoverMCPServerTools(context.Background(), "mcp-sql")
	if err != nil || len(tools) != 2 || tools[0].Name != "query_sql" || len(meta.MCPs["mcp-sql"].CachedTools) != 2 {
		t.Fatalf("discover failed: tools=%+v err=%v", tools, err)
	}
}

func TestSkillAndMCPSlugAutoGenerationAndHTTPMCPEgressAuth(t *testing.T) {
	meta := newFakeStudioMetaStore()
	axFake := &fakeAXClient{lastGateway: map[string]any{
		"apiVersion": "ax.io/v1alpha1", "kind": "Gateway", "metadata": map[string]any{"name": "platform-ai-gw", "atespace": "default"},
		"spec": map[string]any{"egress": []any{map[string]any{"http": map[string]any{"hostnames": []any{"ax-platform.ax-system.svc.cluster.local"}, "ports": map[string]any{"numbers": []any{float64(8080)}}}}}},
	}}
	secrets := &fakeSecretStoreWithDNS{}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, secrets, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"}})

	if sk, err := svc.UpsertSkill(adminCtx, domain.UpsertSkillRequest{Name: "e2e-kb-demo", Content: "demo rule"}); err != nil || sk.Slug != "e2e-kb-demo" {
		t.Fatalf("ASCII slug: %+v %v", sk, err)
	}
	if sk, err := svc.UpsertSkill(adminCtx, domain.UpsertSkillRequest{Name: "内部知识库规范", Content: "cjk rule"}); err != nil || !strings.HasPrefix(sk.Slug, "skill-") || sk.Slug == "agent" {
		t.Fatalf("CJK slug: %+v %v", sk, err)
	}
	mcpNoAuth, err := svc.UpsertMCPServer(adminCtx, domain.UpsertMCPServerRequest{Name: "RAGFlow KB", Transport: "http", Endpoint: "http://ragflow.ax-system.svc.cluster.local:9382/mcp"})
	gwRaw, _ := json.Marshal(axFake.lastGateway)
	if err != nil || mcpNoAuth.Slug != "ragflow-kb" || !strings.Contains(string(gwRaw), "ragflow.ax-system.svc.cluster.local") || !strings.Contains(string(gwRaw), "9382") || !strings.Contains(string(gwRaw), "8080") {
		t.Fatalf("no-auth HTTP MCP failed: %+v err=%v gw=%s", mcpNoAuth, err, string(gwRaw))
	}
	mcpIP, err := svc.UpsertMCPServer(adminCtx, domain.UpsertMCPServerRequest{Name: "内部知识库", Transport: "http", Endpoint: "http://192.168.88.166:18999/mcp", APIKey: "kb-secret-token"})
	gwRaw, _ = json.Marshal(axFake.lastGateway)
	if err != nil || !strings.HasPrefix(mcpIP.Slug, "mcp-") || mcpIP.Slug == "agent" || secrets.dnsAliases["192.168.88.166"] != "ip-192-168-88-166.egress.apex.local" || !strings.Contains(string(gwRaw), "ip-192-168-88-166.egress.apex.local") || !strings.Contains(string(gwRaw), "18999") {
		t.Fatalf("IP HTTP MCP failed: %+v err=%v aliases=%+v", mcpIP, err, secrets.dnsAliases)
	}
	built := svc.buildSandboxMCPServer(adminCtx, meta.MCPs[mcpIP.ID], []string{"kb_search"})
	if built.Endpoint != "http://ip-192-168-88-166.egress.apex.local:18999/mcp" || built.Headers["Authorization"] != "Bearer kb-secret-token" {
		t.Fatalf("compiled MCP server unexpected: %+v", built)
	}
}

func TestWebSearchTwoTierControl(t *testing.T) {
	st, ax := newFakeStudioMetaStore(), testutil.NewMemAX()
	st.Models["m-ws"] = domain.ModelConfig{ID: "m-ws", Name: "Capable", APIProtocol: "openai-completions", BaseURL: "https://ai.example/v1", ModelID: "gpt-5", GatewayName: "gw-1", WebSearch: true, IsDefault: true, IsShared: true}
	st.Models["m-no"] = domain.ModelConfig{ID: "m-no", Name: "Offline", APIProtocol: "openai-completions", BaseURL: "https://ai.example/v1", ModelID: "local-llm", GatewayName: "gw-1", WebSearch: false, IsShared: true}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "gw-1", PlatformHost: "ax-platform.ax-system.svc.cluster.local", PlatformPort: 8080}, ax, nil, nil, NewSessionHub(), nil, "").
		WithMetadataStore(st).
		WithHarnessEngine(harness.NewEngine(16, nil))
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"}})
	bTrue, bFalse := true, false

	cases := []struct {
		name, mcID string
		ws         *bool
		want       string
	}{
		{"t-off", "m-ws", &bFalse, "false"},
		{"t-on", "m-ws", &bTrue, "true"},
		{"t-inherit", "m-ws", nil, "true"},
		{"t-blocked-by-model", "m-no", &bTrue, "false"},
		{"t-default-on", "", &bTrue, "true"},
		{"t-default-off", "", &bFalse, "false"},
	}
	for _, tc := range cases {
		task, err := svc.CreateTask(ctx, domain.CreateTaskRequest{
			Name: tc.name, GatewayName: "gw-1", WorkspaceName: "ws-1", ModelConfigID: tc.mcID, WebSearch: tc.ws, AutoResume: &bFalse,
		})
		if err != nil {
			t.Fatalf("CreateTask(%s) failed: %v", tc.name, err)
		}
		if got := taskEnvValue(task, "AI_WEB_SEARCH"); got != tc.want {
			t.Fatalf("CreateTask(%s): AI_WEB_SEARCH=%q, want %q", tc.name, got, tc.want)
		}
	}
}
