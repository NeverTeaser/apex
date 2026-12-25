package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestPhase0APIP0AndOpenAPIGuarantees(t *testing.T) {
	ax, meta, hub := testutil.NewMemAX(), testutil.NewMemMeta(), service.NewSessionHub()
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, hub, nil, "# Spec").WithMetadataStore(meta)
	ctx := t.Context()

	_ = meta.CreateUser(ctx, domain.User{ID: "u-admin", Username: "admin", Role: "admin"})
	meta.Tenants["limited"] = domain.Tenant{ID: "limited", Slug: "limited", Name: "Limited"}
	_ = meta.UpsertTenantQuota(ctx, domain.TenantQuota{TenantID: "limited", RPMLimit: 1})
	meta.AddKey("kak_admin_phase0_key_0123456789", domain.APIKey{ID: "k-adm", UserID: "u-admin", Scopes: []string{"*"}, AllowedAgents: []string{"*"}})
	_, _ = ax.CreateTask(ctx, map[string]any{"metadata": map[string]any{"name": "bot", "atespace": "default"}})

	sess, unreg := hub.RegisterBridge("default", "bot", "builtin-react")
	defer unreg()
	go func() {
		for dm := range sess.Downlink {
			svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: "bot", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventDelta, Content: "hello"})
			svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: "bot", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventDone, Meta: map[string]any{"step_summary": "直接回答 · 0.1s"}, Timestamp: time.Now().UTC()})
		}
	}()

	h := NewServer(svc, nil, nil).Handler()

	// 1. Body-specified tenant cannot bypass per-tenant rate limit.
	callLimited := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/rpc/v1/agent.list", strings.NewReader(`{"tenant":"limited"}`))
		req.Header.Set("Authorization", "Bearer kak_admin_phase0_key_0123456789")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}
	if rr := callLimited(); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"request_id"`) {
		t.Fatalf("first call expected 200 with request_id, got %d %s", rr.Code, rr.Body.String())
	}
	if rr := callLimited(); rr.Code != http.StatusTooManyRequests || !strings.Contains(rr.Body.String(), `"code":"rate_limited"`) {
		t.Fatalf("second body-tenant call expected 429 rate_limited, got %d %s", rr.Code, rr.Body.String())
	}

	// 2. Oversized RPC body returns 413 payload_too_large.
	bigBody := bytes.Repeat([]byte("a"), 8*1024*1024+16)
	reqBig := httptest.NewRequest(http.MethodPost, "/rpc/v1/agent.list", bytes.NewReader(bigBody))
	reqBig.Header.Set("Authorization", "Bearer kak_admin_phase0_key_0123456789")
	rrBig := httptest.NewRecorder()
	h.ServeHTTP(rrBig, reqBig)
	if rrBig.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rrBig.Body.String(), `"code":"payload_too_large"`) {
		t.Fatalf("expected 413 payload_too_large, got %d %s", rrBig.Code, rrBig.Body.String())
	}

	// 3. OpenAI invalid request returns standard OpenAI error envelope.
	reqBadOAI := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"messages":[]}`))
	reqBadOAI.Header.Set("Authorization", "Bearer kak_admin_phase0_key_0123456789")
	rrBadOAI := httptest.NewRecorder()
	h.ServeHTTP(rrBadOAI, reqBadOAI)
	if rrBadOAI.Code != http.StatusBadRequest || !strings.Contains(rrBadOAI.Body.String(), `"type":"invalid_request_error"`) || !strings.Contains(rrBadOAI.Body.String(), `"code":"missing_model"`) {
		t.Fatalf("expected OpenAI error envelope, got %d %s", rrBadOAI.Code, rrBadOAI.Body.String())
	}

	// 4. OpenAI streaming with stream_options.include_usage emits final usage chunk before [DONE].
	reqStream := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"task:bot","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`))
	reqStream.Header.Set("Authorization", "Bearer kak_admin_phase0_key_0123456789")
	rrStream := httptest.NewRecorder()
	h.ServeHTTP(rrStream, reqStream)
	if rrStream.Code != http.StatusOK || !strings.Contains(rrStream.Body.String(), `"prompt_tokens"`) || !strings.Contains(rrStream.Body.String(), `"step_summary"`) {
		t.Fatalf("expected streaming usage chunk with step_summary, got %d %s", rrStream.Code, rrStream.Body.String())
	}

	// 5. A2A stream response propagates phase, summary, duration_ms, and step_summary.
	exitZero := 0
	resp, term := service.A2AEventToStreamResponse("http://example.test", "run-1", "ctx-1", protocol.BridgeEvent{
		Type: protocol.EventToolResult, Tool: "run_shell", ExitCode: &exitZero,
		Phase: "tool_result", Summary: "命令完成", DurationMs: 420,
	})
	if term || resp == nil || resp.StatusUpdate == nil || resp.StatusUpdate.Metadata["phase"] != "tool_result" || resp.StatusUpdate.Metadata["summary"] != "命令完成" {
		t.Fatalf("unexpected A2A tool_result frame: %+v", resp)
	}
	doneResp, doneTerm := service.A2AEventToStreamResponse("http://example.test", "run-1", "ctx-1", protocol.BridgeEvent{
		Type: protocol.EventDone, Phase: "done", Summary: "执行完成", Meta: map[string]any{"step_summary": "1 步 · 0.4s"},
	})
	if !doneTerm || doneResp == nil || doneResp.StatusUpdate == nil || doneResp.StatusUpdate.Metadata["step_summary"] != "1 步 · 0.4s" {
		t.Fatalf("unexpected A2A done frame: %+v", doneResp)
	}

	// 6. OpenAPI marks public operations with security: [] and sets x-apex-scope.
	rrOA := httptest.NewRecorder()
	h.ServeHTTP(rrOA, httptest.NewRequest(http.MethodGet, "/rpc/v1/openapi.json?lang=en", nil))
	var oa map[string]any
	if err := json.Unmarshal(rrOA.Body.Bytes(), &oa); err != nil {
		t.Fatalf("unmarshal openapi: %v", err)
	}
	paths, _ := oa["paths"].(map[string]any)
	authLogin, _ := paths["/rpc/v1/auth.login"].(map[string]any)["post"].(map[string]any)
	sec, hasSec := authLogin["security"].([]any)
	if !hasSec || len(sec) != 0 || authLogin["x-apex-scope"] != "public" {
		t.Fatalf("expected auth.login public security=[], got %+v", authLogin)
	}
}

