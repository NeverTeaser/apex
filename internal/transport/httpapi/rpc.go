package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

// rpcErrorObj is the uniform machine-readable error payload returned by /rpc/v1/*.
type rpcErrorObj struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// rpcEnvelope is the uniform JSON response wrapper for non-streaming /rpc/v1/* calls.
type rpcEnvelope struct {
	OK        bool         `json:"ok"`
	RequestID string       `json:"request_id,omitempty"`
	Data      any          `json:"data,omitempty"`
	Error     *rpcErrorObj `json:"error,omitempty"`
}

// rpcScopeMeta allows callers to pass tenant / end_user_id directly inside the JSON body
// instead of splitting them into HTTP headers.
type rpcScopeMeta struct {
	Tenant    string `json:"tenant,omitempty" doc:"目标租户空间标识，留空默认使用当前空间"`
	Atespace  string `json:"atespace,omitempty" doc:"tenant 别名，兼容 AX Atespace 字段"`
	EndUserID string `json:"end_user_id,omitempty" doc:"终端用户标识，仅 API Key 后端代理调用可用"`
}

type rpcMethodMeta struct {
	Method       string         `json:"method"`
	Group        string         `json:"group"`
	Scope        string         `json:"scope"`
	Streaming    bool           `json:"streaming"`
	SummaryZH    string         `json:"summary_zh"`
	SummaryEN    string         `json:"summary_en"`
	DescZH       string         `json:"description_zh,omitempty"`
	DescEN       string         `json:"description_en,omitempty"`
	InputSchema  map[string]any `json:"input_schema"`
	OutputSchema map[string]any `json:"output_schema"`
	Example      any            `json:"example,omitempty"`
	handler      http.HandlerFunc
}

type rpcRegistry struct {
	methods       map[string]*rpcMethodMeta
	ordered       []*rpcMethodMeta
	openAPIEnJSON []byte
	openAPIZhJSON []byte
	catalogZhJSON []byte
	catalogEnJSON []byte
}

func newRPCRegistry(s *Server) *rpcRegistry {
	reg := &rpcRegistry{methods: make(map[string]*rpcMethodMeta)}
	s.registerRPCMethods(reg)
	brand := "Apex"
	if s != nil && s.svc != nil {
		brand = s.svc.BrandName()
	}
	reg.openAPIEnJSON, _ = json.Marshal(reg.buildOpenAPI("en", brand))
	reg.openAPIZhJSON, _ = json.Marshal(reg.buildOpenAPI("zh", brand))
	reg.catalogZhJSON, _ = json.Marshal(reg.buildCatalog(true))
	reg.catalogEnJSON, _ = json.Marshal(reg.buildCatalog(false))
	return reg
}

func (reg *rpcRegistry) buildCatalog(isZH bool) map[string]any {
	methods := make([]rpcMethodMeta, 0, len(reg.ordered))
	for _, m := range reg.ordered {
		item := *m
		item.InputSchema = localizeSchema(m.InputSchema, isZH)
		if !m.Streaming {
			outSchema := m.OutputSchema
			if override := rpcOutputSchemaOverride(m.Method); override != nil {
				outSchema = override
			}
			item.OutputSchema = localizeSchema(outSchema, isZH)
		}
		methods = append(methods, item)
	}
	return map[string]any{
		"version":  "v1",
		"protocol": "action-json-rpc",
		"base":     "/rpc/v1",
		"methods":  methods,
	}
}

func (reg *rpcRegistry) isInvokeMethod(path string) bool {
	name := strings.TrimPrefix(path, "/rpc/v1/")
	if name == "" || strings.Contains(name, "/") {
		return false
	}
	m, ok := reg.methods[name]
	if !ok {
		return false
	}
	switch m.Scope {
	case "invoke", "sandbox:exec", "files:read", "files:write", "files:upload":
		return true
	default:
		return false
	}
}

