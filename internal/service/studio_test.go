package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func newFakeStudioMetaStore() *testutil.MemMeta {
	m := testutil.NewMemMeta()
	m.AutoTenant = true
	return m
}

func TestCompileBridgeProfileAndMCPAllowlistIntersection(t *testing.T) {
	meta := newFakeStudioMetaStore()
	meta.Skills["skl-1"] = domain.Skill{ID: "skl-1", Slug: "ops-triage", Content: "Always check error rate first."}
	meta.MCPs["mcp-1"] = domain.MCPServer{ID: "mcp-1", Slug: "loki", Transport: "http", Endpoint: "https://mcp.example.com/loki", Enabled: true, DefaultAllowedTools: []string{"loki_query", "loki_labels"}}
	meta.Agents["agt-1"] = domain.SmartAgent{ID: "agt-1", Atespace: "default", Name: "值班排障助手", PromptMode: "override", SystemPrompt: "You are an SRE assistant.", ToolPreset: "readonly", SkillIDs: []string{"skl-1"}, MCPBindings: []domain.SmartAgentMCPBinding{{MCPID: "mcp-1", AllowedTools: []string{"loki_query", "loki_delete"}}}, ConfigVersion: 3}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	prof, err := svc.CompileBridgeProfile(context.Background(), "agt-1", "")
	if err != nil || prof.ToolMode != "allowlist" || len(prof.EnabledTools) != 3 || len(prof.Skills) != 1 || prof.Skills[0].Name != "ops-triage" || len(prof.MCPServers) != 1 || len(prof.MCPServers[0].AllowedTools) != 1 || prof.MCPServers[0].AllowedTools[0] != "loki_query" {
		t.Fatalf("unexpected profile: %+v err=%v", prof, err)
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

func TestMapSmartAgentSessionIDIsolation(t *testing.T) {
	ctxA := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u-alice", Username: "alice"}, AuthType: "session"})
	ctxB := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u-bob", Username: "bob"}, AuthType: "session"})
	uA, mapA, err1 := MapSmartAgentSessionID(ctxA, "agt-weekly", "default")
	uB, mapB, err2 := MapSmartAgentSessionID(ctxB, "agt-weekly", "default")
	if err1 != nil || err2 != nil || uA != "default" || uB != "default" || mapA == mapB {
		t.Fatalf("isolation failed: %q %q %q %q %v %v", uA, uB, mapA, mapB, err1, err2)
	}
}

func TestSmartAgentCollabAndTeamProfileCompilation(t *testing.T) {
	meta := newFakeStudioMetaStore()
	meta.Agents["agt-leader"] = domain.SmartAgent{ID: "agt-leader", Atespace: "default", Name: "统筹助手", Description: "负责拆分并汇总任务", Visibility: "tenant", TargetTask: "shared-builtin-react-runtime", PromptMode: "override", SystemPrompt: "你是统筹专家。", ToolPreset: "none", ConfigVersion: 1}
	meta.Agents["agt-member"] = domain.SmartAgent{ID: "agt-member", Atespace: "default", Name: "代码审计助手", Description: "专注安全与代码审查", Visibility: "tenant", TargetTask: "shared-builtin-react-runtime", PromptMode: "override", SystemPrompt: "你是代码审计专家。", ToolPreset: "readonly", ConfigVersion: 1}
	meta.Agents["agt-other"] = domain.SmartAgent{ID: "agt-other", Atespace: "default", Name: "未授权助手", Visibility: "tenant", TargetTask: "shared-builtin-react-runtime", ConfigVersion: 1}
	axFake := &fakeAXClient{}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"}})

	team, err := svc.CreateTeam(adminCtx, domain.CreateTeamRequest{ID: "team-sa-1", Name: "研发智能体协作组", Mode: "smart_agent", LeaderAgentID: "agt-leader", MemberAgentIDs: []string{"agt-member", "agt-leader"}, MaxCalls: 6})
	if err != nil || team.Mode != "smart_agent" || team.LeaderAgentID != "agt-leader" || team.LeaderTask != "shared-builtin-react-runtime" || len(team.MemberAgentIDs) != 1 || team.MemberAgentIDs[0] != "agt-member" || axFake.lastTask != nil {
		t.Fatalf("CreateTeam unexpected: %+v err=%v lastTask=%v", team, err, axFake.lastTask)
	}
	prof, err := svc.CompileBridgeProfile(adminCtx, "agt-leader", "team-sa-1")
	if err != nil || prof.TeamID != "team-sa-1" || prof.AgentName != "统筹助手" || len(prof.CallableAgents) != 1 || prof.CallableAgents[0].AgentID != "agt-member" || prof.CallableAgents[0].AgentName != "代码审计助手" || !strings.Contains(prof.SystemPrompt, "研发智能体协作组") || !strings.Contains(prof.SystemPrompt, "agt-member") {
		t.Fatalf("CompileBridgeProfile team failed: %+v err=%v", prof, err)
	}
	if cards := svc.ListCollabAgents(adminCtx, "default", "team-sa-1", "shared-builtin-react-runtime", "agt-leader"); len(cards) != 1 || cards[0].Kind != "smart_agent" || cards[0].AgentID != "agt-member" {
		t.Fatalf("unexpected cards: %+v", cards)
	}
	for _, tc := range []struct {
		req  domain.CollabCallRequest
		want error
	}{
		{domain.CollabCallRequest{CallerAgentID: "agt-leader", TargetAgentID: "agt-leader", TeamID: "team-sa-1", Prompt: "self"}, domain.ErrInvalidArgument},
		{domain.CollabCallRequest{CallerAgentID: "agt-leader", TargetAgentID: "agt-member", TeamID: "team-sa-1", CallDepth: 3, Prompt: "deep"}, domain.ErrInvalidArgument},
		{domain.CollabCallRequest{CallerAgentID: "agt-leader", TargetAgentID: "agt-other", TeamID: "team-sa-1", Prompt: "unauth"}, domain.ErrForbidden},
	} {
		if _, err := svc.CallSubAgent(adminCtx, tc.req); !errors.Is(err, tc.want) {
			t.Fatalf("req=%+v want %v got %v", tc.req, tc.want, err)
		}
	}
	if err := svc.DeleteTeam(adminCtx, "team-sa-1"); err != nil || len(meta.Teams) != 0 || len(axFake.deletedTasks) != 0 {
		t.Fatalf("DeleteTeam failed: err=%v teams=%d del=%v", err, len(meta.Teams), axFake.deletedTasks)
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
	meta.Agents["agt-kb"] = domain.SmartAgent{ID: "agt-kb", Atespace: "default", Name: "KB助手", TargetTask: "shared-builtin-react-runtime", MCPBindings: []domain.SmartAgentMCPBinding{{MCPID: mcpIP.ID, AllowedTools: []string{"kb_search"}}}}
	prof, err := svc.CompileBridgeProfile(adminCtx, "agt-kb", "")
	if err != nil || len(prof.MCPServers) != 1 || prof.MCPServers[0].Endpoint != "http://ip-192-168-88-166.egress.apex.local:18999/mcp" || prof.MCPServers[0].Headers["Authorization"] != "Bearer kb-secret-token" {
		t.Fatalf("compiled MCP server unexpected: %+v err=%v", prof, err)
	}
}

type countingBatchStore struct {
	*testutil.MemMeta
	singleSkills, singleMCPs, batchSkills, batchMCPs int
}

func (c *countingBatchStore) GetSkill(ctx context.Context, id string) (*domain.Skill, error) {
	c.singleSkills++
	return c.MemMeta.GetSkill(ctx, id)
}
func (c *countingBatchStore) GetMCPServer(ctx context.Context, id string) (*domain.MCPServer, error) {
	c.singleMCPs++
	return c.MemMeta.GetMCPServer(ctx, id)
}
func (c *countingBatchStore) GetSkillsByIDs(ctx context.Context, ids []string) (map[string]domain.Skill, error) {
	c.batchSkills++
	return c.MemMeta.GetSkillsByIDs(ctx, ids)
}
func (c *countingBatchStore) GetMCPServersByIDs(ctx context.Context, ids []string) (map[string]domain.MCPServer, error) {
	c.batchMCPs++
	return c.MemMeta.GetMCPServersByIDs(ctx, ids)
}

func TestCompileBridgeProfileUsesBatchQueriesNoStaleCache(t *testing.T) {
	st := &countingBatchStore{MemMeta: newFakeStudioMetaStore()}
	st.Skills["s1"], st.Skills["s2"] = domain.Skill{ID: "s1", Slug: "s1", Content: "v1"}, domain.Skill{ID: "s2", Slug: "s2", Content: "v2"}
	st.MCPs["m1"], st.MCPs["m2"] = domain.MCPServer{ID: "m1", Slug: "m1", Transport: "http", Endpoint: "http://m1", Enabled: true}, domain.MCPServer{ID: "m2", Slug: "m2", Transport: "http", Endpoint: "http://m2", Enabled: true}
	st.Agents["a1"] = domain.SmartAgent{ID: "a1", Atespace: "default", Name: "Batch", SkillIDs: []string{"s1", "s2"}, MCPBindings: []domain.SmartAgentMCPBinding{{MCPID: "m1"}, {MCPID: "m2"}}}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(st)
	p1, err := svc.CompileBridgeProfile(context.Background(), "a1", "")
	if err != nil || len(p1.Skills) != 2 || len(p1.MCPServers) != 2 || st.batchSkills != 1 || st.batchMCPs != 1 || st.singleSkills != 0 || st.singleMCPs != 0 {
		t.Fatalf("expected 1 batch each & 0 single calls: p1=%+v st=%+v err=%v", p1, st, err)
	}
	// Direct DB mutation (simulating another replica) must be visible immediately with zero cache staleness.
	st.Skills["s1"] = domain.Skill{ID: "s1", Slug: "s1", Content: "v1-updated"}
	p2, err := svc.CompileBridgeProfile(context.Background(), "a1", "")
	if err != nil || p2.Skills[0].Content != "v1-updated" {
		t.Fatalf("expected immediate consistency without stale cache, got %+v err=%v", p2, err)
	}
}

func TestWebSearchTwoTierControl(t *testing.T) {
	st, ax := newFakeStudioMetaStore(), &fakeAXClient{}
	st.Models["m-ws"] = domain.ModelConfig{ID: "m-ws", Name: "Capable", APIProtocol: "openai-completions", BaseURL: "https://ai.example/v1", ModelID: "gpt-5", GatewayName: "gw-1", WebSearch: true, IsShared: true}
	st.Models["m-no"] = domain.ModelConfig{ID: "m-no", Name: "Offline", APIProtocol: "openai-completions", BaseURL: "https://ai.example/v1", ModelID: "local-llm", GatewayName: "gw-1", WebSearch: false, IsShared: true}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "gw-1", PlatformHost: "ax-platform.ax-system.svc.cluster.local", PlatformPort: 8080}, ax, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(st)
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"}})
	bTrue, bFalse := true, false

	// 1. Task-level control gated by model capability
	cases := []struct {
		name, mcID, aiURL string
		ws                *bool
		want              string
	}{
		{"t-off", "m-ws", "", &bFalse, "false"},
		{"t-on", "m-ws", "", &bTrue, "true"},
		{"t-inherit", "m-ws", "", nil, "true"},
		{"t-blocked-by-model", "m-no", "", &bTrue, "false"},
		{"t-custom-on", "", "https://custom.example/v1", &bTrue, "true"},
		{"t-custom-off", "", "https://custom.example/v1", nil, "false"},
	}
	for _, tc := range cases {
		task, err := svc.CreateTask(ctx, domain.CreateTaskRequest{
			Name: tc.name, GatewayName: "gw-1", WorkspaceName: "ws-1", ModelConfigID: tc.mcID, AIBaseURL: tc.aiURL, WebSearch: tc.ws, AutoResume: &bFalse,
		})
		if err != nil {
			t.Fatalf("CreateTask(%s) failed: %v", tc.name, err)
		}
		if got := taskEnvValue(task, "AI_WEB_SEARCH"); got != tc.want {
			t.Fatalf("CreateTask(%s): AI_WEB_SEARCH=%q, want %q", tc.name, got, tc.want)
		}
	}

	// 2. SmartAgent-level control gated by model capability
	saCases := []struct {
		id, mcID string
		ws       *bool
		want     bool
	}{
		{"sa-off", "m-ws", &bFalse, false},
		{"sa-on", "m-ws", &bTrue, true},
		{"sa-inherit", "m-ws", nil, true},
		{"sa-blocked", "m-no", &bTrue, false},
		{"sa-nomodel-on", "", &bTrue, true},
	}
	for _, tc := range saCases {
		st.Agents[tc.id] = domain.SmartAgent{ID: tc.id, Atespace: "default", Name: tc.id, ModelConfigID: tc.mcID, WebSearch: tc.ws}
		prof, err := svc.CompileBridgeProfile(ctx, tc.id, "")
		if err != nil || prof.WebSearch == nil || *prof.WebSearch != tc.want {
			t.Fatalf("CompileBridgeProfile(%s): got %+v err=%v, want web_search=%v", tc.id, prof.WebSearch, err, tc.want)
		}
	}
}
