package proxy

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func postJSON(t *testing.T, u, body string, hdrs map[string]string) []byte {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, u, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdrs {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", u, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return raw
}
func startWSProxy(t *testing.T) (*AIWebSearchProxy, func() (string, string, []byte)) {
	var mu sync.Mutex
	path, hdr, raw := "", "", []byte(nil)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		runtime.WithLock(&mu, func() { path, hdr, raw = r.URL.Path, r.Header.Get(HeaderDisableWebSearch), b })
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	p, err := StartAIWebSearchProxy(t.Context(), up.URL+"/v1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close(); up.Close() })
	return p, func() (s1, s2 string, b []byte) {
		runtime.WithLock(&mu, func() { s1, s2, b = path, hdr, append([]byte(nil), raw...) })
		return
	}
}
func startMCPFilter(t *testing.T, getTools func() []map[string]any) (*MCPFilterHTTPProxy, *httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		tr, batch := bytes.TrimSpace(raw), bytes.HasPrefix(bytes.TrimSpace(raw), []byte("["))
		items := []json.RawMessage{tr}
		if batch {
			_ = json.Unmarshal(tr, &items)
		}
		out := make([]map[string]any, len(items))
		for i, it := range items {
			var rpc map[string]any
			_ = json.Unmarshal(it, &rpc)
			pn, _ := rpc["params"].(map[string]any)
			out[i] = map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": runtime.If[any](rpc["method"] == "tools/list", map[string]any{"tools": getTools()}, map[string]any{"ok": true, "called": pn["name"]})}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(runtime.If[any](batch, out, out[0]))
	}))
	p, err := StartMCPFilterHTTPProxy()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close(); up.Close() })
	return p, up, &calls
}
func TestMCPFilterHTTPProxyAllowBatchAndDenyAll(t *testing.T) {
	p, up, calls := startMCPFilter(t, func() []map[string]any {
		return []map[string]any{{"name": "loki_query"}, {"name": "loki_labels"}, {"name": "loki_delete"}}
	})
	u := p.Register("agt-ops", protocol.BridgeRuntimeMCPServer{Slug: "loki", Transport: "http", Endpoint: up.URL, AllowedTools: []string{"loki_query", "loki_labels"}})
	rB, rBad, c0 := postJSON(t, u, `[{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"loki_delete"}}]`, nil), postJSON(t, u, `not-json`, nil), calls.Load()
	r1 := postJSON(t, u, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, nil)
	rL := postJSON(t, u, `[{"jsonrpc":"2.0","id":1,"method":"tools/list"}]`, nil)
	r2 := postJSON(t, u, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"loki_query","arguments":{}}}`, nil)
	r3 := postJSON(t, u, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"loki_delete","arguments":{}}}`, nil)
	before := calls.Load()
	uDeny := p.Register("agt-deny", protocol.BridgeRuntimeMCPServer{Slug: "s2", Transport: "http", Endpoint: up.URL, AllowedTools: []string{DenyAllToolsSentinel}})
	rD := postJSON(t, uDeny, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"loki_query"}}`, nil)
	var listRes struct {
		Result struct{ Tools []struct{ Name string } }
	}
	var errRes struct{ Error *struct{ Code int } }
	if c0 != 0 || !bytes.Contains(rB, []byte("-32602")) || !bytes.Contains(rBad, []byte("-32600")) || json.Unmarshal(r1, &listRes) != nil || len(listRes.Result.Tools) != 2 || bytes.Contains(r1, []byte("loki_delete")) || !bytes.Contains(rL, []byte("loki_query")) || bytes.Contains(rL, []byte("loki_delete")) || !bytes.Contains(r2, []byte(`"loki_query"`)) || json.Unmarshal(r3, &errRes) != nil || errRes.Error == nil || errRes.Error.Code != -32602 || calls.Load() != before || !bytes.Contains(rD, []byte("-32602")) {
		t.Fatalf("mcp filter checks failed: r1=%s r3=%s rD=%s", r1, r3, rD)
	}
}
func TestAIWebSearchProxyInjectionAndDisableHeader(t *testing.T) {
	p, last := startWSProxy(t)
	for _, tc := range [][3]string{
		{"/responses", `{"model":"m","input":"hi","tools":[{"type":"function","name":"bash"}]}`, `"type":"web_search"`},
		{"/chat/completions", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`, `"enable_search":true`},
		{"/messages", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`, `"web_search_20250305"`},
	} {
		postJSON(t, p.BaseURL()+tc[0], tc[1], nil)
		if lp, _, raw := last(); lp != "/v1"+tc[0] || !bytes.Contains(raw, []byte(tc[2])) {
			t.Fatalf("inject %s: path=%s raw=%s", tc[0], lp, raw)
		}
		postJSON(t, p.BaseURL()+tc[0], `{"model":"m","messages":[{"role":"user","content":"hi"}]}`, map[string]string{HeaderDisableWebSearch: "1"})
		if _, hdr, raw := last(); hdr != "" || bytes.Contains(raw, []byte("tools")) || bytes.Contains(raw, []byte("enable_search")) {
			t.Fatalf("disable %s: hdr=%q raw=%s", tc[0], hdr, raw)
		}
	}
}
func TestProp_BUG14_WebSearchDisableHeaderStrippedAndBodyUntouched(t *testing.T) {
	p, last := startWSProxy(t)
	eps, vals := []string{"/chat/completions", "/messages", "/responses"}, []string{"1", "true", "TRUE", " True "}
	testutil.Check(t, "BUG-14 disable header stripped & body untouched", 314, 80, func(rng *rand.Rand) [3]string {
		b, _ := json.Marshal(map[string]any{"model": testutil.RandIdent(rng, 2, 10), "n": rng.Intn(1000), "note": testutil.RandUnicodeString(rng, 0, 20), "nested": map[string]any{"k": testutil.RandIdent(rng, 1, 6)}})
		return [3]string{eps[rng.Intn(3)], vals[rng.Intn(4)], string(b)}
	}, nil, func(tr [3]string) error {
		postJSON(t, p.BaseURL()+tr[0], tr[2], map[string]string{HeaderDisableWebSearch: tr[1]})
		if _, h, raw := last(); h != "" || string(raw) != tr[2] {
			return fmt.Errorf("ep=%s hdr=%q got=%s want=%s", tr[0], h, raw, tr[2])
		}
		return nil
	})
}
func TestProp_BUG34_MCPFilterProxyBlocksForbiddenBatchAndDenyAll(t *testing.T) {
	var mu sync.Mutex
	var cur []map[string]any
	p, up, calls := startMCPFilter(t, func() []map[string]any { mu.Lock(); defer mu.Unlock(); return cur })
	type in struct {
		tools, allow   []string
		deny, badFirst bool
	}
	testutil.Check(t, "BUG-34 MCP filter blocks forbidden single/batch & __none__", 334, 80, func(rng *rand.Rand) in {
		n, deny := 3+rng.Intn(6), rng.Intn(4) == 0
		tools := make([]string, n)
		for i := range tools {
			tools[i] = fmt.Sprintf("tool_%d_%s", i, testutil.RandIdent(rng, 2, 5))
		}
		return in{tools, runtime.If(deny, []string{DenyAllToolsSentinel}, tools[:1+rng.Intn(n-1)]), deny, rng.Intn(2) == 0}
	}, nil, func(tr in) error {
		tl := make([]map[string]any, len(tr.tools))
		for i, n := range tr.tools {
			tl[i] = map[string]any{"name": n}
		}
		runtime.WithLock(&mu, func() { cur = tl })
		u, bad, before := p.Register("agt-prop", protocol.BridgeRuntimeMCPServer{Slug: "s", Transport: "http", Endpoint: up.URL, AllowedTools: tr.allow}), tr.tools[len(tr.tools)-1], calls.Load()
		callBad := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":%q}}`, bad)
		batch := runtime.If(tr.badFirst, "["+callBad+`,{"jsonrpc":"2.0","id":1,"method":"tools/list"}]`, `[{"jsonrpc":"2.0","id":1,"method":"tools/list"},`+callBad+"]")
		r1, r2 := postJSON(t, u, callBad, nil), postJSON(t, u, batch, nil)
		var listRes struct {
			Result struct{ Tools []struct{ Name string } }
		}
		if calls.Load() != before || !bytes.Contains(r1, []byte("-32602")) || !bytes.Contains(r2, []byte("-32602")) || json.Unmarshal(postJSON(t, u, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, nil), &listRes) != nil || len(listRes.Result.Tools) != runtime.If(tr.deny, 0, len(tr.allow)) {
			return fmt.Errorf("filter failed: calls=%d list=%d deny=%v", calls.Load()-before, len(listRes.Result.Tools), tr.deny)
		}
		if !tr.deny {
			if okT, b2 := tr.allow[0], calls.Load(); !bytes.Contains(postJSON(t, u, fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":%q}}`, okT), nil), []byte(okT)) || calls.Load() != b2+1 {
				return fmt.Errorf("allowed %q failed", okT)
			}
		}
		return nil
	})
}

