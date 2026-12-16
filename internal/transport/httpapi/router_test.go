package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/service"
)

func TestRouterRoutingAndPrefix(t *testing.T) {
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, service.NewSessionHub(), nil, "# Spec")
	webFS := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>AX Agent Hub</title>")}, "assets/app.js": {Data: []byte("console.log('ok');")}}
	h := NewServer(svc, webFS, nil).Handler()
	do := func(m, p, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(m, p, strings.NewReader(body)))
		return rec
	}
	for _, p := range []string{"/healthz", "/platform/healthz", "/readyz", "/platform/readyz"} {
		if r := do(http.MethodGet, p, ""); r.Code != 200 {
			t.Fatalf("GET %s = %d", p, r.Code)
		}
	}
	haSvc := service.NewHubService(config.Config{DefaultAtespace: "default", HAMode: "postgres"}, nil, nil, nil, service.NewSessionHub(), nil, "# Spec")
	haH := NewServer(haSvc, webFS, nil).Handler()
	haRec := httptest.NewRecorder()
	haH.ServeHTTP(haRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if haRec.Code != http.StatusServiceUnavailable || !strings.Contains(haRec.Body.String(), `"not_ready"`) {
		t.Fatalf("expected 503 not_ready when HA_MODE=postgres without active bus, got %d %s", haRec.Code, haRec.Body.String())
	}
	for _, tc := range []struct {
		in  string
		loc string
	}{
		{"/", "/platform/"},
		{"/?view=sdk", "/platform/?view=sdk"},
		{"/platform", "/platform/"},
		{"/platform?view=sdk", "/platform/?view=sdk"},
	} {
		if r := do(http.MethodGet, tc.in, ""); r.Code != http.StatusFound || r.Header().Get("Location") != tc.loc {
			t.Fatalf("GET %s redirect = %d loc=%q, want 302 %q", tc.in, r.Code, r.Header().Get("Location"), tc.loc)
		}
	}
	for _, p := range []string{"/platform/", "/platform/agents"} {
		if r := do(http.MethodGet, p, ""); r.Code != 200 || !strings.Contains(r.Body.String(), "AX Agent Hub") {
			t.Fatalf("GET %s SPA = %d %q", p, r.Code, r.Body.String())
		}
	}
	if r := do(http.MethodPost, "/platform/rpc/v1/does-not-exist", "{}"); r.Code != 404 || !strings.Contains(r.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("unknown RPC POST = %d ct=%s", r.Code, r.Header().Get("Content-Type"))
	}
	if r := do(http.MethodPost, "/platform/rpc/v1/agent.create", "{}"); r.Code != 400 {
		t.Fatalf("empty CreateTask = %d body=%s", r.Code, r.Body.String())
	}
	if r := do(http.MethodPost, "/platform/rpc/v1/session.messages", `{"task":"my-agent"}`); r.Code != 200 || !strings.Contains(r.Body.String(), `"messages"`) {
		t.Fatalf("messages = %d body=%s", r.Code, r.Body.String())
	}
}
