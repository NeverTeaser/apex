package proxy

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestReview_FilterJSONToolsListSecurityHardening(t *testing.T) {
	allowed := map[string]bool{"ok": true}

	// Non-object element (null) must NOT abort and leak unfiltered tools.
	rawWithNull := []byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[null,{"name":"evil"},{"name":"ok"}]}}`)
	out := filterJSONToolsList(rawWithNull, allowed)
	if bytes.Contains(out, []byte(`"evil"`)) || !bytes.Contains(out, []byte(`"ok"`)) {
		t.Fatalf("null element bypassed filter: %s", out)
	}

	// Duplicate "name" key: last key ("evil") wins in JSON decoders, so filter MUST reject it.
	rawDupName := []byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"ok","name":"evil"},{"name":"ok"}]}}`)
	outDup := filterJSONToolsList(rawDupName, allowed)
	if bytes.Contains(outDup, []byte(`"evil"`)) || !bytes.Contains(outDup, []byte(`"ok"`)) {
		t.Fatalf("duplicate name key bypassed filter: %s", outDup)
	}

	// Duplicate "tools" key: canonical fallback filters the effective last key.
	rawDupTools := []byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"ok"}],"tools":[{"name":"evil"},{"name":"ok"}]}}`)
	outDupTools := filterJSONToolsList(rawDupTools, allowed)
	if bytes.Contains(outDupTools, []byte(`"evil"`)) || !bytes.Contains(outDupTools, []byte(`"ok"`)) {
		t.Fatalf("duplicate tools key bypassed filter: %s", outDupTools)
	}
}

func TestReview_MCPFilterHTTPProxyGzipResponseFiltered(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload := `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"ok"},{"name":"secret_exec"}]}}`
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			_, _ = gz.Write([]byte(payload))
			_ = gz.Close()
			return
		}
		_, _ = w.Write([]byte(payload))
	}))
	defer upstream.Close()

	p, err := StartMCPFilterHTTPProxy()
	if err != nil {
		t.Fatalf("StartMCPFilterHTTPProxy: %v", err)
	}
	defer p.Close()
	proxyURL := p.Register("sa-1", protocol.BridgeRuntimeMCPServer{Slug: "s1", Endpoint: upstream.URL, AllowedTools: []string{"ok"}})

	req, _ := http.NewRequest(http.MethodPost, proxyURL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := (&http.Client{Transport: &http.Transport{DisableCompression: true}}).Do(req)
	if err != nil {
		t.Fatalf("proxy request: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if bytes.Contains(body, []byte("secret_exec")) || !bytes.Contains(body, []byte(`"ok"`)) {
		t.Fatalf("gzip upstream bypassed MCP filter: %s", body)
	}
}

func TestReview_InjectNativeWebSearchChunkedAndLargeHeader(t *testing.T) {
	src := `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`
	req, _ := http.NewRequest(http.MethodPost, "http://upstream/v1/chat/completions", io.NopCloser(strings.NewReader(src)))
	req.ContentLength = -1
	injectNativeWebSearch(req)
	b, _ := io.ReadAll(req.Body)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil || m["enable_search"] != true {
		t.Fatalf("chunked inject failed: %s err=%v", b, err)
	}

	req2, _ := http.NewRequest(http.MethodPost, "http://upstream/v1/chat/completions", io.NopCloser(strings.NewReader(src)))
	req2.ContentLength = (32 << 20) + 100
	injectNativeWebSearch(req2)
	b2, _ := io.ReadAll(req2.Body)
	var m2 map[string]any
	if err := json.Unmarshal(b2, &m2); err != nil || m2["enable_search"] != true {
		t.Fatalf("ContentLength>32MiB dropped body: %s err=%v", b2, err)
	}
}
