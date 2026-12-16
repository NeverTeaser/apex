package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type studioTestEnv struct {
	handler                        http.Handler
	store                          *testutil.MemMeta
	adminKey, invokeKey, bridgeTok string
}

func newStudioTestEnv(t *testing.T) *studioTestEnv {
	t.Helper()
	store, ax := testutil.NewMemMeta(), testutil.NewMemAX()
	store.Users["u-admin"], store.Users["u-caller"] = domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, domain.User{ID: "u-caller", Username: "caller", Role: "member"}
	store.Members["default:u-caller"] = domain.TenantMember{TenantID: "default", UserID: "u-caller", Role: "caller"}
	adminKey, invokeKey, bridgeTok := "kak_admin_studio_test", "kak_invoke_studio_test", "bridge-tok-secret"
	store.AddKey(adminKey, domain.APIKey{ID: "k-admin", UserID: "u-admin", Name: "AdminKey", Scopes: []string{"*"}, AllowedAgents: []string{"*"}})
	store.AddKey(invokeKey, domain.APIKey{ID: "k-invoke", UserID: "u-caller", Name: "InvokeKey", TenantID: "default", Scopes: []string{"invoke"}, AllowedAgents: []string{"*"}})
	ax.Tasks["default/shared-runtime"] = map[string]any{"metadata": map[string]any{"name": "shared-runtime"}, "status": map[string]any{"phase": "Running"}}
	svc := service.NewHubService(config.Config{DefaultAtespace: "default", BridgeToken: bridgeTok}, ax, nil, nil, service.NewSessionHub(), nil, "# Spec").WithMetadataStore(store)
	return &studioTestEnv{handler: NewServer(svc, nil, nil).Handler(), store: store, adminKey: adminKey, invokeKey: invokeKey, bridgeTok: bridgeTok}
}

func (e *studioTestEnv) doJSON(method, path, bearer, bridgeTok string, body any) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req, rec := httptest.NewRequest(method, path, bytes.NewReader(raw)), httptest.NewRecorder()
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if bridgeTok != "" {
		req.Header.Set("X-Bridge-Token", bridgeTok)
	}
	e.handler.ServeHTTP(rec, req)
	return rec
}

func TestStudioSkillsAndMCPServersCRUD(t *testing.T) {
	env := newStudioTestEnv(t)
	var skEnv struct {
		OK   bool         `json:"ok"`
		Data domain.Skill `json:"data"`
	}
	rec := env.doJSON("POST", "/rpc/v1/skill.upsert", env.adminKey, "", map[string]any{"name": "go-testing", "description": "Write Go tests", "content": "# Go Testing\nAlways run with -race."})
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &skEnv) != nil || !skEnv.OK || skEnv.Data.ID == "" || skEnv.Data.Slug != "go-testing" {
		t.Fatalf("create skill: %d %s", rec.Code, rec.Body.String())
	}
	if r := env.doJSON("POST", "/rpc/v1/skill.list", env.adminKey, "", map[string]any{}); r.Code != 200 || !strings.Contains(r.Body.String(), "go-testing") {
		t.Fatalf("list skills: %d", r.Code)
	}
	if r := env.doJSON("POST", "/rpc/v1/skill.delete", env.adminKey, "", map[string]any{"id": skEnv.Data.ID}); r.Code != 200 || !strings.Contains(r.Body.String(), `"deleted":true`) {
		t.Fatalf("delete skill: %d", r.Code)
	}
	var mcpEnv struct {
		OK   bool             `json:"ok"`
		Data domain.MCPServer `json:"data"`
	}
	rec = env.doJSON("POST", "/rpc/v1/mcp.upsert", env.adminKey, "", map[string]any{"name": "Ops MCP", "transport": "http", "endpoint": "http://mcp.local/rpc"})
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &mcpEnv) != nil || !mcpEnv.OK || mcpEnv.Data.Slug != "ops-mcp" {
		t.Fatalf("create mcp: %d %s", rec.Code, rec.Body.String())
	}
	if r := env.doJSON("POST", "/rpc/v1/mcp.list", env.adminKey, "", map[string]any{}); r.Code != 200 || !strings.Contains(r.Body.String(), "Ops MCP") || env.doJSON("POST", "/rpc/v1/mcp.delete", env.adminKey, "", map[string]any{"id": mcpEnv.Data.ID}).Code != 200 {
		t.Fatal("mcp list/delete failed")
	}
	req, badRec := httptest.NewRequest("POST", "/rpc/v1/skill.upsert", strings.NewReader("{bad")), httptest.NewRecorder()
	req.Header.Set("Authorization", "Bearer "+env.adminKey)
	env.handler.ServeHTTP(badRec, req)
	if badRec.Code != 400 {
		t.Fatalf("bad JSON: %d", badRec.Code)
	}
}