func (reg *rpcRegistry) allowsScopes(path string, scopes []string) bool {
	name := strings.TrimPrefix(path, "/rpc/v1/")
	if name == "" || strings.Contains(name, "/") {
		return false
	}
	m, ok := reg.methods[name]
	if !ok {
		return false
	}
	switch m.Scope {
	case "public":
		return true
	case "invoke":
		return hasScope(scopes, "invoke")
	case "sandbox:exec":
		return hasScope(scopes, "sandbox:exec") || hasScope(scopes, "invoke")
	case "files:read":
		return hasScope(scopes, "files:read") || hasScope(scopes, "files:write") || hasScope(scopes, "sandbox:exec") || hasScope(scopes, "invoke")
	case "files:write":
		return hasScope(scopes, "files:write") || hasScope(scopes, "invoke")
	case "files:upload":
		return hasScope(scopes, "files:write") || hasScope(scopes, "sandbox:exec") || hasScope(scopes, "invoke")
	case "sandbox:admin":
		return hasScope(scopes, "sandbox:admin")
	default:
		return false
	}
}

func (reg *rpcRegistry) isPublicMethod(path string) bool {
	name := strings.TrimPrefix(path, "/rpc/v1/")
	if name == "" || strings.Contains(name, "/") {
		return false
	}
	m, ok := reg.methods[name]
	return ok && m.Scope == "public"
}

func rpcErrorCodeAndStatus(err error) (int, string) {
	switch {
	case errors.Is(err, domain.ErrInvalidArgument):
		return http.StatusBadRequest, "invalid_argument"
	case errors.Is(err, domain.ErrUnauthorized):
		return http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, domain.ErrForbidden):
		return http.StatusForbidden, "forbidden"
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, domain.ErrConflict):
		return http.StatusConflict, "conflict"
	case errors.Is(err, domain.ErrRateLimited):
		return http.StatusTooManyRequests, "rate_limited"
	case errors.Is(err, domain.ErrQuotaExceeded):
		return http.StatusTooManyRequests, "quota_exceeded"
	case errors.Is(err, domain.ErrTimeout):
		return http.StatusGatewayTimeout, "timeout"
	case errors.Is(err, domain.ErrUnavailable):
		return http.StatusServiceUnavailable, "unavailable"
	case errors.Is(err, domain.ErrUpstream):
		return http.StatusBadGateway, "upstream_error"
	default:
		return http.StatusInternalServerError, "internal_error"
	}
}

func writeRPCError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, rpcEnvelope{
		OK:        false,
		RequestID: w.Header().Get("X-Request-ID"),
		Error:     &rpcErrorObj{Code: code, Message: msg},
	})
}

func writeRPCDomainError(w http.ResponseWriter, err error) {
	status, code := rpcErrorCodeAndStatus(err)
	if errors.Is(err, domain.ErrRateLimited) && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", "60")
	}
	writeRPCError(w, status, code, err.Error())
}

