package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestParseImageRef(t *testing.T) {
	cases := []struct {
		in, reg, repo, tag, digest string
		wantErr                    bool
	}{
		{"192.0.2.10:5000/ax-allinone-runner:v1", "192.0.2.10:5000", "ax-allinone-runner", "v1", "", false},
		{"192.0.2.10:5000/ax-allinone-runner", "192.0.2.10:5000", "ax-allinone-runner", "latest", "", false},
		{"192.0.2.10:5000/ax-allinone-runner@sha256:abc123", "192.0.2.10:5000", "ax-allinone-runner", "", "sha256:abc123", false},
		{"ghcr.io/google/ax/ax-runner:v0.4.0", "ghcr.io", "google/ax/ax-runner", "v0.4.0", "", false},
		{"alpine:3.21", "registry-1.docker.io", "library/alpine", "3.21", "", false},
		{"docker.io/nginx:1.27", "registry-1.docker.io", "library/nginx", "1.27", "", false},
		{"", "", "", "", "", true},
		{"https://192.0.2.10:5000/foo:v1", "", "", "", "", true},
		{"192.0.2.10:5000/foo:v1 extra", "", "", "", "", true},
		{"192.0.2.10:5000/foo@md5:123", "", "", "", "", true},
	}
	for _, tc := range cases {
		got, err := parseImageRef(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseImageRef(%q): expected error, got %+v", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseImageRef(%q) unexpected err: %v", tc.in, err)
			continue
		}
		if got.registry != tc.reg || got.repo != tc.repo || got.tag != tc.tag || got.digest != tc.digest {
			t.Errorf("parseImageRef(%q) = %+v, want reg=%q repo=%q tag=%q digest=%q", tc.in, got, tc.reg, tc.repo, tc.tag, tc.digest)
		}
	}
}

func TestResolveImageTagToDigestWithBearerAuthAndWorkspaceCreate(t *testing.T) {
	const wantDigest = "sha256:b390358af94c2b56acf3a0933414c621d4716226d4d9055c496c0593a9ea20f9"
	const fallbackManifest = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json"}`
	fallbackSum := sha256.Sum256([]byte(fallbackManifest))
	wantFallbackDigest := "sha256:" + hex.EncodeToString(fallbackSum[:])

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"anon-tok-123"}`))
		case "/v2/ax-allinone-runner/manifests/v1":
			if r.Header.Get("Authorization") != "Bearer anon-tok-123" {
				w.Header().Set("Www-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="reg",scope="repository:ax-allinone-runner:pull"`, srvURL))
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Docker-Content-Digest", wantDigest)
			w.WriteHeader(http.StatusOK)
		case "/v2/no-head-digest/manifests/v2":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(fallbackManifest))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL
	host := strings.TrimPrefix(srv.URL, "http://")

	fakeAX := &fakeAXClient{}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultImage: "img-base@sha256:111", PlatformHost: "hub.local", PlatformPort: 8080}, fakeAX, nil, nil, NewSessionHub(), nil, "")

	// 1. CreateWorkspace accepts :tag and pins it to @sha256: digest via registry lookup.
	if _, err := svc.CreateWorkspace(context.Background(), domain.CreateWorkspaceRequest{
		Name:        "ws-tagged",
		GatewayName: "gw",
		Image:       host + "/ax-allinone-runner:v1",
	}); err != nil {
		t.Fatalf("CreateWorkspace with tag failed: %v", err)
	}
	if got := mapStr(fakeAX.lastWorkspace, "spec", "profile", "image"); got != host+"/ax-allinone-runner@"+wantDigest {
		t.Fatalf("CreateWorkspace resolved image = %q, want %q", got, host+"/ax-allinone-runner@"+wantDigest)
	}

	// 2. Fallback GET when HEAD returns 405.
	got2, err := svc.resolveImageRef(context.Background(), host+"/no-head-digest:v2")
	if err != nil {
		t.Fatalf("resolveImageRef GET fallback failed: %v", err)
	}
	if got2 != host+"/no-head-digest@"+wantFallbackDigest {
		t.Fatalf("GET fallback digest = %q, want %q", got2, host+"/no-head-digest@"+wantFallbackDigest)
	}

	// 3. ResolveConfiguredImages upgrades tag env vars in place.
	svc.cfg.DefaultImage = host + "/ax-allinone-runner:v1"
	svc.ResolveConfiguredImages(context.Background())
	if svc.cfg.DefaultImage != host+"/ax-allinone-runner@"+wantDigest {
		t.Fatalf("ResolveConfiguredImages got %q, want %q", svc.cfg.DefaultImage, host+"/ax-allinone-runner@"+wantDigest)
	}
}

