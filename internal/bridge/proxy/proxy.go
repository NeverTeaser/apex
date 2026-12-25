package proxy

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	NativeWebSearchHint         = "Native server-side web search is already enabled on this model, while the local sandbox has NO direct public internet access (fetching public URLs via read/curl/wget will always fail). For live web information, rely directly on your native web search results and answer without trying to fetch external public URLs locally."
	HeaderDisableWebSearch      = "X-AX-Disable-Web-Search"
	HeaderOpenCodeSession       = "x-opencode-session"
	DefaultUserAgent            = "apex-agent/1.0"
	DenyAllToolsSentinel        = "__none__"
	defaultAIProxyHeaderTimeout = 90 * time.Second
)

// BuildUpstreamSessionID joins non-empty scope segments into a stable, header-safe session ID
// suitable for upstream gateways (such as OpenCode Go) that require per-conversation routing headers.
func BuildUpstreamSessionID(parts ...string) string {
	clean := make([]string, 0, len(parts)+1)
	clean = append(clean, "apex")
	for _, raw := range parts {
		var sb strings.Builder
		for _, r := range strings.TrimSpace(raw) {
			switch {
			case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.':
				sb.WriteRune(r)
			default:
				sb.WriteByte('-')
			}
		}
		if s := strings.Trim(sb.String(), "-"); s != "" {
			clean = append(clean, s)
		}
	}
	if len(clean) == 1 {
		clean = append(clean, "default")
	}
	out := strings.Join(clean, "-")
	if len(out) > 128 {
		return out[:128]
	}
	return out
}

func isGenericUserAgent(ua string) bool {
	s := strings.ToLower(strings.TrimSpace(ua))
	if s == "" || s == "node" || s == "undici" {
		return true
	}
	for _, pfx := range []string{"go-http-client/", "node/", "undici/", "bun/", "axios/", "python-"} {
		if strings.HasPrefix(s, pfx) {
			return true
		}
	}
	return false
}

func aiProxyHeaderTimeout() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("AI_PROXY_HEADER_TIMEOUT_SECONDS")); raw != "" {
		if sec, err := strconv.Atoi(raw); err == nil && sec >= 1 && sec <= 600 {
			return time.Duration(sec) * time.Second
		}
	}
	return defaultAIProxyHeaderTimeout
}

// newAIUpstreamTransport builds a hardened HTTP/1.1 transport for sandbox -> atenet-egress -> LLM API traffic:
//   - Bounds ResponseHeaderTimeout (default 90s) so a blackholed upstream IP fails fast instead of waiting 300s for Envoy's stream_idle_timeout.
//   - Keeps IdleConnTimeout (20s) strictly below Envoy's 30s idle_timeout to prevent stale keep-alive reuse races.
//   - Forces HTTP/1.1 cleanly (including clearing the cloned DefaultTransport's TLSClientConfig.NextProtos
//     so ClientHello never advertises "h2" ALPN to Envoy MITM while writing HTTP/1.1).
func newAIUpstreamTransport(headerTimeout time.Duration) *http.Transport {
	tr := runtime.NewIPv4PreferredTransport()
	tr.ResponseHeaderTimeout = headerTimeout
	tr.IdleConnTimeout = 20 * time.Second
	tr.ForceAttemptHTTP2 = false
	tr.TLSNextProto = make(map[string]func(authority string, c *tls.Conn) http.RoundTripper)
	var protos http.Protocols
	protos.SetHTTP1(true)
	tr.Protocols = &protos
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	} else {
		tr.TLSClientConfig = tr.TLSClientConfig.Clone()
	}
	tr.TLSClientConfig.NextProtos = []string{"http/1.1"}
	return tr
}

var (
	aiProxiesMu sync.RWMutex
	aiProxies   = map[string]*AIWebSearchProxy{}
)

type (
	obsCtxKey             struct{}
	turnWebSearchObserver struct {
		reqID, sessionID, runner string
		emit                     func(protocol.BridgeEvent)
	}
	AIWebSearchProxy struct {
		localBaseURL  string
		baseOrigin    string
		basePath      string
		sessionPrefix string
		server        *http.Server
		obsMu         sync.RWMutex
		observers     map[string]*turnWebSearchObserver
		defaultObs    *turnWebSearchObserver
		obsSeq        atomic.Uint64
	}
)

