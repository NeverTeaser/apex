package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestTenantQuotaEndpointsAndHTTPRateLimit(t *testing.T) {
	meta := testutil.NewMemMeta()
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(meta)
	meta.AddKey("kak_admin_quota_key_0123456789", domain.APIKey{ID: "k-adm", UserID: "u-adm", Scopes: []string{"*"}})
	_ = meta.CreateUser(t.Context(), domain.User{ID: "u-adm", Username: "admin", Role: "admin"})

	h := NewServer(svc, nil, nil).Handler()
	reqWithKey := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer kak_admin_quota_key_0123456789")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	// Set RPM limit to 2 on default tenant.
	rr := reqWithKey(http.MethodPost, "/rpc/v1/tenant.upsertQuota", domain.TenantQuota{TenantID: "default", RPMLimit: 2, MaxConcurrentRuns: 5})
	if rr.Code != http.StatusOK {
		t.Fatalf("tenant.upsertQuota expected 200, got %d: %s", rr.Code, rr.Body.String())
	}

	// 1st & 2nd requests succeed with X-RateLimit headers.
	for i := range 2 {
		r := reqWithKey(http.MethodPost, "/rpc/v1/tenant.getQuota", map[string]any{"id": "default"})
		if r.Code != http.StatusOK {
			t.Fatalf("tenant.getQuota %d expected 200, got %d: %s", i, r.Code, r.Body.String())
		}
		if r.Header().Get("X-RateLimit-Limit") != "2" {
			t.Fatalf("expected X-RateLimit-Limit=2, got %q", r.Header().Get("X-RateLimit-Limit"))
		}
	}

	// 3rd request hits 429 with Retry-After.
	r3 := reqWithKey(http.MethodPost, "/rpc/v1/tenant.getQuota", map[string]any{"id": "default"})
	if r3.Code != http.StatusTooManyRequests {
		t.Fatalf("3rd request expected 429, got %d: %s", r3.Code, r3.Body.String())
	}
	if r3.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429 response")
	}
}