// applyRPCBodyScope applies optional tenant / end_user_id fields from the RPC JSON body
// while preserving the exact same security invariants enforced by router middleware.
func (s *Server) applyRPCBodyScope(w http.ResponseWriter, r *http.Request, raw []byte) (*http.Request, string, bool) {
	var scope rpcScopeMeta
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &scope)
	}
	ctx := r.Context()
	tenant := strings.TrimSpace(scope.Tenant)
	if tenant == "" {
		tenant = strings.TrimSpace(scope.Atespace)
	}
	prevTenant := domain.ActiveTenantFrom(ctx)
	if tenant != "" {
		if p, ok := principalFrom(ctx); ok && p.AuthType == "api_key" && p.TenantID != "" && !strings.EqualFold(tenant, p.TenantID) {
			writeRPCError(w, http.StatusForbidden, "forbidden", "当前 API Key 仅限租户空间 "+p.TenantID+" 使用")
			return r, "", false
		}
		ctx = domain.WithActiveTenant(ctx, tenant)
		// Enforce target-tenant rate limit when JSON body overrides the header/query tenant.
		if s.svc != nil && !strings.EqualFold(tenant, prevTenant) {
			if lim, rem, retryAfter, rlErr := s.svc.CheckRateLimit(ctx, tenant); lim > 0 {
				w.Header().Set("X-RateLimit-Limit", strconv.Itoa(lim))
				w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(rem))
				if rlErr != nil {
					w.Header().Set("Retry-After", strconv.Itoa(max(1, retryAfter)))
					writeRPCDomainError(w, rlErr)
					return r, "", false
				}
			}
		}
	}
	if rawEU := strings.TrimSpace(scope.EndUserID); rawEU != "" {
		if p, ok := principalFrom(ctx); ok && p.AuthType != "api_key" {
			writeRPCError(w, http.StatusForbidden, "forbidden", "end_user_id is only allowed for API Key authenticated backend callers")
			return r, "", false
		}
		eu, err := domain.NormalizeEndUserID(rawEU)
		if err != nil {
			writeRPCDomainError(w, err)
			return r, "", false
		}
		if headerEU := domain.EndUserIDFrom(ctx); headerEU != "" && headerEU != eu {
			writeRPCError(w, http.StatusForbidden, "forbidden", "end_user_id conflicts with X-End-User-Id header")
			return r, "", false
		}
		ctx = domain.WithEndUserID(ctx, eu)
		w.Header().Set("X-End-User-Id", eu)
	}
	r = r.WithContext(ctx)
	ns := domain.ActiveTenantFrom(ctx)
	if ns == "" {
		ns = s.atespaceOf(r)
	}
	if ns == "" {
		ns = s.svc.Config().DefaultAtespace
	}
	return r, ns, true
}

func readRPCBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8*1024*1024))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeRPCError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 8 MiB limit")
			return nil, false
		}
		writeRPCError(w, http.StatusBadRequest, "invalid_argument", "failed to read request body: "+err.Error())
		return nil, false
	}
	return bytes.TrimSpace(raw), true
}

type rpcMetaInput struct {
	Method    string
	Group     string
	Scope     string
	SummaryZH string
	SummaryEN string
	DescZH    string
	DescEN    string
	Example   any
}

func rpcRegister[Req any, Resp any](
	reg *rpcRegistry,
	s *Server,
	meta rpcMetaInput,
	fn func(ctx context.Context, ns string, req Req) (Resp, error),
) {
	var zeroReq Req
	var zeroResp Resp
	entry := &rpcMethodMeta{
		Method:       meta.Method,
		Group:        meta.Group,
		Scope:        meta.Scope,
		Streaming:    false,
		SummaryZH:    meta.SummaryZH,
		SummaryEN:    meta.SummaryEN,
		DescZH:       meta.DescZH,
		DescEN:       meta.DescEN,
		InputSchema:  buildJSONSchema(reflect.TypeOf(zeroReq)),
		OutputSchema: buildJSONSchema(reflect.TypeOf(zeroResp)),
		Example:      meta.Example,
	}
	entry.handler = func(w http.ResponseWriter, r *http.Request) {
		raw, ok := readRPCBody(w, r)
		if !ok {
			return
		}
		r, ns, ok := s.applyRPCBodyScope(w, r, raw)
		if !ok {
			return
		}
		var req Req
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeRPCError(w, http.StatusBadRequest, "invalid_argument", "invalid JSON: "+err.Error())
				return
			}
		}
		res, err := fn(r.Context(), ns, req)
		if err != nil {
			writeRPCDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, rpcEnvelope{OK: true, RequestID: w.Header().Get("X-Request-ID"), Data: res})
	}
	reg.methods[meta.Method] = entry
	reg.ordered = append(reg.ordered, entry)
}

