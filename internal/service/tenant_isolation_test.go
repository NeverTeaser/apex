package service_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func newIsolationTestSvc() (*service.HubService, *testutil.MemMeta, *testutil.MemObj) {
	meta, ax, obj := testutil.NewMemMeta(), testutil.NewMemAX(), testutil.NewMemObj()
	cfg := config.Config{DefaultAtespace: "default", BridgeToken: "test-bridge-tok"}
	svc := service.NewHubService(cfg, ax, nil, obj, service.NewSessionHub(), nil, "").WithMetadataStore(meta)
	return svc, meta, obj
}

func memberCtx(userID, username, tenant string) context.Context {
	return domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		AuthType: "session",
		User:     domain.User{ID: userID, Username: username, Role: "member"},
	}), tenant)
}

func TestAPIKeyListStrictTenantIsolation(t *testing.T) {
	svc, store, _ := newMemoryTestSvc()
	store.Tenants["ipms"] = domain.Tenant{ID: "ipms", Slug: "ipms", Name: "IPMS"}
	_ = store.UpsertTenantMember(context.Background(), "ipms", "u-ipms-dev", "developer")
	_ = store.UpsertTenantMember(context.Background(), "default", "u-ipms-dev", "developer")
	_ = store.UpsertTenantMember(context.Background(), "default", "u-default-only", "developer")

	for _, k := range []domain.APIKey{
		{ID: "k-def", KeyHash: "h-def", UserID: "u-admin", TenantID: "default", Name: "def-key"},
		{ID: "k-ipms", KeyHash: "h-ipms", UserID: "u-admin", TenantID: "ipms", Name: "ipms-key"},
		{ID: "k-global", KeyHash: "h-global", UserID: "u-admin", TenantID: "", Name: "global-key"},
		{ID: "k-dev-def", KeyHash: "h-dev-def", UserID: "u-ipms-dev", TenantID: "default", Name: "dev-def"},
		{ID: "k-dev-ipms", KeyHash: "h-dev-ipms", UserID: "u-ipms-dev", TenantID: "ipms", Name: "dev-ipms"},
		{ID: "k-dev-empty", KeyHash: "h-dev-empty", UserID: "u-ipms-dev", TenantID: "", Name: "dev-empty"},
	} {
		_ = store.CreateAPIKey(context.Background(), k)
	}

	adminP := domain.AuthPrincipal{AuthType: "session", User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}}
	ctxAdminIPMS := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), adminP), "ipms")

	// 1. Admin scoped to ipms sees ONLY ipms keys, even if all=true is also passed alongside tenantID="ipms".
	for _, allFlag := range []bool{false, true} {
		keys, err := svc.ListAPIKeys(ctxAdminIPMS, adminP, "ipms", allFlag)
		if err != nil {
			t.Fatalf("admin list ipms keys (all=%v) err: %v", allFlag, err)
		}
		for _, k := range keys {
			if k.TenantID != "ipms" {
				t.Fatalf("admin list ipms keys (all=%v) leaked cross-tenant key: %+v", allFlag, k)
			}
		}
		if len(keys) != 2 {
			t.Fatalf("expected 2 ipms keys, got %d: %+v", len(keys), keys)
		}
	}

	// 2. Admin with explicit all=true and empty tenantID gets platform-wide keys.
	allKeys, err := svc.ListAPIKeys(ctxAdminIPMS, adminP, "", true)
	if err != nil || len(allKeys) != 6 {
		t.Fatalf("expected all 6 keys for explicit platform-wide admin query, got %d err=%v", len(allKeys), err)
	}

	// 3. Multi-tenant developer in ipms sees ONLY their own ipms key (no default or empty-tenant keys).
	devP := domain.AuthPrincipal{AuthType: "session", User: domain.User{ID: "u-ipms-dev", Username: "ipmsdev", Role: "member"}}
	devIPMSCtx := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), devP), "ipms")
	devKeys, err := svc.ListAPIKeys(devIPMSCtx, devP, "ipms", true)
	if err != nil {
		t.Fatalf("dev list ipms keys err: %v", err)
	}
	if len(devKeys) != 1 || devKeys[0].ID != "k-dev-ipms" {
		t.Fatalf("expected only k-dev-ipms for ipms developer, got %+v", devKeys)
	}

	// 4. Non-member querying ipms must receive ErrForbidden (never silently fall back).
	outsiderP := domain.AuthPrincipal{AuthType: "session", User: domain.User{ID: "u-default-only", Username: "defonly", Role: "member"}}
	outsiderCtx := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), outsiderP), "default")
	if _, err := svc.ListAPIKeys(outsiderCtx, outsiderP, "ipms", false); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for outsider listing ipms keys, got %v", err)
	}

	// 5. Tenant-scoped admin API key cannot escalate via all=true.
	scopedAdminP := domain.AuthPrincipal{
		AuthType: "api_key", TenantID: "ipms", Scopes: []string{"*"}, AllowedAgents: []string{"*"},
		User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"},
	}
	scopedCtx := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), scopedAdminP), "ipms")
	scopedKeys, err := svc.ListAPIKeys(scopedCtx, scopedAdminP, "", true)
	if err != nil {
		t.Fatalf("scoped key list err: %v", err)
	}
	for _, k := range scopedKeys {
		if k.TenantID != "ipms" {
			t.Fatalf("ipms-scoped API key leaked non-ipms key: %+v", k)
		}
	}
}