func startLocalServer(ctx context.Context, h http.Handler) (string, *http.Server, error) {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return "http://" + ln.Addr().String(), srv, nil
}

func StartAIWebSearchProxy(ctx context.Context, upstreamBaseURL string) (*AIWebSearchProxy, error) {
	return StartAIProxy(ctx, upstreamBaseURL, true, "", "")
}

// StartAIProxy starts a lightweight local loopback reverse proxy in front of the model gateway.
// When enableWebSearch is true it injects native server-side web search tools; when authHeaderMode
// is "x-api-key" it strips any conflicting Authorization: Bearer header (e.g. sent by omp v19+ or
// generic ACP SDKs) and ensures x-api-key is present for AX egress gateway header replacement.
func StartAIProxy(ctx context.Context, upstreamBaseURL string, enableWebSearch bool, authHeaderMode, apiKey string) (*AIWebSearchProxy, error) {
	return startAIProxyWithTimeout(ctx, upstreamBaseURL, enableWebSearch, authHeaderMode, apiKey, aiProxyHeaderTimeout())
}

func startAIProxyWithTimeout(ctx context.Context, upstreamBaseURL string, enableWebSearch bool, authHeaderMode, apiKey string, headerTimeout time.Duration) (*AIWebSearchProxy, error) {
	target, err := url.Parse(strings.TrimRight(strings.TrimSpace(upstreamBaseURL), "/"))
	if err != nil {
		return nil, err
	}
	forceXAPIKey := strings.EqualFold(strings.TrimSpace(authHeaderMode), "x-api-key")
	placeholderKey := cmp.Or(strings.TrimSpace(apiKey), "placeholder")
	dst := &url.URL{Scheme: target.Scheme, Host: target.Host}
	p := &AIWebSearchProxy{basePath: strings.TrimRight(target.Path, "/"), observers: map[string]*turnWebSearchObserver{}}
	rp := &httputil.ReverseProxy{
		Transport:     newAIUpstreamTransport(headerTimeout),
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return
			}
			code := http.StatusBadGateway
			var netErr net.Error
			if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
				code = http.StatusGatewayTimeout
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "upstream_error", "message": err.Error()}})
		},
		Rewrite: func(pr *httputil.ProxyRequest) {
			var obs *turnWebSearchObserver
			inPath := pr.In.URL.Path
			if rest, ok := strings.CutPrefix(inPath, "/_ax_obs/"); ok {
				tok, tail, _ := strings.Cut(rest, "/")
				inPath = "/" + tail
				p.obsMu.RLock()
				obs = p.observers[tok]
				p.obsMu.RUnlock()
			} else {
				p.obsMu.RLock()
				obs = p.defaultObs
				p.obsMu.RUnlock()
			}
			pr.SetURL(dst)
			pr.Out.URL.Path = inPath
			pr.Out.URL.RawPath = ""
			pr.Out.Host = target.Host
			if forceXAPIKey {
				pr.Out.Header.Del("Authorization")
				if strings.TrimSpace(pr.Out.Header.Get("x-api-key")) == "" {
					pr.Out.Header.Set("x-api-key", placeholderKey)
				}
			}
			if pr.Out.Method == http.MethodPost {
				if strings.TrimSpace(pr.Out.Header.Get(HeaderOpenCodeSession)) == "" {
					sid := "default"
					if obs != nil && strings.TrimSpace(obs.sessionID) != "" {
						sid = obs.sessionID
					}
					p.obsMu.RLock()
					pfx := p.sessionPrefix
					p.obsMu.RUnlock()
					pr.Out.Header.Set(HeaderOpenCodeSession, BuildUpstreamSessionID(pfx, sid))
				}
				if isGenericUserAgent(pr.Out.Header.Get("User-Agent")) {
					pr.Out.Header.Set("User-Agent", DefaultUserAgent)
				}
			}
			raw := strings.TrimSpace(pr.Out.Header.Get(HeaderDisableWebSearch))
			pr.Out.Header.Del(HeaderDisableWebSearch)
			wsDisabled := raw == "1" || strings.EqualFold(raw, "true")
			if enableWebSearch && !wsDisabled && pr.Out.Method == http.MethodPost && pr.Out.Body != nil {
				injectNativeWebSearch(pr.Out)
				if obs != nil {
					pr.Out.Header.Del("Accept-Encoding")
					pr.Out = pr.Out.WithContext(context.WithValue(pr.Out.Context(), obsCtxKey{}, obs))
				}
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp == nil || resp.Request == nil || resp.Body == nil || resp.StatusCode/100 != 2 {
				return nil
			}
			if obs, _ := resp.Request.Context().Value(obsCtxKey{}).(*turnWebSearchObserver); obs != nil {
				resp.Body = newWebSearchResponseObserver(resp.Body, resp.Header.Get("Content-Type"), obs)
			}
			return nil
		},
	}
	base, srv, err := startLocalServer(ctx, rp)
	if err != nil {
		return nil, err
	}
	p.baseOrigin = base
	p.localBaseURL = base + p.basePath
	p.server = srv
	key := strings.TrimRight(p.localBaseURL, "/")
	aiProxiesMu.Lock()
	aiProxies[key] = p
	aiProxiesMu.Unlock()
	go func() {
		<-ctx.Done()
		p.Close()
	}()
	return p, nil
}