func TestStartAIProxyNormalizesXAPIKeyHeader(t *testing.T) {
	var gotAuth, gotXAPI string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotXAPI = r.Header.Get("Authorization"), r.Header.Get("x-api-key")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer up.Close()
	p, err := StartAIProxy(context.Background(), up.URL+"/anthropic", false, "x-api-key", "placeholder")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	postJSON(t, p.BaseURL()+"/v1/messages", `{"model":"deepseek-flash"}`, map[string]string{"Authorization": "Bearer placeholder"})
	if gotAuth != "" || gotXAPI != "placeholder" {
		t.Fatalf("expected Authorization stripped and x-api-key=placeholder, got auth=%q x-api-key=%q", gotAuth, gotXAPI)
	}
}

func TestAIProxyTurnObserverEmitsWebSearchEvents(t *testing.T) {
	var gotPath string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.output_item.added\",\"output_index\":1,\"item\":{\"id\":\"ws_1\",\"type\":\"web_search_call\",\"status\":\"in_progress\",\"action\":{\"type\":\"search\",\"query\":\"杭州明天天气\"}}}\n\n"))
		_, _ = w.Write([]byte("data: {\"type\":\"response.output_item.done\",\"output_index\":1,\"item\":{\"id\":\"ws_1\",\"type\":\"web_search_call\",\"status\":\"completed\",\"action\":{\"type\":\"search\",\"query\":\"杭州明天天气\",\"sources\":[{\"type\":\"url\",\"url\":\"https://www.weather.com.cn/101210101.shtml\"}]}}}\n\n"))
		_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"明天小雨\"}\n\n"))
	}))
	defer up.Close()

	p, err := StartAIProxy(context.Background(), up.URL+"/v1", true, "bearer", "placeholder")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	var evs []protocol.BridgeEvent
	scopedURL, cleanup := RegisterTurnObserver(p.BaseURL(), "req-pi", "s-pi", "pi", func(ev protocol.BridgeEvent) { evs = append(evs, ev) })
	defer cleanup()
	if !strings.Contains(scopedURL, "/_ax_obs/") {
		t.Fatalf("expected scoped observer URL, got %q", scopedURL)
	}
	body := postJSON(t, scopedURL+"/responses", `{"model":"deepseek-v4","input":"天气"}`, nil)
	if gotPath != "/v1/responses" || !strings.Contains(string(body), "明天小雨") {
		t.Fatalf("upstream path or body mismatch: path=%q body=%q", gotPath, string(body))
	}
	if len(evs) != 2 || evs[0].Type != protocol.EventToolCall || evs[0].Tool != "web_search" || !strings.Contains(evs[0].ToolInput, "杭州明天天气") || evs[1].Type != protocol.EventToolResult || !strings.Contains(evs[1].Content, "weather.com.cn") {
		t.Fatalf("unexpected observed web_search events: %+v", evs)
	}
}

