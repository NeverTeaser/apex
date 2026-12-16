package server

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"apex-portal-demo/internal/apexclient"
	"apex-portal-demo/internal/config"
)

const portalUserCookie = "portal_end_user"

type M = map[string]any
type portalEndUser struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
}
type Server struct {
	cfg     config.Config
	apex    *apexclient.Client
	webFS   fs.FS
	logger  *slog.Logger
	metrics *PortalMetrics
}

func New(cfg config.Config, apex *apexclient.Client, webFS fs.FS, logger *slog.Logger) *Server {
	return &Server{cfg, apex, webFS, cmp.Or(logger, slog.Default()), &PortalMetrics{startedAt: time.Now().UTC()}}
}

func stripPortalPrefix(r *http.Request) (string, bool) {
	p := r.URL.Path
	if p == "/portal" {
		return "/portal/", true
	}
	if strings.HasPrefix(p, "/portal/") {
		return strings.TrimPrefix(p, "/portal"), false
	}
	return p, false
}

func sanitizeEndUserID(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
		if b.Len() >= 48 {
			break
		}
	}
	id := strings.Trim(b.String(), "-_.")
	if id == "" {
		sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
		id = "u-" + hex.EncodeToString(sum[:6])
	}
	return id
}

func readPortalUser(r *http.Request) *portalEndUser {
	c, err := r.Cookie(portalUserCookie)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return nil
	}
	var u portalEndUser
	if json.Unmarshal(raw, &u) != nil || strings.TrimSpace(u.ID) == "" {
		return nil
	}
	return &u
}