func TestBridgeSnapshotAndMountEndpointsRequireSignedURLs(t *testing.T) {
	ax, meta, store, hub := testutil.NewMemAX(), testutil.NewMemMeta(), testutil.NewMemObj(), service.NewSessionHub()
	svc := service.NewHubService(config.Config{
		DefaultAtespace: "default", BridgeToken: "bridge-tok", MinIOSecretKey: "cp-minio-secret",
		PlatformHost: "ax-platform.local", PlatformPort: 8080,
	}, ax, nil, store, hub, nil, "# Spec").WithMetadataStore(meta)
	h := NewServer(svc, nil, nil).Handler()

	// 1. Unsigned PUT/GET snapshot requests must be rejected with 403 even with valid X-Bridge-Token.
	reqUnsignPut := httptest.NewRequest(http.MethodPut, "/internal/bridge/session-snapshot?atespace=tenant-b&task=bot&session_id=s1", strings.NewReader("payload"))
	reqUnsignPut.Header.Set("X-Bridge-Token", "bridge-tok")
	rrPut := httptest.NewRecorder()
	h.ServeHTTP(rrPut, reqUnsignPut)
	if rrPut.Code != http.StatusForbidden {
		t.Fatalf("expected unsigned snapshot PUT to return 403, got %d %s", rrPut.Code, rrPut.Body.String())
	}

	reqUnsignMount := httptest.NewRequest(http.MethodGet, "/internal/bridge/mount-archive?atespace=tenant-b&workspace=ws&mount=data", nil)
	reqUnsignMount.Header.Set("X-Bridge-Token", "bridge-tok")
	rrMnt := httptest.NewRecorder()
	h.ServeHTTP(rrMnt, reqUnsignMount)
	if rrMnt.Code != http.StatusForbidden {
		t.Fatalf("expected unsigned mount-archive GET to return 403, got %d %s", rrMnt.Code, rrMnt.Body.String())
	}

	// 2. Signed PUT + signed GET succeed, while reusing PUT signature for GET fails with 403.
	signedPut := strings.TrimPrefix(svc.SignedSessionSnapshotURL("put", "default", "bot", "s1", 5*time.Minute), "http://ax-platform.local:8080")
	reqOKPut := httptest.NewRequest(http.MethodPut, signedPut, strings.NewReader("gzip-bytes"))
	reqOKPut.Header.Set("X-Bridge-Token", "bridge-tok")
	rrOKPut := httptest.NewRecorder()
	h.ServeHTTP(rrOKPut, reqOKPut)
	if rrOKPut.Code != http.StatusOK {
		t.Fatalf("expected signed snapshot PUT to return 200, got %d %s", rrOKPut.Code, rrOKPut.Body.String())
	}

	reqReuse := httptest.NewRequest(http.MethodGet, signedPut, nil)
	reqReuse.Header.Set("X-Bridge-Token", "bridge-tok")
	rrReuse := httptest.NewRecorder()
	h.ServeHTTP(rrReuse, reqReuse)
	if rrReuse.Code != http.StatusForbidden {
		t.Fatalf("expected PUT signature reused on GET to return 403, got %d", rrReuse.Code)
	}

	signedGet := strings.TrimPrefix(svc.SignedSessionSnapshotURL("get", "default", "bot", "s1", 5*time.Minute), "http://ax-platform.local:8080")
	reqOKGet := httptest.NewRequest(http.MethodGet, signedGet, nil)
	reqOKGet.Header.Set("X-Bridge-Token", "bridge-tok")
	rrOKGet := httptest.NewRecorder()
	h.ServeHTTP(rrOKGet, reqOKGet)
	if rrOKGet.Code != http.StatusOK || rrOKGet.Body.String() != "gzip-bytes" {
		t.Fatalf("expected signed snapshot GET to return 200 with payload, got %d %q", rrOKGet.Code, rrOKGet.Body.String())
	}
}