func TestModelSecretAndGatewayTenantIsolation(t *testing.T) {
	svc, store, _ := newMemoryTestSvc()
	store.Tenants["ipms"] = domain.Tenant{ID: "ipms", Slug: "ipms", Name: "IPMS"}
	_ = store.UpsertTenantMember(context.Background(), "ipms", "u-ipms", "developer")

	ipmsDev := memberCtx("u-ipms", "ipms-dev", "ipms")
	// 1. Non-admin cannot bind an arbitrary cross-tenant K8s secret name in UpsertModelConfig.
	_, err := svc.UpsertModelConfig(ipmsDev, domain.UpsertModelConfigRequest{
		ID: "steal-model", Name: "Steal", BaseURL: "https://attacker.example/v1", ModelID: "m1",
		SecretName: "model-default-victim-creds",
	})
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when non-admin sets arbitrary secret_name, got %v", err)
	}

	// 2. Non-admin cannot overwrite platform DefaultSecret via UpsertGateway.
	_, err = svc.UpsertGateway(ipmsDev, domain.CreateGatewayRequest{
		Name: "gw-1", Atespace: "ipms", AIHostname: "api.example.com",
		SecretName: "ax-ai-gateway-key", APIKey: "sk-hijack",
	})
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when non-admin specifies custom gateway secret_name with api_key, got %v", err)
	}

	// 3. Non-admin cannot specify arbitrary git_secret_name in UpsertGateway.
	_, err = svc.UpsertGateway(ipmsDev, domain.CreateGatewayRequest{
		Name: "gw-1", Atespace: "ipms", AIHostname: "api.example.com",
		GitHostname: "git.example.com", GitSecretName: "default-git-creds",
	})
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when non-admin specifies arbitrary git_secret_name, got %v", err)
	}
}

