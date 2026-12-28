package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"mime"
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

func quietServer(svc *service.HubService) http.Handler {
	return NewServer(svc, nil, slog.New(slog.DiscardHandler)).Handler()
}

func TestProp_BUG04_HTTPStreamRunExactSuffix(t *testing.T) {
	testutil.Check(t, "BUG-04 HTTP SSE exact suffix", 204, 50,
		func(rng *rand.Rand) [2]int { n := 2 + rng.Intn(12); return [2]int{n, rng.Intn(n + 2)} }, nil,
		func(in [2]int) error {
			n, after, now := in[0], in[1], time.Now().UTC()
			evs := make([]domain.RunEventRecord, n)
			for i := 0; i < n-1; i++ {
				evs[i] = domain.RunEventRecord{Seq: i + 1, RunID: "r1", EventType: protocol.EventDelta, Event: protocol.BridgeEvent{ReqID: "r1", Type: protocol.EventDelta, Content: fmt.Sprintf("c%d", i+1)}, CreatedAt: now}
			}
			evs[n-1] = domain.RunEventRecord{Seq: n, RunID: "r1", EventType: protocol.EventDone, Event: protocol.BridgeEvent{ReqID: "r1", Type: protocol.EventDone}, CreatedAt: now}
			store := &streamBenchStore{run: domain.AgentRun{ID: "r1", Atespace: "default", TaskName: "a1", Status: "completed", CreatedAt: now}, events: evs}
			h := quietServer(service.NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(store))
			req, rec := httptest.NewRequest("POST", "/rpc/v1/run.stream", strings.NewReader(fmt.Sprintf(`{"id":"r1","after_seq":%d}`, after))), httptest.NewRecorder()
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Cookie", "ka_session=tok")
			h.ServeHTTP(rec, req)
			if rec.Code != 200 {
				return fmt.Errorf("status=%d", rec.Code)
			}
			var gotSeqs []int
			for _, line := range strings.Split(rec.Body.String(), "\n") {
				if strings.HasPrefix(line, "id: ") {
					var id int
					fmt.Sscanf(line, "id: %d", &id)
					gotSeqs = append(gotSeqs, id)
				}
			}
			if len(gotSeqs) != max(0, n-after) {
				return fmt.Errorf("n=%d after=%d got=%v", n, after, gotSeqs)
			}
			for i, seq := range gotSeqs {
				if seq != after+1+i {
					return fmt.Errorf("gap/dup at %d: %d != %d", i, seq, after+1+i)
				}
			}
			return nil
		})
}

func TestProp_BUG10_TenantScopedAPIKey403(t *testing.T) {
	store := testutil.NewMemMeta()
	store.Tenants["tenant-a"] = domain.Tenant{ID: "tenant-a", Slug: "tenant-a"}
	store.Users["u-dev"] = domain.User{ID: "u-dev", Username: "dev", Role: "member"}
	store.Members["tenant-a:u-dev"] = domain.TenantMember{TenantID: "tenant-a", UserID: "u-dev", Role: "developer"}
	rawKey := service.APIKeyPrefix + "prop_tenant_a_key_0123456789"
	store.AddKey(rawKey, domain.APIKey{ID: "k-ta", UserID: "u-dev", Name: "t-a-key", TenantID: "tenant-a", Scopes: []string{"*"}, AllowedAgents: []string{"*"}})
	h := quietServer(service.NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(store))
	testutil.Check(t, "BUG-10 tenant-scoped key rejects foreign tenants", 210, 100,
		func(rng *rand.Rand) string { return "tenant-" + testutil.RandIdent(rng, 3, 10) }, nil,
		func(foreign string) error {
			if strings.EqualFold(foreign, "tenant-a") {
				return nil
			}
			for _, tc := range []struct {
				method, path, body, hdr string
			}{
				{"POST", "/rpc/v1/agent.list", fmt.Sprintf(`{"atespace":%q}`, foreign), ""},
				{"POST", "/rpc/v1/agent.list", fmt.Sprintf(`{"tenant":%q}`, foreign), ""},
				{"POST", "/rpc/v1/agent.list", `{}`, foreign},
				{"GET", "/a2a/" + foreign + "/bot/.well-known/agent-card.json", "", ""},
			} {
				req, rec := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)), httptest.NewRecorder()
				if tc.body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				req.Header.Set("Authorization", "Bearer "+rawKey)
				if tc.hdr != "" {
					req.Header.Set("X-Tenant-ID", tc.hdr)
				}
				h.ServeHTTP(rec, req)
				if rec.Code != 403 {
					return fmt.Errorf("path=%q hdr=%q status=%d", tc.path, tc.hdr, rec.Code)
				}
			}
			return nil
		})
}

func TestProp_BUG13_ReverseProxyPrefixExactness(t *testing.T) {
	var seenPath, seenPrefix string
	mw := withMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath, seenPrefix = r.URL.Path, pathPrefixFrom(r.Context())
		w.WriteHeader(200)
	}), slog.New(slog.DiscardHandler), nil)
	testutil.Check(t, "BUG-13 /platform prefix exactness", 213, 200,
		func(rng *rand.Rand) string { return testutil.RandIdent(rng, 1, 15) }, nil,
		func(seg string) error {
			mw.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/platform/"+seg, nil))
			if seenPath != "/"+seg || seenPrefix != "/platform" {
				return fmt.Errorf("/platform/%s -> %q %q", seg, seenPath, seenPrefix)
			}
			mw.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/platform"+seg+"/x", nil))
			if seenPath != "/platform"+seg+"/x" || seenPrefix != "" {
				return fmt.Errorf("/platform%s/x falsely stripped -> %q %q", seg, seenPath, seenPrefix)
			}
			return nil
		})
}

