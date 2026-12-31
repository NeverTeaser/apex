package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

const sessionCookieName = "ka_session"

func withPrincipal(ctx context.Context, p domain.AuthPrincipal) context.Context {
	return domain.WithAuthPrincipal(ctx, p)
}
func principalFrom(ctx context.Context) (domain.AuthPrincipal, bool) {
	return domain.AuthPrincipalFrom(ctx)
}
func extractAPIKey(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if xk := strings.TrimSpace(r.Header.Get("X-API-Key")); xk != "" {
		return xk
	}
	if r.Method == http.MethodGet && r.URL.Path == "/rpc/v1/files/artifacts/download" {
		return strings.TrimSpace(r.URL.Query().Get("api_key"))
	}
	return ""
}
func (s *Server) authenticateRequest(r *http.Request) (*domain.AuthPrincipal, error) {
	if rawKey := extractAPIKey(r); rawKey != "" {
		return s.svc.AuthenticateAPIKey(r.Context(), rawKey)
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		return s.svc.AuthenticateSession(r.Context(), c.Value)
	}
	return nil, domain.ErrUnauthorized
}
func hasScope(scopes []string, target string) bool {
	return slices.Contains(scopes, "*") || slices.Contains(scopes, target)
}
func isInvokeAllowedRoute(method, p string) bool {
	switch method {
	case http.MethodGet:
		return p == "/rpc/v1/files/artifacts/download" || p == "/v1/models"
	case http.MethodPost:
		return p == "/v1/chat/completions" || p == "/rpc/v1/files/upload" || p == "/rpc/v1/sandbox/files/upload"
	}
	return false
}
func isScopedRouteAllowed(method, p string, scopes []string) bool {
	if hasScope(scopes, "invoke") && isInvokeAllowedRoute(method, p) {
		return true
	}
	switch method {
	case http.MethodGet:
		if p == "/rpc/v1/files/artifacts/download" {
			return hasScope(scopes, "files:read") || hasScope(scopes, "files:write") || hasScope(scopes, "sandbox:exec")
		}
	case http.MethodPost:
		if p == "/rpc/v1/sandbox/files/upload" {
			return hasScope(scopes, "files:write") || hasScope(scopes, "sandbox:exec")
		}
	}
	return false
}
func (s *Server) isPublicAPIPath(method, p string) bool {
	if method == http.MethodGet {
		switch p {
		case "/rpc/v1/catalog", "/rpc/v1/openapi.json", "/rpc/v1/docs", "/rpc/v1/docs/", "/rpc/v1/docs/scalar.js", "/rpc/v1/docs/agent-skill.zip", "/rpc/v1/docs/agent-skill/SKILL.md":
			return true
		}
	}
	return false
}
func isHTTPSRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
