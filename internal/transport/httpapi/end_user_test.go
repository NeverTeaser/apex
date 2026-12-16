package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
)

func TestOpenAPIEndpointAndEndUserHeaderValidation(t *testing.T) {
	srv := NewServer(service.NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, nil, nil, ""), nil, nil)
	h := srv.Handler()
	do := func(method, url, body string, hdrs map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := do(http.MethodGet, "/rpc/v1/openapi.json", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("openapi.json: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, want := range []string{`"3.1.0"`, `/rpc/v1/agent.invoke`, `/rpc/v1/run.lifecycle`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("openapi missing %q", want)
		}
	}
	if r := do(http.MethodPost, "/rpc/v1/system.info", "{}", map[string]string{"X-End-User-Id": "bad user with spaces!"}); r.Code != http.StatusBadRequest {
		t.Fatalf("want 400 got %d", r.Code)
	}
	if r := do(http.MethodPost, "/rpc/v1/system.info", "{}", map[string]string{"X-End-User-Id": "user_42@corp.com"}); r.Code != http.StatusOK || r.Header().Get("X-End-User-Id") != "user_42@corp.com" {
		t.Fatalf("want 200 echo got %d %q", r.Code, r.Header().Get("X-End-User-Id"))
	}
	if r := do(http.MethodPost, "/rpc/v1/run.list", `{"end_user_id":"bob"}`, map[string]string{"X-End-User-Id": "alice"}); r.Code != http.StatusForbidden {
		t.Fatalf("want 403 conflict got %d", r.Code)
	}
	reg := newRPCRegistry(srv)
	if !reg.isInvokeMethod("/rpc/v1/session.create") || !reg.isInvokeMethod("/rpc/v1/session.delete") || !reg.isInvokeMethod("/rpc/v1/session.clearMessages") {
		t.Fatalf("invoke RPC check failed")
	}
	if _, err := domain.NormalizeEndUserID(strings.Repeat("x", 129)); err == nil {
		t.Fatalf("expected >128 char rejected")
	}
	if r := do(http.MethodGet, "/rpc/v1/openapi.json?lang=zh", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "Apex Action JSON-RPC v1 接口文档") {
		t.Fatalf("zh openapi failed: %d", r.Code)
	}
	if r := do(http.MethodGet, "/rpc/v1/docs", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "Scalar.createApiReference") {
		t.Fatalf("docs HTML failed: %d", r.Code)
	}
	if r := do(http.MethodGet, "/rpc/v1/docs/scalar.js", "", map[string]string{"Accept-Encoding": "gzip"}); r.Code != http.StatusOK || r.Header().Get("Content-Encoding") != "gzip" || r.Body.Len() < 100000 {
		t.Fatalf("gzip scalar failed: %d", r.Code)
	}
	if r := do(http.MethodGet, "/rpc/v1/docs/scalar.js", "", nil); r.Code != http.StatusOK || r.Header().Get("Content-Encoding") != "" || !strings.Contains(r.Body.String(), "createApiReference") {
		t.Fatalf("plain scalar failed: %d", r.Code)
	}
}