func TestProp_BUG24_MCPProxyAuthAndHeaderStrip(t *testing.T) {
	var leakedTok string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leakedTok = r.Header.Get("X-Bridge-Token")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer up.Close()
	store := testutil.NewMemMeta()
	store.MCPs["m1"] = domain.MCPServer{ID: "m1", TenantID: "default", Transport: "http", Endpoint: up.URL, Enabled: true}
	h := quietServer(service.NewHubService(config.Config{DefaultAtespace: "default", BridgeToken: "bridge-secret"}, nil, nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(store))
	testutil.Check(t, "BUG-24 MCP proxy auth & token strip", 224, 60,
		func(rng *rand.Rand) string { return testutil.RandString(rng, testutil.AlphaNum, 0, 20) }, nil,
		func(badTok string) error {
			if badTok == "bridge-secret" {
				badTok += "x"
			}
			req, rec := httptest.NewRequest("POST", "/internal/bridge/mcp/m1", bytes.NewBufferString(`{}`)), httptest.NewRecorder()
			if badTok != "" {
				req.Header.Set("X-Bridge-Token", badTok)
			}
			h.ServeHTTP(rec, req)
			if rec.Code != 401 {
				return fmt.Errorf("badTok=%q code=%d", badTok, rec.Code)
			}
			req2, rec2 := httptest.NewRequest("POST", "/internal/bridge/mcp/m1", bytes.NewBufferString(`{}`)), httptest.NewRecorder()
			req2.Header.Set("X-Bridge-Token", "bridge-secret")
			h.ServeHTTP(rec2, req2)
			if rec2.Code != 200 || leakedTok != "" {
				return fmt.Errorf("code=%d leakedTok=%q", rec2.Code, leakedTok)
			}
			return nil
		})
}

func TestProp_BUG32_EndUserHeaderAntiSpoof(t *testing.T) {
	h := quietServer(service.NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(&streamBenchStore{}))
	testutil.Check(t, "BUG-32 cookie rejects X-End-User-Id", 232, 100,
		func(rng *rand.Rand) string { return testutil.RandIdent(rng, 2, 20) }, nil,
		func(eu string) error {
			req, rec := httptest.NewRequest("POST", "/rpc/v1/system.info", strings.NewReader("{}")), httptest.NewRecorder()
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Cookie", "ka_session=tok")
			req.Header.Set("X-End-User-Id", eu)
			h.ServeHTTP(rec, req)
			if rec.Code != 403 {
				return fmt.Errorf("eu=%q code=%d", eu, rec.Code)
			}
			return nil
		})
}

func TestProp_BUG33_DocsRedirectAndScalarEncoding(t *testing.T) {
	h := quietServer(service.NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, service.NewSessionHub(), nil, ""))
	testutil.Check(t, "BUG-33 /rpc/v1/docs/ 301 redirect", 233, 60,
		func(rng *rand.Rand) string { return "lang=" + testutil.RandString(rng, testutil.AlphaLower, 2, 5) }, nil,
		func(qs string) error {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", "/rpc/v1/docs/?"+qs, nil))
			if rec.Code != 301 || rec.Header().Get("Location") != "/rpc/v1/docs?"+qs {
				return fmt.Errorf("code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
			}
			return nil
		})
	rGz, reqGz := httptest.NewRecorder(), httptest.NewRequest("GET", "/rpc/v1/docs/scalar.js", nil)
	reqGz.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(rGz, reqGz)
	gz, err := gzip.NewReader(bytes.NewReader(rGz.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	unpacked, _ := io.ReadAll(gz)
	_ = gz.Close()
	rPlain := httptest.NewRecorder()
	h.ServeHTTP(rPlain, httptest.NewRequest("GET", "/rpc/v1/docs/scalar.js", nil))
	if !bytes.Equal(unpacked, rPlain.Body.Bytes()) || len(unpacked) == 0 {
		t.Fatalf("scalar.js gzip vs plain mismatch")
	}
}

func TestArtifactDownloadPathAndUTF8Filename(t *testing.T) {
	obj := testutil.NewMemObj()
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, obj, service.NewSessionHub(), nil, "")
	filename := "report-中文归因报告.md"
	art, err := svc.StoreArtifact(context.Background(), "team-a", "demo-agent", "", filename, "text/markdown", []byte("# report"))
	if err != nil {
		t.Fatalf("StoreArtifact: %v", err)
	}
	if !strings.HasPrefix(art.DownloadPath, "/rpc/v1/files/artifacts/download?key=") {
		t.Fatalf("expected leading-slash DownloadPath, got %q", art.DownloadPath)
	}
	h := quietServer(svc)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/platform"+art.DownloadPath, nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "# report" {
		t.Fatalf("download failed: status=%d body=%q", rec.Code, rec.Body.String())
	}
	disp, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
	if err != nil || disp != "attachment" || params["filename"] != filename {
		t.Fatalf("unexpected Content-Disposition %q: disp=%q params=%v err=%v", rec.Header().Get("Content-Disposition"), disp, params, err)
	}
}