func TestCrossTenantCollabAndArtifactIsolation(t *testing.T) {
	svc, store, obj := newIsolationTestSvc()
	store.Tenants["ipms"] = domain.Tenant{ID: "ipms", Slug: "ipms", Name: "IPMS"}
	_ = store.UpsertTenantMember(context.Background(), "ipms", "u-ipms", "developer")

	// Seed a private model, skill, team, run, and internal object in default tenant.
	store.Models["m-def-priv"] = domain.ModelConfig{
		ID: "m-def-priv", Name: "Default Private", ModelID: "priv-1", BaseURL: "https://priv.example/v1",
		TenantID: "default", IsShared: false, IsDefault: true,
	}
	store.Skills["sk-def-priv"] = domain.Skill{ID: "sk-def-priv", TenantID: "default", Name: "DefPriv", Slug: "def-priv", Content: "secret"}
	store.Teams["team-def"] = domain.AgentTeam{ID: "team-def", Atespace: "default", Name: "DefTeam", LeaderTask: "def-leader"}
	store.Runs["run-def-1"] = &domain.AgentRun{ID: "run-def-1", Atespace: "default", TaskName: "def-task", Status: "completed", Content: "secret result"}
	_ = obj.PutObject(context.Background(), "_session_snapshots/default/t/s.tar.gz", "application/gzip", []byte("snap"))
	_ = obj.PutObject(context.Background(), "_skill_bundles/skb-1.tar.gz", "application/gzip", []byte("skill"))
	_ = obj.PutObject(context.Background(), "default/def-task/report.txt", "text/plain", []byte("secret"))

	ipmsDev := memberCtx("u-ipms", "ipms-dev", "ipms")
	adminIPMS := adminCtx("ipms")

	// 1. CallSubAgent from ipms targeting default's team_id must be rejected.
	if _, err := svc.CallSubAgent(adminIPMS, domain.CollabCallRequest{
		Atespace: "ipms", TeamID: "team-def", CallerTask: "ipms-bot", TaskName: "def-task", Prompt: "hi",
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on cross-tenant team_id in CallSubAgent, got %v", err)
	}

	// 3. ProbeCollabRun and GetRun with active tenant ipms must reject default tenant run.
	if _, err := svc.ProbeCollabRun(adminIPMS, "run-def-1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on cross-tenant ProbeCollabRun, got %v", err)
	}
	if _, err := svc.GetRun(adminIPMS, "run-def-1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on cross-tenant GetRun with active tenant ipms, got %v", err)
	}

	// 4. Standalone team board ("global") is strictly partitioned per tenant.
	if _, err := svc.PostTeamBoard(adminCtx("default"), "global", domain.TeamBoardMessage{Content: "default secret"}); err != nil {
		t.Fatalf("post default board: %v", err)
	}
	if msgs := svc.GetTeamBoard(ipmsDev, "global", 20); len(msgs) != 0 {
		t.Fatalf("ipms saw default tenant standalone board messages: %+v", msgs)
	}

	// 5. Internal object keys (_session_snapshots, _skill_bundles) and cross-tenant artifacts are blocked.
	for _, k := range []string{"_session_snapshots/default/t/s.tar.gz", "_skill_bundles/skb-1.tar.gz"} {
		if _, _, err := svc.DownloadArtifact(adminCtx("default"), k); err == nil {
			t.Fatalf("expected internal object key %q to be rejected", k)
		}
	}
	if _, _, err := svc.DownloadArtifact(adminIPMS, "default/def-task/report.txt"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden downloading default artifact from active tenant ipms, got %v", err)
	}

	// 6. Control-plane HMAC signatures must not be forgeable with BridgeToken alone.
	bridgeTok := svc.Config().BridgeToken
	forge := func(purpose, msg string) string {
		mac := hmac.New(sha256.New, []byte(bridgeTok+"|"+purpose))
		_, _ = mac.Write([]byte(msg))
		return hex.EncodeToString(mac.Sum(nil))[:32]
	}
	if svc.VerifyGitProxySignature("sec-1", "git.example.com", forge("git-proxy", "sec-1|git.example.com")) {
		t.Fatal("GitProxySignature must not be forgeable from BridgeToken alone")
	}
	if svc.VerifyWorkspaceBundleSignature("wsb-1234", forge("ws-bundle", "wsb-1234")) {
		t.Fatal("WorkspaceBundleSignature must not be forgeable from BridgeToken alone")
	}
	if svc.VerifySkillBundleSignature("skb-1234", forge("skill-bundle", "skb-1234")) {
		t.Fatal("SkillBundleSignature must not be forgeable from BridgeToken alone")
	}

	// 7. InvokeTask must reject cross-tenant caller BEFORE mutating target tenant's session config.
	if _, err := svc.InvokeTask(ipmsDev, "default", "def-task", domain.InvokeRequest{
		SessionID: "victim-sess", Message: "probe", WorkspaceName: "ws-x",
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on cross-tenant InvokeTask, got %v", err)
	}
	if sc, _ := store.GetSessionConfig(context.Background(), "default", "def-task", "victim-sess"); sc != nil && strings.TrimSpace(sc.WorkspaceName) != "" {
		t.Fatalf("unauthorized cross-tenant InvokeTask mutated session config: %+v", sc)
	}
}

func TestLegacyEmptyTenantResourcesDoNotLeakToOtherTenants(t *testing.T) {
	svc, store, _ := newMemoryTestSvc()
	store.Tenants["ipms"] = domain.Tenant{ID: "ipms", Slug: "ipms", Name: "IPMS"}
	store.Models["m-legacy"] = domain.ModelConfig{
		ID: "m-legacy", Name: "Legacy Unshared", ModelID: "leg-1", BaseURL: "https://api.example/v1",
		TenantID: "", IsShared: false, OwnerID: "u-admin",
	}
	store.Templates["tpl-legacy"] = domain.AgentTemplate{
		ID: "tpl-legacy", Name: "Legacy Template", BaseRunner: "builtin-react",
		TenantID: "", IsShared: false,
	}

	adminIPMS := adminCtx("ipms")
	for _, m := range svc.ListModelConfigs(adminIPMS) {
		if m.ID == "m-legacy" {
			t.Fatalf("legacy unshared model leaked into ipms tenant: %+v", m)
		}
	}
	for _, tpl := range svc.ListTemplates(adminIPMS) {
		if tpl.ID == "tpl-legacy" {
			t.Fatalf("legacy unshared template leaked into ipms tenant: %+v", tpl)
		}
	}
}

func TestAuditLogListRespectsActiveTenantForAdmin(t *testing.T) {
	svc, store, _ := newMemoryTestSvc()
	store.Tenants["ipms"] = domain.Tenant{ID: "ipms", Slug: "ipms", Name: "IPMS"}
	_ = store.CreateAuditLog(context.Background(), domain.AuditLog{ID: "a-def", TenantID: "default", Action: "agent.create"})
	_ = store.CreateAuditLog(context.Background(), domain.AuditLog{ID: "a-ipms", TenantID: "ipms", Action: "agent.create"})

	logs, err := svc.ListAuditLogs(adminCtx("ipms"), domain.AuditLogFilter{Limit: 50})
	if err != nil {
		t.Fatalf("ListAuditLogs err: %v", err)
	}
	if len(logs) != 1 || logs[0].ID != "a-ipms" {
		t.Fatalf("expected only ipms audit logs when admin active tenant is ipms, got %+v", logs)
	}
	_ = service.SessionTTL
}
