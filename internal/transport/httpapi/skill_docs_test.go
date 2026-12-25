package httpapi

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestAgentSkillDocsEndpoints(t *testing.T) {
	svc := service.NewHubService(
		config.Config{DefaultAtespace: "default", BrandName: "Acme Cloud"},
		testutil.NewMemAX(), nil, nil, service.NewSessionHub(), nil, "",
	)
	h := NewServer(svc, nil, nil).Handler()

	// 1. Public SKILL.md endpoint adapts base URL from forwarded headers.
	reqMD := httptest.NewRequest(http.MethodGet, "/rpc/v1/docs/agent-skill/SKILL.md", nil)
	reqMD.Host = "internal.svc:8080"
	reqMD.Header.Set("X-Forwarded-Proto", "https")
	reqMD.Header.Set("X-Forwarded-Host", "agent.example.com")
	reqMD.Header.Set("X-Forwarded-Prefix", "/platform")
	rrMD := httptest.NewRecorder()
	h.ServeHTTP(rrMD, reqMD)
	if rrMD.Code != http.StatusOK {
		t.Fatalf("SKILL.md status=%d body=%s", rrMD.Code, rrMD.Body.String())
	}
	md := rrMD.Body.String()
	if !strings.Contains(md, "name: acme-cloud-agent") || !strings.Contains(md, "https://agent.example.com/platform") {
		t.Fatalf("SKILL.md missing expected name or base URL")
	}

	// 2. Public Zip endpoint packages all skill files with executable bit on Python script.
	reqZip := httptest.NewRequest(http.MethodGet, "/rpc/v1/docs/agent-skill.zip", nil)
	reqZip.Host = "internal.svc:8080"
	reqZip.Header.Set("X-Forwarded-Proto", "https")
	reqZip.Header.Set("X-Forwarded-Host", "staging.example.com")
	reqZip.Header.Set("X-Forwarded-Prefix", "/agent-hub")
	rrZip := httptest.NewRecorder()
	h.ServeHTTP(rrZip, reqZip)
	if rrZip.Code != http.StatusOK {
		t.Fatalf("agent-skill.zip status=%d body=%s", rrZip.Code, rrZip.Body.String())
	}
	if ct := rrZip.Header().Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if cd := rrZip.Header().Get("Content-Disposition"); !strings.Contains(cd, `filename="acme-cloud-agent.zip"`) {
		t.Fatalf("unexpected Content-Disposition: %q", cd)
	}
	zr, err := zip.NewReader(bytes.NewReader(rrZip.Body.Bytes()), int64(rrZip.Body.Len()))
	if err != nil {
		t.Fatalf("invalid zip payload: %v", err)
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	for _, want := range []string{
		"acme-cloud-agent/SKILL.md",
		"acme-cloud-agent/references/agent-setup-and-runtimes.md",
		"acme-cloud-agent/references/api-and-sdk.md",
		"acme-cloud-agent/references/events-hitl-and-production.md",
		"acme-cloud-agent/scripts/cloud_agent_probe.py",
	} {
		if _, ok := files[want]; !ok {
			t.Fatalf("missing file %q in downloaded skill zip", want)
		}
	}
	probeFile := files["acme-cloud-agent/scripts/cloud_agent_probe.py"]
	if probeFile.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected executable permission on probe script, got %o", probeFile.Mode().Perm())
	}
	rc, err := probeFile.Open()
	if err != nil {
		t.Fatalf("open probe script: %v", err)
	}
	rawProbe, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !strings.Contains(string(rawProbe), `DEFAULT_BASE_URL = "https://staging.example.com/agent-hub"`) {
		t.Fatalf("probe script did not inject live base URL: %s", string(rawProbe)[:min(400, len(rawProbe))])
	}
}

func TestAgentSkillDocsCustomBrandAndHeaderSanitization(t *testing.T) {
	svc := service.NewHubService(
		config.Config{DefaultAtespace: "default", BrandName: "NovaHub"},
		testutil.NewMemAX(), nil, nil, service.NewSessionHub(), nil, "",
	)
	h := NewServer(svc, nil, nil).Handler()

	// Malicious forwarded prefix with quotes must fall back to safe default base URL.
	req := httptest.NewRequest(http.MethodGet, "/rpc/v1/docs/agent-skill/SKILL.md", nil)
	req.Host = "novahub.internal"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Prefix", `/bad";import os`)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d", rr.Code)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "name: novahub-agent") || !strings.Contains(body, "# NovaHub Agent") {
		t.Fatalf("custom brand rendering failed: %s", body[:min(260, len(body))])
	}
	if strings.Contains(body, "import os") {
		t.Fatalf("unsanitized forwarded header leaked into skill markdown")
	}
}
