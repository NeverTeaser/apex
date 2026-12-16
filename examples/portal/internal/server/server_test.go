package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"apex-portal-demo/internal/apexclient"
	"apex-portal-demo/internal/config"
)

func TestPortalIndependentUserAuthAndPrefix(t *testing.T) {
	var seenEU string
	apexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenEU = r.Header.Get("X-End-User-Id")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/rpc/v1/auth.me":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"scopes":["invoke"]}}`))
		case "/rpc/v1/agent.list":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"tasks":[{"metadata":{"name":"bot-1"},"bridge":{"online":true}}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apexSrv.Close()

	cfg := config.Config{ApexBaseURL: apexSrv.URL, ApexAPIKey: "kak_service", DefaultTenant: "default", BrandName: "Test Portal"}
	srv := New(cfg, apexclient.New(cfg.ApexBaseURL, cfg.ApexAPIKey, cfg.DefaultTenant), fstest.MapFS{"index.html": {Data: []byte("<html>ok</html>")}}, nil)
	h := srv.Handler()

	// Unauthenticated request to assistants must fail with 401.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/portal/api/portal/assistants", nil))
	if w.Code != 401 {
		t.Fatalf("expected 401 without portal login, got %d", w.Code)
	}

	// Redirect /portal -> /portal/.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/portal", nil))
	if w.Code != 302 || w.Header().Get("Location") != "/portal/" {
		t.Fatalf("expected 302 to /portal/, got %d %q", w.Code, w.Header().Get("Location"))
	}

	// Independent portal login sets portal_end_user cookie without touching Apex auth.login.
	body, _ := json.Marshal(map[string]string{"username": "zhangsan", "display_name": "张三"})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/portal/api/portal/auth/login", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("portal login failed: %d %s", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != portalUserCookie {
		t.Fatalf("expected %s cookie, got %+v", portalUserCookie, cookies)
	}

	// Subsequent call forwards X-End-User-Id=zhangsan to Apex with service API key.
	req := httptest.NewRequest("GET", "/portal/api/portal/assistants", nil)
	req.AddCookie(cookies[0])
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || seenEU != "zhangsan" {
		t.Fatalf("expected 200 and X-End-User-Id=zhangsan, got %d eu=%q body=%s", w.Code, seenEU, w.Body.String())
	}
}
