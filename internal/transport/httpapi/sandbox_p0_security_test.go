package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestP0_1_ScopedBridgeTokenBlocksCrossTenantAndEndpointAbuse(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	meta.Tenants["tenant-a"] = domain.Tenant{ID: "tenant-a", Slug: "tenant-a"}
	meta.Tenants["tenant-b"] = domain.Tenant{ID: "tenant-b", Slug: "tenant-b"}
	obj := testutil.NewMemObj()
	_ = obj.PutObject(ctx, "tenant-b/agent-b/secret.txt", "text/plain", []byte("tenant-b-secret"))
	_ = obj.PutObject(ctx, "tenant-a/_sandbox/deadbeef/exec-1/out.txt", "text/plain", []byte("sandbox-out"))
	_ = obj.PutObject(ctx, "tenant-a/_uploads/inputs/att-1.txt", "text/plain", []byte("upload-secret"))
	_ = obj.PutObject(ctx, "tenant-a/agent-a/result.txt", "text/plain", []byte("agent-a-art"))

	hub := service.NewSessionHub()
	svc := service.NewHubService(config.Config{
		DefaultAtespace: "tenant-a",
		BridgeToken:     "super-secret-global-bridge-token",
	}, testutil.NewMemAX(), nil, obj, hub, nil, "").WithMetadataStore(meta)
	srv := NewServer(svc, nil, nil).Handler()

	sbTokA1 := svc.ScopedSandboxBridgeToken("tenant-a", "sbx-a1")
	if sbTokA1 == "" || strings.Contains(sbTokA1, "super-secret-global-bridge-token") {
		t.Fatalf("scoped sandbox token must not expose raw global token: %q", sbTokA1)
	}
	mcpTok := svc.ScopedMCPBridgeToken("tenant-a", "mcp-1")

	doReq := func(method, target, tok string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewReader(body))
		if tok != "" {
			req.Header.Set("X-Bridge-Token", tok)
		}
		rr := httptest.NewRecorder()
		srv.ServeHTTP(rr, req)
		return rr
	}

	// 1. Bridge stream hijacking blocked for other tasks and tenants.
	if rr := doReq(http.MethodGet, "/internal/bridge/stream?atespace=tenant-b&task=sbx-b1", sbTokA1, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 cross-tenant stream hijack, got %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodGet, "/internal/bridge/stream?atespace=tenant-a&task=sbx-a2", sbTokA1, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 same-tenant other-task stream hijack, got %d %s", rr.Code, rr.Body.String())
	}

	// 2. Spoofed bridge events blocked, own task event accepted.
	spoofEv, _ := json.Marshal(protocol.BridgeEvent{Atespace: "tenant-b", Task: "sbx-b1", Type: protocol.EventStatus})
	if rr := doReq(http.MethodPost, "/internal/bridge/events", sbTokA1, spoofEv); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 spoofed event, got %d", rr.Code)
	}
	ownEv, _ := json.Marshal(protocol.BridgeEvent{Atespace: "tenant-a", Task: "sbx-a1", Type: protocol.EventStatus})
	if rr := doReq(http.MethodPost, "/internal/bridge/events", sbTokA1, ownEv); rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for own scoped event, got %d %s", rr.Code, rr.Body.String())
	}

	// 3. Cross-tenant, _sandbox, _uploads, and other-agent artifact downloads blocked for unbound standalone sandbox.
	for _, key := range []string{
		"tenant-b/agent-b/secret.txt",
		"tenant-a/_sandbox/deadbeef/exec-1/out.txt",
		"tenant-a/_uploads/inputs/att-1.txt",
		"tenant-a/agent-a/result.txt",
	} {
		rr := doReq(http.MethodGet, "/internal/bridge/artifact?key="+url.QueryEscape(key), sbTokA1, nil)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("expected 403 downloading %q with standalone sandbox token, got %d %s", key, rr.Code, rr.Body.String())
		}
	}

	// 4. Artifact upload requires signed prefix for _sandbox and forbids other tenants/agents.
	if rr := doReq(http.MethodPost, "/internal/bridge/artifacts?atespace=tenant-b&task=agent-b&filename=pwn.txt", sbTokA1, []byte("x")); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 cross-tenant artifact upload, got %d", rr.Code)
	}
	if rr := doReq(http.MethodPost, "/internal/bridge/artifacts?atespace=tenant-a&task=_sandbox&req_id=exec-1&filename=deadbeef/exec-1/out.txt&emit=0", sbTokA1, []byte("unsigned")); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 unsigned _sandbox artifact upload, got %d", rr.Code)
	}
	exp, sig := svc.SignSandboxArtifactUpload("tenant-a", "_sandbox", "exec-1", "deadbeef/exec-1", 5*time.Minute)
	validURL := "/internal/bridge/artifacts?atespace=tenant-a&task=_sandbox&req_id=exec-1&filename=deadbeef/exec-1/out.txt&emit=0&exp=" + url.QueryEscape(exp) + "&sig=" + url.QueryEscape(sig)
	if rr := doReq(http.MethodPost, validURL, sbTokA1, []byte("signed-ok")); rr.Code != http.StatusOK {
		t.Fatalf("expected 200 signed _sandbox artifact upload, got %d %s", rr.Code, rr.Body.String())
	}
	tamperedURL := "/internal/bridge/artifacts?atespace=tenant-a&task=_sandbox&req_id=exec-1&filename=otherhash/exec-1/out.txt&emit=0&exp=" + url.QueryEscape(exp) + "&sig=" + url.QueryEscape(sig)
	if rr := doReq(http.MethodPost, tamperedURL, sbTokA1, []byte("tampered")); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 tampered prefix _sandbox artifact upload, got %d", rr.Code)
	}

	// 5. Standalone sandbox token cannot call agent-only internal endpoints (MCP proxy, memory bodies, collab, swarm).
	for _, ep := range [][2]string{
		{http.MethodPost, "/internal/bridge/memory-bodies"},
		{http.MethodGet, "/internal/bridge/mcp/mcp-1"},
		{http.MethodGet, "/internal/collab/agents"},
		{http.MethodGet, "/internal/swarm/status"},
	} {
		rr := doReq(ep[0], ep[1], sbTokA1, []byte(`[]`))
		if rr.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for sandbox token on %s %s, got %d", ep[0], ep[1], rr.Code)
		}
	}

	// 6. MCP-scoped token cannot access non-MCP bridge routes or a different MCP server ID.
	if rr := doReq(http.MethodGet, "/internal/bridge/stream?atespace=tenant-a&task=mcp-1", mcpTok, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for MCP token on stream, got %d", rr.Code)
	}
	if rr := doReq(http.MethodGet, "/internal/bridge/mcp/mcp-2", mcpTok, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for MCP token on wrong mcp id, got %d", rr.Code)
	}
}