func TestAIProxyHeaderTimeoutReturns504AndAllowsSlowStreamBody(t *testing.T) {
	releaseHang := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/anthropic/hang":
			select {
			case <-releaseHang:
			case <-r.Context().Done():
			}
		case "/anthropic/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			// Wait longer than headerTimeout after headers are already sent; must NOT abort streaming body.
			time.Sleep(180 * time.Millisecond)
			_, _ = w.Write([]byte("data: ok\n\n"))
		}
	}))
	defer func() {
		close(releaseHang)
		up.Close()
	}()

	p, err := startAIProxyWithTimeout(context.Background(), up.URL+"/anthropic", false, "bearer", "placeholder", 80*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	// 1. Hung upstream before headers returns 504 quickly instead of waiting 300s.
	t0 := time.Now()
	req1, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, p.BaseURL()+"/hang", strings.NewReader(`{"model":"m"}`))
	req1.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req1)
	if err != nil {
		t.Fatalf("hang request error: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusGatewayTimeout || !strings.Contains(string(raw), "upstream_error") {
		t.Fatalf("expected 504 upstream_error, got %d body=%s", resp.StatusCode, string(raw))
	}
	if time.Since(t0) > 2*time.Second {
		t.Fatalf("expected fast header timeout, took %v", time.Since(t0))
	}

	// 2. Streaming response whose headers arrive promptly must survive beyond headerTimeout.
	req2, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, p.BaseURL()+"/stream", strings.NewReader(`{"model":"m"}`))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("stream request error: %v", err)
	}
	raw2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || !strings.Contains(string(raw2), "data: ok") {
		t.Fatalf("expected 200 streaming body, got %d body=%s", resp2.StatusCode, string(raw2))
	}
}

