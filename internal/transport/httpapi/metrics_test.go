package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestMetricsEndpointAndTokenAuth(t *testing.T) {
	// Disabled returns 404.
	svcDisabled := service.NewHubService(config.Config{DefaultAtespace: "default", MetricsEnabled: false}, testutil.NewMemAX(), nil, nil, service.NewSessionHub(), nil, "")
	rr := httptest.NewRecorder()
	NewServer(svcDisabled, nil, nil).Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when disabled, got %d", rr.Code)
	}

	// Enabled with bearer token.
	svcTok := service.NewHubService(config.Config{DefaultAtespace: "default", MetricsEnabled: true, MetricsToken: "prom-secret"}, testutil.NewMemAX(), nil, nil, service.NewSessionHub(), nil, "")
	h := NewServer(svcTok, nil, nil).Handler()

	rr1 := httptest.NewRecorder()
	h.ServeHTTP(rr1, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rr1.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rr1.Code)
	}

	reqOK := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqOK.Header.Set("Authorization", "Bearer prom-secret")
	rr2 := httptest.NewRecorder()
	h.ServeHTTP(rr2, reqOK)
	if rr2.Code != http.StatusOK || !strings.Contains(rr2.Body.String(), "apex_bridges_online") {
		t.Fatalf("expected 200 prometheus output, got %d: %s", rr2.Code, rr2.Body.String())
	}
}