func writePortalUserCookie(w http.ResponseWriter, r *http.Request, u *portalEndUser) {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	if u == nil {
		http.SetCookie(w, &http.Cookie{Name: portalUserCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure})
		return
	}
	raw, _ := json.Marshal(u)
	http.SetCookie(w, &http.Cookie{
		Name:     portalUserCookie,
		Value:    base64.RawURLEncoding.EncodeToString(raw),
		Path:     "/",
		MaxAge:   7 * 24 * 3600,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}

func (s *Server) Handler() http.Handler {
	return s.withObservability(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, redirect := stripPortalPrefix(r)
		if redirect && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			target := p
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		ctx := r.Context()
		if p != "/healthz" && !strings.HasPrefix(p, "/api/") {
			r2 := r.Clone(ctx)
			r2.URL.Path = p
			s.serveSPA(w, r2)
			return
		}
		tid, _ := ctx.Value(traceIDCtxKey{}).(string)
		seg, pat, id := strings.Split(strings.TrimPrefix(p, "/api/portal/"), "/"), p, ""
		if strings.HasPrefix(p, "/api/portal/") && len(seg) >= 2 && (seg[0] == "assistants" || seg[0] == "runs" || seg[0] == "teams") && strings.TrimSpace(seg[1]) != "" {
			id, seg[1] = strings.TrimSpace(seg[1]), "{id}"
			pat = "/api/portal/" + strings.Join(seg, "/")
		} else if len(seg) == 4 && seg[0] == "observability" && seg[1] == "runs" && seg[3] == "trace" && strings.TrimSpace(seg[2]) != "" {
			id, pat = strings.TrimSpace(seg[2]), "/api/portal/observability/runs/{id}/trace"
		}

		// Public & Portal-local auth routes (decoupled from Apex users).
		switch r.Method + " " + pat {
		case "GET /healthz":
			writeJSON(w, 200, M{"status": "ok", "time": time.Now().UTC().Format(time.RFC3339)})
			return
		case "GET /api/portal/meta":
			writeJSON(w, 200, M{
				"brand_name":     s.cfg.BrandName,
				"subtitle":       s.cfg.Subtitle,
				"guest_mode":     false,
				"can_manage":     s.apex.CanManage(ctx),
				"default_tenant": s.cfg.DefaultTenant,
				"runtime_ready":  s.apex.HealthCheck(ctx),
			})
			return
		case "GET /api/portal/observability/metrics":
			writeJSON(w, 200, M{"portal_metrics": s.metrics.Snapshot(), "runtime_ready": s.apex.HealthCheck(ctx)})
			return
		case "POST /api/portal/auth/login":
			var req struct {
				Username    string `json:"username"`
				DisplayName string `json:"display_name"`
			}
			if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req) != nil || strings.TrimSpace(req.Username) == "" {
				writeJSON(w, 400, M{"error": "请输入门户用户名"})
				return
			}
			uname := strings.TrimSpace(req.Username)
			u := &portalEndUser{
				ID:          sanitizeEndUserID(uname),
				Username:    uname,
				DisplayName: cmp.Or(strings.TrimSpace(req.DisplayName), uname),
				Role:        "end_user",
			}
			writePortalUserCookie(w, r, u)
			writeJSON(w, 200, M{"user": u})
			return
		case "POST /api/portal/auth/logout":
			writePortalUserCookie(w, r, nil)
			writeJSON(w, 200, M{"logged_out": true})
			return
		case "GET /api/portal/auth/me":
			u := readPortalUser(r)
			if u == nil {
				writeJSON(w, 401, M{"error": "未登录门户账号"})
				return
			}
			writeJSON(w, 200, M{"user": u, "guest_mode": false})
			return
		}

		// Authenticated Portal routes forward service API Key + independent X-End-User-Id.
		u := readPortalUser(r)
		if u == nil {
			writeJSON(w, 401, M{"error": "请先登录门户账号"})
			return
		}
		if strings.TrimSpace(s.cfg.ApexAPIKey) == "" {
			writeJSON(w, 503, M{"error": "服务端未配置 APEX_API_KEY"})
			return
		}
		auth := apexclient.ForwardAuth{
			EndUserID: u.ID,
			TenantID:  cmp.Or(strings.TrimSpace(r.Header.Get("X-Tenant-Id")), s.cfg.DefaultTenant),
			TraceID:   tid,
		}
		aid := cmp.Or(qv(r, "assistant_id"), qv(r, "agent_id"))
		switch r.Method + " " + pat {
		case "GET /api/portal/assistants":
			v, st, err := s.apex.ListAssistants(ctx, auth, s.apex.CanManage(ctx))
			writeRes(w, st, M{"assistants": v}, err)
		case "POST /api/portal/assistants", "PUT /api/portal/assistants/{id}":
			s.saveAssistant(w, r, auth, id)
		case "DELETE /api/portal/assistants/{id}":
			s.writeRPCProxy(w, func() (int, []byte, http.Header, error) { return s.apex.DeleteAssistant(ctx, auth, id) })
		case "GET /api/portal/assistants/{id}/sessions":
			s.writeRPCProxy(w, func() (int, []byte, http.Header, error) { return s.apex.ListSessions(ctx, auth, id) })
		case "GET /api/portal/assistants/{id}/messages":
			s.writeRPCProxy(w, func() (int, []byte, http.Header, error) {
				return s.apex.GetMessages(ctx, auth, id, qv(r, "session_id"))
			})
		case "POST /api/portal/assistants/{id}/chat":
			if b, err := io.ReadAll(io.LimitReader(r.Body, 2<<20)); err != nil {
				writeJSON(w, 400, M{"error": "读取消息失败"})
			} else {
				s.apex.StreamChat(ctx, auth, id, b, w)
			}
		case "POST /api/portal/runs/{id}/cancel":
			s.writeRPCProxy(w, func() (int, []byte, http.Header, error) { return s.apex.CancelRun(ctx, auth, id) })
		case "GET /api/portal/capabilities":
			v, err := s.apex.ListFriendlyCapabilities(ctx, auth)
			writeRes(w, 502, M{"capabilities": v}, err)
		case "GET /api/portal/teams":
			v, st, err := s.apex.ListTeams(ctx, auth)
			writeRes(w, st, M{"teams": v}, err)
		case "POST /api/portal/teams/{id}/run":
			var body map[string]any
			if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body) != nil {
				writeJSON(w, 400, M{"error": "请求格式错误"})
				return
			}
			s.writeRPCProxy(w, func() (int, []byte, http.Header, error) { return s.apex.RunTeam(ctx, auth, id, body) })
		case "GET /api/portal/teams/{id}/board":
			s.writeRPCProxy(w, func() (int, []byte, http.Header, error) { return s.apex.GetTeamBoard(ctx, auth, id) })
		case "GET /api/portal/artifacts/download":
			if key := qv(r, "key"); key == "" {
				writeJSON(w, 400, M{"error": "缺少文件标识"})
			} else {
				s.apex.DownloadArtifact(ctx, auth, key, w)
			}
		case "GET /api/portal/observability/stats":
			v, st, err := s.apex.GetRunStats(ctx, auth, aid, qv(r, "range"))
			writeRes(w, st, M{"stats": v, "portal_metrics": s.metrics.Snapshot()}, err)
		case "GET /api/portal/observability/runs":
			v, st, err := s.apex.ListRuns(ctx, auth, apexclient.PortalRunFilter{AssistantID: aid, SessionID: qv(r, "session_id"), Source: qv(r, "source"), Status: qv(r, "status"), TraceID: qv(r, "trace_id"), Query: qv(r, "q"), Limit: qi(r, "limit"), Offset: qi(r, "offset")})
			writeRes(w, st, v, err)
		case "GET /api/portal/observability/runs/{id}/trace":
			v, st, err := s.apex.GetRunTrace(ctx, auth, id)
			writeRes(w, st, v, err)
		case "GET /api/portal/observability/sessions":
			v, st, err := s.apex.ListGlobalSessions(ctx, auth, aid, qv(r, "q"), qi(r, "limit"))
			writeRes(w, st, M{"sessions": v}, err)
		default:
			writeJSON(w, 404, M{"error": "endpoint not found"})
		}
	}))
}
func (s *Server) saveAssistant(w http.ResponseWriter, r *http.Request, auth apexclient.ForwardAuth, id string) {
	var in apexclient.SaveAssistantInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil {
		writeJSON(w, 400, M{"error": "请求格式错误: " + err.Error()})
	} else if strings.TrimSpace(in.Name) == "" {
		writeJSON(w, 400, M{"error": "请填写助手名称"})
	} else {
		in.ID = cmp.Or(in.ID, id)
		v, st, err := s.apex.SaveAssistant(r.Context(), auth, in)
		writeRes(w, st, v, err)
	}
}
func (s *Server) writeRPCProxy(w http.ResponseWriter, fn func() (int, []byte, http.Header, error)) {
	st, raw, _, err := fn()
	if err != nil {
		writeJSON(w, 502, M{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(st)
	_, _ = w.Write(raw) //nolint:gosec // JSON API proxy response with nosniff header
}
func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if r.Method != "GET" && r.Method != "HEAD" {
		writeJSON(w, 405, M{"error": "method not allowed"})
	} else if s.webFS == nil {
		writeJSON(w, 503, M{"error": "portal frontend bundle not embedded"})
	} else if info, err := fs.Stat(s.webFS, clean); clean != "" && err == nil && !info.IsDir() {
		if strings.HasPrefix(clean, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.FileServerFS(s.webFS).ServeHTTP(w, r)
	} else if b, err := fs.ReadFile(s.webFS, "index.html"); err != nil {
		writeJSON(w, 404, M{"error": "index.html not found"})
	} else {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	}
}
func qv(r *http.Request, k string) string { return strings.TrimSpace(r.URL.Query().Get(k)) }
func qi(r *http.Request, k string) int    { n, _ := strconv.Atoi(qv(r, k)); return n }
func writeRes(w http.ResponseWriter, st int, v any, err error) {
	if err != nil {
		writeJSON(w, st, M{"error": err.Error()})
	} else {
		writeJSON(w, 200, v)
	}
}
func writeJSON(w http.ResponseWriter, st int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(st)
	_ = json.NewEncoder(w).Encode(v)
}