func TestNewAIUpstreamTransportNegotiatesHTTP1OverH2CapableTLS(t *testing.T) {
	var gotProto, gotALPN string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotProto = r.Proto
		if r.TLS != nil {
			gotALPN = r.TLS.NegotiatedProtocol
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	tr := newAIUpstreamTransport(5 * time.Second)
	if tr.TLSClientConfig != nil {
		for _, p := range tr.TLSClientConfig.NextProtos {
			if p == "h2" {
				t.Fatalf("newAIUpstreamTransport must not advertise h2 ALPN while forcing HTTP/1.1, got NextProtos=%v", tr.TLSClientConfig.NextProtos)
			}
		}
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		tr.TLSClientConfig.NextProtos = nil
	} else {
		tr.TLSClientConfig.RootCAs = pool
	}
	cli := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/anthropic/v1/messages", strings.NewReader(`{"model":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("HTTP/1.1 request against H2-capable TLS server failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || gotProto != "HTTP/1.1" || gotALPN == "h2" {
		t.Fatalf("expected HTTP/1.1 without h2 ALPN, got status=%d proto=%q alpn=%q", resp.StatusCode, gotProto, gotALPN)
	}
}

func TestAIProxyInjectsOpenCodeSessionAndUserAgent(t *testing.T) {
	var gotSess, gotUA string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSess = r.Header.Get(HeaderOpenCodeSession)
		gotUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer up.Close()

	p, err := StartAIProxy(context.Background(), up.URL+"/v1", false, "bearer", "placeholder")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetSessionPrefix("tenant-a", "agent-1")

	// 1. Scoped turn observer provides stable session ID and replaces generic Go-http-client UA.
	scopedURL, cleanup := RegisterTurnObserver(p.BaseURL(), "req-1", "sess-42", "pi", func(protocol.BridgeEvent) {})
	defer cleanup()
	postJSON(t, scopedURL+"/chat/completions", `{"model":"m"}`, nil)
	if gotSess != "apex-tenant-a-agent-1-sess-42" || gotUA != DefaultUserAgent {
		t.Fatalf("unexpected injected headers: session=%q ua=%q", gotSess, gotUA)
	}

	// 2. Preserves explicit x-opencode-session and custom non-generic User-Agent.
	postJSON(t, p.BaseURL()+"/chat/completions", `{"model":"m"}`, map[string]string{
		HeaderOpenCodeSession: "custom-session-99",
		"User-Agent":          "opencode-cli/2.0",
	})
	if gotSess != "custom-session-99" || gotUA != "opencode-cli/2.0" {
		t.Fatalf("expected explicit headers preserved, got session=%q ua=%q", gotSess, gotUA)
	}
}