func rpcRegisterHTTP[Req any, Resp any](
	reg *rpcRegistry,
	s *Server,
	meta rpcMetaInput,
	fn func(w http.ResponseWriter, r *http.Request, ns string, req Req) (Resp, error),
) {
	var zeroReq Req
	var zeroResp Resp
	entry := &rpcMethodMeta{
		Method:       meta.Method,
		Group:        meta.Group,
		Scope:        meta.Scope,
		Streaming:    false,
		SummaryZH:    meta.SummaryZH,
		SummaryEN:    meta.SummaryEN,
		DescZH:       meta.DescZH,
		DescEN:       meta.DescEN,
		InputSchema:  buildJSONSchema(reflect.TypeOf(zeroReq)),
		OutputSchema: buildJSONSchema(reflect.TypeOf(zeroResp)),
		Example:      meta.Example,
	}
	entry.handler = func(w http.ResponseWriter, r *http.Request) {
		raw, ok := readRPCBody(w, r)
		if !ok {
			return
		}
		r, ns, ok := s.applyRPCBodyScope(w, r, raw)
		if !ok {
			return
		}
		var req Req
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeRPCError(w, http.StatusBadRequest, "invalid_argument", "invalid JSON: "+err.Error())
				return
			}
		}
		res, err := fn(w, r, ns, req)
		if err != nil {
			writeRPCDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, rpcEnvelope{OK: true, RequestID: w.Header().Get("X-Request-ID"), Data: res})
	}
	reg.methods[meta.Method] = entry
	reg.ordered = append(reg.ordered, entry)
}

func rpcRegisterStream[Req any](
	reg *rpcRegistry,
	s *Server,
	meta rpcMetaInput,
	fn func(w http.ResponseWriter, r *http.Request, ns string, req Req),
) {
	var zeroReq Req
	entry := &rpcMethodMeta{
		Method:       meta.Method,
		Group:        meta.Group,
		Scope:        meta.Scope,
		Streaming:    true,
		SummaryZH:    meta.SummaryZH,
		SummaryEN:    meta.SummaryEN,
		DescZH:       meta.DescZH,
		DescEN:       meta.DescEN,
		InputSchema:  buildJSONSchema(reflect.TypeOf(zeroReq)),
		OutputSchema: map[string]any{"type": "string", "format": "text/event-stream"},
		Example:      meta.Example,
	}
	entry.handler = func(w http.ResponseWriter, r *http.Request) {
		raw, ok := readRPCBody(w, r)
		if !ok {
			return
		}
		r, ns, ok := s.applyRPCBodyScope(w, r, raw)
		if !ok {
			return
		}
		var req Req
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeRPCError(w, http.StatusBadRequest, "invalid_argument", "invalid JSON: "+err.Error())
				return
			}
		}
		fn(w, r, ns, req)
	}
	reg.methods[meta.Method] = entry
	reg.ordered = append(reg.ordered, entry)
}

func (reg *rpcRegistry) mount(mux *http.ServeMux, s *Server) {
	mux.HandleFunc("GET /rpc/v1/catalog", func(w http.ResponseWriter, r *http.Request) {
		lang := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("lang")))
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.WriteHeader(http.StatusOK)
		if strings.HasPrefix(lang, "en") {
			_, _ = w.Write(reg.catalogEnJSON)
			return
		}
		_, _ = w.Write(reg.catalogZhJSON)
	})
	mux.HandleFunc("GET /rpc/v1/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		lang := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("lang")))
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.WriteHeader(http.StatusOK)
		if strings.HasPrefix(lang, "en") {
			_, _ = w.Write(reg.openAPIEnJSON)
			return
		}
		_, _ = w.Write(reg.openAPIZhJSON)
	})
	mux.HandleFunc("GET /rpc/v1/docs", s.handleGetRPCDocs)
	mux.HandleFunc("GET /rpc/v1/docs/", s.handleGetRPCDocs)
	mux.HandleFunc("GET /rpc/v1/docs/scalar.js", s.handleGetScalarJS)
	mux.HandleFunc("GET /rpc/v1/docs/agent-skill.zip", s.handleGetAgentSkillZip)
	mux.HandleFunc("GET /rpc/v1/docs/agent-skill/SKILL.md", s.handleGetAgentSkillMarkdown)
	for _, m := range reg.ordered {
		mux.HandleFunc("POST /rpc/v1/"+m.Method, m.handler)
	}
}

