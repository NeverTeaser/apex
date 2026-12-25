package domain

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

type ctxKey uint8

const (
	ckPrincipal ctxKey = iota + 1
	ckTenant
	ckTrace
	ckEndUser
	ckClientIP
)

var endUserIDRegexp = regexp.MustCompile(`^[a-zA-Z0-9._:@/+=|-]{1,128}$`)

func NormalizeEndUserID(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if !endUserIDRegexp.MatchString(s) {
		return "", fmt.Errorf("%w: X-End-User-Id must be 1-128 chars of [a-zA-Z0-9._:@/+=|-]", ErrInvalidArgument)
	}
	return s, nil
}

func ctxStr(ctx context.Context, k ctxKey) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(k).(string)
	return strings.TrimSpace(v)
}

func WithAuthPrincipal(ctx context.Context, p AuthPrincipal) context.Context {
	return context.WithValue(ctx, ckPrincipal, p)
}
func AuthPrincipalFrom(ctx context.Context) (AuthPrincipal, bool) {
	if ctx == nil {
		return AuthPrincipal{}, false
	}
	p, ok := ctx.Value(ckPrincipal).(AuthPrincipal)
	return p, ok
}
func WithActiveTenant(ctx context.Context, slug string) context.Context {
	return context.WithValue(ctx, ckTenant, strings.TrimSpace(slug))
}
func ActiveTenantFrom(ctx context.Context) string { return ctxStr(ctx, ckTenant) }
func WithTraceID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ckTrace, strings.TrimSpace(id))
}
func TraceIDFrom(ctx context.Context) string { return ctxStr(ctx, ckTrace) }
func WithEndUserID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ckEndUser, strings.TrimSpace(id))
}
func EndUserIDFrom(ctx context.Context) string { return ctxStr(ctx, ckEndUser) }
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, ckClientIP, strings.TrimSpace(ip))
}
func ClientIPFrom(ctx context.Context) string { return ctxStr(ctx, ckClientIP) }

func CallerIdentityFrom(ctx context.Context) (string, string, string) {
	p, ok := AuthPrincipalFrom(ctx)
	if !ok {
		return "system", "", "system"
	}
	if p.AuthType == "api_key" {
		name := strings.TrimSpace(p.KeyName)
		if name == "" {
			name = p.KeyPrefix
		}
		if name == "" {
			name = p.KeyID
		}
		if p.KeyPrefix != "" && !strings.Contains(name, p.KeyPrefix) {
			name += " (" + p.KeyPrefix + ")"
		}
		return "api_key", p.KeyID, name
	}
	name := strings.TrimSpace(p.User.Username)
	if name == "" {
		name = p.User.DisplayName
	}
	return "user", p.User.ID, name
}

func IsAdmin(ctx context.Context) bool {
	p, ok := AuthPrincipalFrom(ctx)
	if !ok {
		return true
	}
	if p.User.Role != "admin" {
		return false
	}
	if p.AuthType == "trigger" {
		return false
	}
	return p.AuthType != "api_key" || (p.TenantID == "" && PrincipalHasScope(p, "*") && PrincipalAllowsAllAgents(p))
}

func IsPlatformAdmin(ctx context.Context) bool {
	p, ok := AuthPrincipalFrom(ctx)
	return !ok || p.User.Role == "admin"
}

func PrincipalHasScope(p AuthPrincipal, want string) bool {
	want = strings.ToLower(strings.TrimSpace(want))
	for _, sc := range p.Scopes {
		s := strings.ToLower(strings.TrimSpace(sc))
		if s == "*" || s == want || (want == "invoke" && s == "manage") {
			return true
		}
	}
	return false
}

func PrincipalAllowsAllAgents(p AuthPrincipal) bool {
	if (p.AuthType != "api_key" && p.AuthType != "trigger") || len(p.AllowedAgents) == 0 {
		return true
	}
	for _, a := range p.AllowedAgents {
		if strings.TrimSpace(a) == "*" {
			return true
		}
	}
	return false
}

func PrincipalAllowsAgent(p AuthPrincipal, taskName string) bool {
	if PrincipalAllowsAllAgents(p) {
		return true
	}
	target := strings.TrimSpace(taskName)
	if target == "" {
		return false
	}
	for _, a := range p.AllowedAgents {
		if strings.EqualFold(strings.TrimSpace(a), target) {
			return true
		}
	}
	return false
}

func OwnerFromContext(ctx context.Context) (string, string) {
	p, ok := AuthPrincipalFrom(ctx)
	if !ok {
		return "", ""
	}
	return p.User.ID, p.User.Username
}

func CanAccessOwner(ctx context.Context, ownerID string) bool {
	if IsAdmin(ctx) {
		return true
	}
	p, ok := AuthPrincipalFrom(ctx)
	return !ok || (ownerID != "" && ownerID == p.User.ID)
}
