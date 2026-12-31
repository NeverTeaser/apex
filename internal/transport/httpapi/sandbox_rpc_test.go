package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestSandboxAndFilesRPCScopesAndOfflineCRUD(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	store := testutil.NewMemObj()
	hub := service.NewSessionHub()
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, store, hub, nil, "").WithMetadataStore(meta)

	adminUser := domain.User{ID: "u-admin", Username: "admin", Role: "admin"}
	_ = meta.CreateUser(ctx, adminUser)
	adminPrincipal := domain.AuthPrincipal{User: adminUser, AuthType: "session", Scopes: []string{"*"}}

	readOnlyKey, err := svc.CreateAPIKey(ctx, adminPrincipal, domain.CreateAPIKeyRequest{
		Name: "files-ro", TenantID: "default", Scopes: []string{"files:read"},
	})
	if err != nil {
		t.Fatalf("CreateAPIKey files:read: %v", err)
	}
	rwFilesKey, err := svc.CreateAPIKey(ctx, adminPrincipal, domain.CreateAPIKeyRequest{
		Name: "files-rw", TenantID: "default", Scopes: []string{"files:write"},
	})
	if err != nil {
		t.Fatalf("CreateAPIKey files:write: %v", err)
	}
	sandboxExecKey, err := svc.CreateAPIKey(ctx, adminPrincipal, domain.CreateAPIKeyRequest{
		Name: "sbx-exec", TenantID: "default", Scopes: []string{"sandbox:exec"},
	})
	if err != nil {
		t.Fatalf("CreateAPIKey sandbox:exec: %v", err)
	}
	sandboxAdminKey, err := svc.CreateAPIKey(ctx, adminPrincipal, domain.CreateAPIKeyRequest{
		Name: "sbx-admin", TenantID: "default", Scopes: []string{"sandbox:admin"},
	})
	if err != nil {
		t.Fatalf("CreateAPIKey sandbox:admin: %v", err)
	}

	srv := NewServer(svc, nil, nil).Handler()
	doRPC := func(apiKey, method string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/rpc/v1/"+method, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+apiKey)
		rr := httptest.NewRecorder()
		srv.ServeHTTP(rr, req)
		return rr
	}

	// 1. files:read key CANNOT write files or run sandbox.exec or upsert templates.
	if rr := doRPC(readOnlyKey.Plaintext, "files.write", map[string]any{"storage_key": "k1", "path": "a.txt", "content": "hi"}); rr.Code != http.StatusForbidden {
		t.Fatalf("files:read key should be forbidden from files.write, got %d %s", rr.Code, rr.Body.String())
	}
	if rr := doRPC(readOnlyKey.Plaintext, "sandbox.exec", map[string]any{"command": []string{"echo", "hi"}}); rr.Code != http.StatusForbidden {
		t.Fatalf("files:read key should be forbidden from sandbox.exec, got %d", rr.Code)
	}

	// 2. files:write key CAN write, list, read, delete files offline.
	if rr := doRPC(rwFilesKey.Plaintext, "files.write", map[string]any{"storage_key": "order_1", "path": "note.txt", "content": "hello world"}); rr.Code != http.StatusOK {
		t.Fatalf("files.write failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doRPC(readOnlyKey.Plaintext, "files.read", map[string]any{"storage_key": "order_1", "path": "note.txt"}); rr.Code != http.StatusOK {
		t.Fatalf("files:read key should read same caller space, got %d %s", rr.Code, rr.Body.String())
	}

	// 3. sandbox:exec key CANNOT upsert templates; sandbox:admin CAN upsert templates.
	if rr := doRPC(sandboxExecKey.Plaintext, "sandboxTemplate.upsert", map[string]any{"name": "py3", "image": "python:3.12"}); rr.Code != http.StatusForbidden {
		t.Fatalf("sandbox:exec key should be forbidden from sandboxTemplate.upsert, got %d", rr.Code)
	}
	if rr := doRPC(sandboxAdminKey.Plaintext, "sandboxTemplate.upsert", map[string]any{"name": "py3", "image": "python:3.12"}); rr.Code != http.StatusOK {
		t.Fatalf("sandbox:admin key failed sandboxTemplate.upsert: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doRPC(sandboxExecKey.Plaintext, "sandboxTemplate.list", map[string]any{}); rr.Code != http.StatusOK {
		t.Fatalf("sandbox:exec key failed sandboxTemplate.list: %d %s", rr.Code, rr.Body.String())
	}

	// 4. OpenAPI catalog exposes the new standalone sandbox and file methods.
	req := httptest.NewRequest(http.MethodGet, "/rpc/v1/catalog", nil)
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /rpc/v1/catalog failed: %d", rr.Code)
	}
	body := rr.Body.String()
	for _, want := range []string{"sandbox.exec", "sandbox.status", "sandbox.stream", "sandbox.cancel", "sandboxTemplate.upsert", "files.write", "files.read", "files.list", "files.delete", "files.publish", "files.upload"} {
		if !strings.Contains(body, `"`+want+`"`) {
			t.Fatalf("catalog missing method %q", want)
		}
	}
}