const rpcDocsHTML = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"/><meta name="viewport" content="width=device-width,initial-scale=1"/><title>__BRAND_HTML__ JSON-RPC v1 Docs</title><style>html,body{margin:0;padding:0;height:100%;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,Arial,sans-serif}.apex-lang-bar{position:fixed;top:12px;right:16px;z-index:9999;display:inline-flex;align-items:center;gap:4px;padding:3px;border-radius:8px;background:rgba(255,255,255,.92);border:1px solid rgba(148,163,184,.35);box-shadow:0 2px 8px rgba(15,23,42,.08);backdrop-filter:blur(8px);font-size:12px}.apex-lang-bar.dark{background:rgba(24,24,27,.92);border-color:rgba(63,63,70,.8)}.apex-lang-btn{border:0;background:transparent;color:#64748b;padding:4px 10px;border-radius:6px;cursor:pointer;font-weight:500;font-size:12px;line-height:1.2}.apex-lang-bar.dark .apex-lang-btn{color:#a1a1aa}.apex-lang-btn.active{background:#2563eb;color:#fff!important}</style></head><body><div id="apex-lang-bar" class="apex-lang-bar" role="group" aria-label="RPC Docs Language"><button id="btn-zh" type="button" class="apex-lang-btn">中文</button><button id="btn-en" type="button" class="apex-lang-btn">English</button></div><div id="app"></div><script src="docs/scalar.js"></script><script>(function(){var bn=__BRAND_JS__,p=new URLSearchParams(location.search),tp=p.get('theme'),dk=tp==='dark'||(tp!=='light'&&matchMedia&&matchMedia('(prefers-color-scheme: dark)').matches),rl=(p.get('lang')||(navigator.language||'').toLowerCase()),lg=rl.indexOf('en')===0?'en':'zh',bp=location.pathname.replace(/\/rpc\/v1\/docs\/?$/,''),su=bp+'/rpc/v1/openapi.json?lang='+lg,sv=location.origin+bp,bar=document.getElementById('apex-lang-bar');if(p.get('embed')==='1'||window.self!==window.top){bar.style.display='none';}if(dk)bar.classList.add('dark');document.getElementById(lg==='zh'?'btn-zh':'btn-en').classList.add('active');document.title=lg==='zh'?bn+' Action JSON-RPC v1 文档':bn+' Action JSON-RPC v1 Docs';function sw(n){if(n===lg)return;p.set('lang',n);location.search=p.toString();}document.getElementById('btn-zh').addEventListener('click',function(){sw('zh');});document.getElementById('btn-en').addEventListener('click',function(){sw('en');});Scalar.createApiReference('#app',{url:su,servers:[{url:sv,description:lg==='zh'?'当前 '+bn+' 服务':'Current '+bn+' Server'}],darkMode:dk,withDefaultFonts:false,hideDownloadButton:false,hideModels:false,defaultOpenAllTags:false,authentication:{preferredSecurityScheme:'BearerAPIKey'}});})();</script></body></html>`

func (s *Server) handleGetRPCDocs(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/docs/") {
		target := "../docs"
		if q := r.URL.Query().Encode(); q != "" {
			target += "?" + q
		}
		http.Redirect(w, r, target, http.StatusMovedPermanently) //nolint:gosec // relative same-origin redirect to ../docs
		return
	}
	brand := "Apex"
	if s != nil && s.svc != nil {
		brand = s.svc.BrandName()
	}
	jsBrand, _ := json.Marshal(brand)
	page := strings.ReplaceAll(rpcDocsHTML, "__BRAND_HTML__", html.EscapeString(brand))
	page = strings.ReplaceAll(page, "__BRAND_JS__", string(jsBrand))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, page)
}