func TestStudioBridgeProfileAuthAndResolution(t *testing.T) {
	env := newStudioTestEnv(t)
	if env.doJSON("POST", "/rpc/v1/skill.upsert", env.adminKey, "", map[string]any{"id": "sk-audit", "name": "security-audit", "content": "Check auth boundaries."}).Code != 200 {
		t.Fatal("seed skill failed")
	}
	env.store.Agents["agt-worker"] = domain.SmartAgent{ID: "agt-worker", Atespace: "default", Name: "代码工程师", Description: "负责编写代码", Visibility: "tenant", TargetTask: "shared-runtime", SystemPrompt: "Write clean Go."}
	env.store.Agents["agt-leader"] = domain.SmartAgent{ID: "agt-leader", Atespace: "default", Name: "架构统筹", Visibility: "tenant", TargetTask: "shared-runtime", SystemPrompt: "Coordinate specialists.", SkillIDs: []string{"sk-audit"}, CallableAgents: []domain.SmartAgentCallableAgent{{AgentID: "agt-worker"}}}

	if env.doJSON("GET", "/internal/bridge/profile?id=agt-leader", "", "wrong-token", nil).Code != 401 || env.doJSON("GET", "/internal/bridge/profile", "", env.bridgeTok, nil).Code != 400 {
		t.Fatal("bridge profile auth/validation failed")
	}
	var prof protocol.BridgeRuntimeProfile
	if rec := env.doJSON("GET", "/internal/bridge/profile?id=agt-leader", "", env.bridgeTok, nil); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &prof) != nil || prof.ProfileID != "agt-leader" || prof.AgentName != "架构统筹" || len(prof.Skills) != 1 || len(prof.CallableAgents) != 1 || prof.CallableAgents[0].AgentID != "agt-worker" {
		t.Fatalf("profile=%+v code=%d", prof, rec.Code)
	}
}

func TestBridgeMCPProxyStripsBridgeTokenAndInjectsUpstreamHeaders(t *testing.T) {
	var seenBridgeTok, seenAuth, seenSession string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenBridgeTok, seenAuth, seenSession = r.Header.Get("X-Bridge-Token"), r.Header.Get("Authorization"), r.Header.Get("Mcp-Session-Id")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "up-sess-9")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`))
	}))
	defer upstream.Close()
	env := newStudioTestEnv(t)
	env.store.MCPs["mcp-kb-1"] = domain.MCPServer{ID: "mcp-kb-1", Slug: "kb", Transport: "http", Endpoint: upstream.URL + "/mcp", Headers: map[string]string{"Authorization": "Bearer secret-upstream"}, Enabled: true}
	if env.doJSON("POST", "/internal/bridge/mcp/mcp-kb-1", "", "wrong-tok", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}).Code != 401 {
		t.Fatal("want 401")
	}
	req, rec := httptest.NewRequest("POST", "/internal/bridge/mcp/mcp-kb-1", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)), httptest.NewRecorder()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Bridge-Token", env.bridgeTok)
	req.Header.Set("Mcp-Session-Id", "client-sess-1")
	env.handler.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) || seenBridgeTok != "" || seenAuth != "Bearer secret-upstream" || seenSession != "client-sess-1" || rec.Header().Get("Mcp-Session-Id") != "up-sess-9" {
		t.Fatalf("mcp proxy failed: code=%d tok=%q auth=%q sess=%q resp=%q", rec.Code, seenBridgeTok, seenAuth, seenSession, rec.Header().Get("Mcp-Session-Id"))
	}
}
