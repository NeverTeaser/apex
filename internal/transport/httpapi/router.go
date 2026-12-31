package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"html"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
)

// Server wires HTTP routes onto HubService and serves the embedded React SPA.
type Server struct {
	svc        *service.HubService
	log        *slog.Logger
	webFS      fs.FS
	webHandler http.Handler
	indexHTML  []byte
}

func NewServer(svc *service.HubService, webFS fs.FS, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{svc: svc, webFS: webFS, log: logger}
	if webFS != nil {
		s.webHandler = http.FileServerFS(webFS)
		if raw, err := fs.ReadFile(webFS, "index.html"); err == nil {
			if brand := strings.TrimSpace(svc.BrandName()); brand != "" {
				jsBrand, _ := json.Marshal(brand)
				doc := strings.Replace(string(raw), "<title>Apex</title>", "<title>"+html.EscapeString(brand)+"</title>", 1)
				doc = strings.Replace(doc, "</head>", "<script>window.__APEX_BRAND_NAME__="+string(jsBrand)+";</script></head>", 1)
				raw = []byte(doc)
			}
			s.indexHTML = raw
		}
	}
	return s
}

func (s *Server) Handler() http.Handler {
	apiMux, svc := http.NewServeMux(), s.svc
	routes := map[string]http.HandlerFunc{
		"GET /healthz": rOK(func(*http.Request) any {
			return map[string]any{"status": "ok", "time": time.Now().UTC().Format(time.RFC3339)}
		}),
		"GET /readyz": func(w http.ResponseWriter, r *http.Request) {
			ok, info := svc.ReadyCheck(r.Context())
			code := http.StatusOK
			if !ok {
				code = http.StatusServiceUnavailable
			}
			writeJSON(w, code, info)
		},
		"GET /metrics": s.handleMetrics,
		// Binary File Upload & Download (multipart / raw stream)
		"POST /rpc/v1/files/upload":            s.handleUploadInputFile,
		"POST /rpc/v1/sandbox/files/upload":    s.handleUploadSandboxInputFile,
		"GET /rpc/v1/files/artifacts/download": s.handleDownloadArtifact,
		"POST /rpc/v1/files/workspaces/upload": s.handleUploadWorkspaceBundle,
		"POST /rpc/v1/files/skills/upload-zip": s.handleUploadSkillZip,
		"POST /rpc/v1/files/memories/upload":   s.handleUploadMemory,
		// OpenAI-Compatible API
		"GET /v1/models":            s.handleOpenAIListModels,
		"POST /v1/chat/completions": s.handleOpenAIChatCompletions,
		// A2A v1.0.0 Protocol Server
		"GET /a2a/{tenant}/{slug}/.well-known/agent-card.json": s.handleA2AAgentCard,
		"POST /a2a/{tenant}/{slug}":                            s.handleA2ARPC,
		"GET /a2a/{slug}/.well-known/agent-card.json":          s.handleA2AAgentCard,
		"POST /a2a/{slug}":                                     s.handleA2ARPC,
		// Internal Bridge & Collaboration
		"GET /downloads/agent-bridge":            s.handleDownloadBridge,
		"GET /downloads/omp":                     s.handleDownloadOMP,
		"GET /internal/bridge/stream":            s.handleBridgeStream,
		"POST /internal/bridge/memory-bodies":    s.handleBridgeMemoryBodies,
		"/internal/bridge/mcp/{id}":              s.handleBridgeMCPProxy,
		"/internal/bridge/mcp/{id}/{rest...}":    s.handleBridgeMCPProxy,
		"POST /internal/bridge/events":           s.handleBridgeEvent,
		"POST /internal/bridge/events/batch":     s.handleBridgeEventsBatch,
		"POST /internal/bridge/artifacts":        s.handleBridgeUploadArtifact,
		"GET /internal/bridge/artifact":          s.handleBridgeDownloadArtifact,
		"PUT /internal/bridge/session-snapshot":  s.handlePutSessionSnapshot,
		"GET /internal/bridge/session-snapshot":  s.handleGetSessionSnapshot,
		"GET /internal/bridge/mount-archive":     s.handleGetMountArchive,
		"GET /internal/bridge/storage-blob":      s.handleGetStorageBlob,
		"PUT /internal/bridge/storage-blob":      s.handlePutStorageBlob,
		"GET /internal/bridge/sandbox-input":     s.handleGetSandboxInput,
		"GET /internal/collab/agents":            s.handleCollabListAgents,
		"POST /internal/collab/call":             s.handleCollabCallAgent,
		"GET /internal/collab/runs/{id}":         s.handleCollabProbeRun,
		"GET /internal/collab/board":             s.handleCollabBoardRead,
		"POST /internal/collab/board":            s.handleCollabBoardPost,
		"POST /internal/swarm/add":               s.handleSwarmAdd,
		"POST /internal/swarm/post":              s.handleSwarmPost,
		"GET /internal/swarm/read":               s.handleSwarmRead,
		"GET /internal/swarm/wait":               s.handleSwarmWait,
		"GET /internal/swarm/status":             s.handleSwarmStatus,
		"POST /internal/swarm/title":             s.handleSwarmTitle,
		"POST /internal/swarm/plan":              s.handleSwarmPlan,
		"POST /internal/swarm/model":             s.handleSwarmModel,
		"POST /internal/swarm/kill":              s.handleSwarmKill,
		"POST /internal/swarm/channel":           s.handleSwarmChannel,
		"/internal/git-proxy/":                   s.handleGitProxy,
		"GET /internal/ws-bundles/{sig}/{id}":    s.handleDownloadWorkspaceBundle,
		"GET /internal/skill-bundles/{sig}/{id}": s.handleDownloadSkillBundle,
		"POST /hooks/v1/{id}":                    s.handleInboundHook,
	}
	for pattern, h := range routes {
		apiMux.HandleFunc(pattern, h)
	}
	rpcReg := newRPCRegistry(s)
	rpcReg.mount(apiMux, s)

	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/healthz" || p == "/readyz" || p == "/metrics" || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/rpc/") || strings.HasPrefix(p, "/a2a/") || strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/hooks/") || strings.HasPrefix(p, "/internal/") || strings.HasPrefix(p, "/downloads/") {
			isRPC := strings.HasPrefix(p, "/rpc/")
			if _, pattern := apiMux.Handler(r); pattern == "" {
				if isRPC {
					writeRPCError(w, http.StatusNotFound, "not_found", "RPC method not found: "+r.Method+" "+p)
				} else {
					writeError(w, http.StatusNotFound, "API endpoint not found: "+r.Method+" "+p)
				}
				return
			}
			isA2A, isOpenAI := strings.HasPrefix(p, "/a2a/"), strings.HasPrefix(p, "/v1/")
			isProtected := isRPC || isA2A || isOpenAI
			isPublic := s.isPublicAPIPath(r.Method, p) || (isRPC && r.Method == http.MethodPost && rpcReg.isPublicMethod(p))
			reqTenant := s.explicitTenantOf(r)
			if isA2A {
				if pt := extractA2APathTenant(p); pt != "" {
					reqTenant = pt
				}
			}
			if isProtected && svc.AuthEnabled() && !isPublic {
				principal, err := s.authenticateRequest(r)
				if err != nil {
					if isRPC {
						writeRPCError(w, http.StatusUnauthorized, "unauthorized", "未登录或 API Key 无效，请先登录或携带 Authorization: Bearer <API Key>")
					} else {
						writeError(w, http.StatusUnauthorized, "未登录或 API Key 无效，请先登录或携带 Authorization: Bearer <API Key>")
					}
					return
				}
				ctx := withPrincipal(r.Context(), *principal)
				// INV-02: Enforce full admin capability (rejects scoped/tenant-restricted API keys of an admin user).
				if strings.HasPrefix(p, "/rpc/v1/user.") && !domain.IsAdmin(ctx) {
					writeRPCError(w, http.StatusForbidden, "forbidden", "需要平台管理员权限才能管理用户")
					return
				}
				if principal.AuthType == "api_key" && !hasScope(principal.Scopes, "*") && !hasScope(principal.Scopes, "manage") {
					allowed := (isA2A && hasScope(principal.Scopes, "invoke")) ||
						(isRPC && (rpcReg.allowsScopes(p, principal.Scopes) || isScopedRouteAllowed(r.Method, p, principal.Scopes))) ||
						(!isRPC && isScopedRouteAllowed(r.Method, p, principal.Scopes))
					if !allowed {
						if isRPC {
							writeRPCError(w, http.StatusForbidden, "forbidden", "当前 API Key 权限范围不足，无法访问该方法")
						} else {
							writeError(w, http.StatusForbidden, "当前 API Key 权限范围不足，无法访问该接口")
						}
						return
					}
				}
				if principal.AuthType == "api_key" && principal.TenantID != "" {
					if reqTenant != "" && !strings.EqualFold(reqTenant, principal.TenantID) {
						if isRPC {
							writeRPCError(w, http.StatusForbidden, "forbidden", "当前 API Key 仅限租户空间 "+principal.TenantID+" 使用")
						} else {
							writeError(w, http.StatusForbidden, "当前 API Key 仅限租户空间 "+principal.TenantID+" 使用")
						}
						return
					}
					reqTenant = principal.TenantID
				}
				if reqTenant != "" {
					ctx = domain.WithActiveTenant(ctx, reqTenant)
				}
				r = r.WithContext(ctx)
			} else if isProtected && reqTenant != "" {
				r = r.WithContext(domain.WithActiveTenant(r.Context(), reqTenant))
			}

			if traceID := strings.TrimSpace(r.Header.Get("X-Trace-Id")); traceID != "" {
				r = r.WithContext(domain.WithTraceID(r.Context(), traceID))
			}
			if ip := clientIPOf(r); ip != "" {
				r = r.WithContext(domain.WithClientIP(r.Context(), ip))
			}
			if rawEndUser := strings.TrimSpace(r.Header.Get("X-End-User-Id")); rawEndUser != "" {
				if p, ok := domain.AuthPrincipalFrom(r.Context()); ok && p.AuthType != "api_key" {
					if isRPC {
						writeRPCError(w, http.StatusForbidden, "forbidden", "X-End-User-Id is only allowed for API Key authenticated backend callers")
					} else {
						writeError(w, http.StatusForbidden, "X-End-User-Id is only allowed for API Key authenticated backend callers")
					}
					return
				}
				eu, err := domain.NormalizeEndUserID(rawEndUser)
				if err != nil {
					if isRPC {
						writeRPCDomainError(w, err)
					} else {
						writeDomainError(w, err)
					}
					return
				}
				r = r.WithContext(domain.WithEndUserID(r.Context(), eu))
				w.Header().Set("X-End-User-Id", eu)
			}
			if isProtected && !isPublic {
				if lim, rem, retryAfter, rlErr := svc.CheckRateLimit(r.Context(), reqTenant); lim > 0 {
					w.Header().Set("X-RateLimit-Limit", strconv.Itoa(lim))
					w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(rem))
					if rlErr != nil {
						w.Header().Set("Retry-After", strconv.Itoa(max(1, retryAfter)))
						if isRPC {
							writeRPCDomainError(w, rlErr)
						} else {
							writeDomainError(w, rlErr)
						}
						return
					}
				}
			}
			apiMux.ServeHTTP(w, r)
			return
		}
		s.serveSPA(w, r)
	})

	return withMiddleware(root, s.log, svc.Metrics())
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	cfg := s.svc.Config()
	if !cfg.MetricsEnabled {
		writeError(w, http.StatusNotFound, "metrics endpoint disabled")
		return
	}
	if tok := strings.TrimSpace(cfg.MetricsToken); tok != "" {
		got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if subtle.ConstantTimeCompare([]byte(got), []byte(tok)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
			writeError(w, http.StatusUnauthorized, "invalid metrics bearer token")
			return
		}
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	s.svc.Metrics().WritePrometheus(w, s.svc.Hub())
}

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed for frontend asset")
		return
	}
	if s.webFS == nil {
		writeError(w, http.StatusServiceUnavailable, "frontend bundle not embedded")
		return
	}
	clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if clean != "" {
		if info, err := fs.Stat(s.webFS, clean); err == nil && !info.IsDir() {
			if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			s.webHandler.ServeHTTP(w, r)
			return
		}
	}
	if len(s.indexHTML) == 0 {
		writeError(w, http.StatusServiceUnavailable, "index.html missing from embedded frontend")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(s.indexHTML)
}

func clientIPOf(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		return strings.TrimSpace(first)
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}
func (s *Server) explicitTenantOf(r *http.Request) string {
	for _, v := range []string{r.URL.Query().Get("atespace"), r.URL.Query().Get("tenant"), r.Header.Get("X-Tenant-ID")} {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
func (s *Server) atespaceOf(r *http.Request) string {
	if v := s.explicitTenantOf(r); v != "" {
		return v
	}
	if p, ok := principalFrom(r.Context()); ok && p.TenantID != "" {
		return p.TenantID
	}
	return domain.ActiveTenantFrom(r.Context())
}