func (p *AIWebSearchProxy) BaseURL() string {
	if p == nil {
		return ""
	}
	return p.localBaseURL
}

func (p *AIWebSearchProxy) SetSessionPrefix(parts ...string) {
	if p == nil {
		return
	}
	var nonEmpty []string
	for _, s := range parts {
		if t := strings.TrimSpace(s); t != "" {
			nonEmpty = append(nonEmpty, t)
		}
	}
	p.obsMu.Lock()
	p.sessionPrefix = strings.Join(nonEmpty, "-")
	p.obsMu.Unlock()
}

func (p *AIWebSearchProxy) Close() {
	if p == nil {
		return
	}
	key := strings.TrimRight(p.localBaseURL, "/")
	aiProxiesMu.Lock()
	if aiProxies[key] == p {
		delete(aiProxies, key)
	}
	aiProxiesMu.Unlock()
	if p.server != nil {
		_ = p.server.Close()
	}
}

// RegisterTurnObserver binds a per-turn web_search SSE observer on the local AI proxy for baseURL
// and returns a path-scoped base URL (`/_ax_obs/<token>...`) safe for concurrent sessions.
func RegisterTurnObserver(baseURL, reqID, sessionID, runner string, emit func(protocol.BridgeEvent)) (string, func()) {
	if emit == nil {
		return baseURL, nil
	}
	key := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	aiProxiesMu.RLock()
	p := aiProxies[key]
	aiProxiesMu.RUnlock()
	if p == nil {
		return baseURL, nil
	}
	tok := fmt.Sprintf("t%d", p.obsSeq.Add(1))
	p.obsMu.Lock()
	p.observers[tok] = &turnWebSearchObserver{reqID: reqID, sessionID: sessionID, runner: runner, emit: emit}
	p.obsMu.Unlock()
	return p.baseOrigin + "/_ax_obs/" + tok + p.basePath, func() {
		p.obsMu.Lock()
		delete(p.observers, tok)
		p.obsMu.Unlock()
	}
}

// AttachDefaultObserver attaches a fallback web_search observer for persistent runners (e.g. ACP)
// whose subprocess keeps a fixed baseURL across turns.
func AttachDefaultObserver(baseURL, reqID, sessionID, runner string, emit func(protocol.BridgeEvent)) func() {
	if emit == nil {
		return nil
	}
	key := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	aiProxiesMu.RLock()
	p := aiProxies[key]
	aiProxiesMu.RUnlock()
	if p == nil {
		return nil
	}
	obs := &turnWebSearchObserver{reqID: reqID, sessionID: sessionID, runner: runner, emit: emit}
	p.obsMu.Lock()
	prev := p.defaultObs
	p.defaultObs = obs
	p.obsMu.Unlock()
	return func() {
		p.obsMu.Lock()
		if p.defaultObs == obs {
			p.defaultObs = prev
		}
		p.obsMu.Unlock()
	}
}
