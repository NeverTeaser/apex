package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestHTTPAPIKeyAuditBoardAndArtifactTenantIsolation(t *testing.T) {
	store, ax, obj := testutil.NewMemMeta(), testutil.NewMemAX(), testutil.NewMemObj()
	store.Tenants["ipms"] = domain.Tenant{ID: "ipms", Slug: "ipms", Name: "IPMS"}
	svc := service.NewHubService(config.Config{
		DefaultAtespace: "default",
		BridgeToken:     "test-bridge-tok",
		AdminUsername:   "admin",
		AdminPassword:   "TestAdminPass123!",
	}, ax, nil, obj, service.NewSessionHub(), nil, "").WithMetadataStore(store)
	svc.EnsureDefaultAdmin(context.Background())

	ctx := context.Background()
	_ = store.CreateAPIKey(ctx, domain.APIKey{ID: "k-def", KeyHash: "h-def", UserID: "u-admin", TenantID: "default", Name: "Key-Default-Only"})
	_ = store.CreateAPIKey(ctx, domain.APIKey{ID: "k-ipms", KeyHash: "h-ipms", UserID: "u-admin", TenantID: "ipms", Name: "Key-IPMS-Only"})
	_ = store.CreateAuditLog(ctx, domain.AuditLog{ID: "aud-def", TenantID: "default", Action: "agent.create"})
	_ = store.CreateAuditLog(ctx, domain.AuditLog{ID: "aud-ipms", TenantID: "ipms", Action: "agent.create"})
	_ = obj.PutObject(ctx, "_skill_bundles/secret.tar.gz", "application/gzip", []byte("bundle"))
	_ = obj.PutObject(ctx, "default/task-a/report.txt", "text/plain", []byte("default-secret"))

	h := NewServer(svc, nil, nil).Handler()

	// 1. Login with real password and capture session cookie.
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "TestAdminPass123!"})
	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequest(http.MethodPost, "/rpc/v1/auth.login", bytes.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("auth.login failed: status=%d body=%s", loginRec.Code, loginRec.Body.String())
	}
	cookies := loginRec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie from auth.login")
	}

	callRPC := func(method, tenant string, payload any) (int, map[string]any) {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/rpc/v1/"+method, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if tenant != "" {
			req.Header.Set("X-Tenant-ID", tenant)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// 2. apiKey.list in ipms with default all=false returns ONLY ipms keys.
	code, resp := callRPC("apiKey.list", "ipms", map[string]any{"all": false})
	if code != http.StatusOK {
		t.Fatalf("apiKey.list ipms failed: %d %+v", code, resp)
	}
	data, _ := resp["data"].(map[string]any)
	keys, _ := data["api_keys"].([]any)
	if len(keys) != 1 || keys[0].(map[string]any)["id"] != "k-ipms" {
		t.Fatalf("expected only k-ipms when admin active tenant is ipms, got %+v", keys)
	}

	// 3. apiKey.list in ipms with explicit tenant_id=ipms & all=true still returns ONLY ipms keys.
	code, resp = callRPC("apiKey.list", "ipms", map[string]any{"all": true, "tenant_id": "ipms"})
	if code != http.StatusOK {
		t.Fatalf("apiKey.list ipms explicit failed: %d %+v", code, resp)
	}
	keys = resp["data"].(map[string]any)["api_keys"].([]any)
	if len(keys) != 1 || keys[0].(map[string]any)["id"] != "k-ipms" {
		t.Fatalf("expected only k-ipms with explicit tenant_id+all=true, got %+v", keys)
	}

	// 4. apiKey.list with all=true and no tenant_id returns platform-wide keys for platform admin.
	code, resp = callRPC("apiKey.list", "ipms", map[string]any{"all": true})
	if code != http.StatusOK {
		t.Fatalf("apiKey.list all failed: %d %+v", code, resp)
	}
	keys = resp["data"].(map[string]any)["api_keys"].([]any)
	if len(keys) != 2 {
		t.Fatalf("expected 2 platform-wide keys when all=true without tenant_id, got %+v", keys)
	}

	// 5. audit.list in ipms returns ONLY ipms audit logs.
	code, resp = callRPC("audit.list", "ipms", map[string]any{"limit": 50})
	if code != http.StatusOK {
		t.Fatalf("audit.list ipms failed: %d %+v", code, resp)
	}
	logs := resp["data"].(map[string]any)["audit_logs"].([]any)
	if len(logs) != 1 || logs[0].(map[string]any)["id"] != "aud-ipms" {
		t.Fatalf("expected only aud-ipms in ipms tenant, got %+v", logs)
	}

	// 6. Standalone team board ("global") is partitioned per tenant over HTTP.
	code, _ = callRPC("team.postBoard", "default", map[string]any{"team_id": "global", "content": "default-board-secret"})
	if code != http.StatusOK {
		t.Fatalf("team.postBoard default failed: %d", code)
	}
	code, resp = callRPC("team.listBoard", "ipms", map[string]any{"team_id": "global", "limit": 20})
	if code != http.StatusOK {
		t.Fatalf("team.listBoard ipms failed: %d", code)
	}
	msgs, _ := resp["data"].(map[string]any)["messages"].([]any)
	if len(msgs) != 0 {
		t.Fatalf("ipms saw default standalone board messages: %+v", msgs)
	}

	// 7. Artifact download blocks internal keys and cross-tenant artifacts.
	for _, tc := range []struct {
		key      string
		wantCode int
	}{
		{"_skill_bundles/secret.tar.gz", http.StatusBadRequest},
		{"default/task-a/report.txt", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, "/rpc/v1/files/artifacts/download?key="+tc.key, nil)
		req.Header.Set("X-Tenant-ID", "ipms")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.wantCode {
			t.Fatalf("download %q expected %d, got %d body=%s", tc.key, tc.wantCode, rec.Code, rec.Body.String())
		}
	}
}