func TestSystemWorkspaceAutoVersionsOnImageChange(t *testing.T) {
	axFake := testutil.NewMemAX()
	oldImg := "registry.example.com/ax-runner@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	newImg := "registry.example.com/baseline-runner@sha256:2222222222222222222222222222222222222222222222222222222222222222"
	svc := NewHubService(config.Config{
		DefaultAtespace: "default", DefaultImage: oldImg, PlatformHost: "hub.local", PlatformPort: 8080,
	}, axFake, nil, nil, NewSessionHub(), nil, "")

	ws1, err := svc.ensureSystemWorkspaceForRunner(context.Background(), "default", "platform-go-ws-500m-1gi", "gw", oldImg, "builtin-react", "500m", "1Gi", nil)
	if err != nil || ws1 != "platform-go-ws-500m-1gi" {
		t.Fatalf("initial ensureSystemWorkspaceForRunner = %q, err=%v", ws1, err)
	}
	poolKeyOld := svc.warmPoolKey("default")

	// Simulate upgrading DEFAULT_WORKSPACE_IMAGE on an existing cluster.
	svc.cfg.DefaultImage = newImg
	ws2, err := svc.ensureSystemWorkspaceForRunner(context.Background(), "default", "platform-go-ws-500m-1gi", "gw", newImg, "builtin-react", "500m", "1Gi", nil)
	if err != nil {
		t.Fatalf("upgraded ensureSystemWorkspaceForRunner err: %v", err)
	}
	if ws2 == ws1 || !strings.HasPrefix(ws2, "platform-go-ws-500m-1gi-i") {
		t.Fatalf("expected versioned system workspace name, got %q", ws2)
	}
	created, err := axFake.GetWorkspace(context.Background(), "default", ws2)
	if err != nil || mapStr(created, "spec", "profile", "image") != newImg {
		t.Fatalf("expected versioned workspace image %q, got err=%v ws=%+v", newImg, err, created)
	}
	// Idempotent on second call with the same new image.
	ws3, err := svc.ensureSystemWorkspaceForRunner(context.Background(), "default", "platform-go-ws-500m-1gi", "gw", newImg, "builtin-react", "500m", "1Gi", nil)
	if err != nil || ws3 != ws2 {
		t.Fatalf("expected idempotent versioned workspace %q, got %q err=%v", ws2, ws3, err)
	}
	if poolKeyNew := svc.warmPoolKey("default"); poolKeyNew == poolKeyOld {
		t.Fatalf("expected warmPoolKey to isolate old and new default images, both %q", poolKeyNew)
	}
}

func TestEnsureSystemWorkspaceWaitsWhilePreparing(t *testing.T) {
	axFake := testutil.NewMemAX()
	img := "registry.example.com/code-interpreter@sha256:3333333333333333333333333333333333333333333333333333333333333333"
	axFake.Workspaces["default/platform-go-ws-1000m-2gi"] = map[string]any{
		"metadata": map[string]any{"name": "platform-go-ws-1000m-2gi", "atespace": "default"},
		"spec":     map[string]any{"profile": map[string]any{"image": img}},
		"status":   map[string]any{"phase": "Preparing"},
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		axFake.Mu.Lock()
		axFake.Workspaces["default/platform-go-ws-1000m-2gi"] = map[string]any{
			"metadata": map[string]any{"name": "platform-go-ws-1000m-2gi", "atespace": "default"},
			"spec":     map[string]any{"profile": map[string]any{"image": img}},
			"status":   map[string]any{"phase": "Ready"},
		}
		axFake.Mu.Unlock()
	}()

	svc := NewHubService(config.Config{
		DefaultAtespace: "default", DefaultImage: img, PlatformHost: "hub.local", PlatformPort: 8080,
	}, axFake, nil, nil, NewSessionHub(), nil, "")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := svc.ensureSystemWorkspaceForRunner(ctx, "default", "platform-go-ws-1000m-2gi", "gw", img, "builtin-react", "1000m", "2Gi", nil)
	if err != nil || got != "platform-go-ws-1000m-2gi" {
		t.Fatalf("expected ensureSystemWorkspaceForRunner to wait until Ready, got %q err=%v", got, err)
	}
}
