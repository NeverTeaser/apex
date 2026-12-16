package domain

import (
	"context"
	"testing"
)

func TestContextValuesAndNilSafety(t *testing.T) {
	var nilCtx context.Context
	if _, ok := AuthPrincipalFrom(nilCtx); ok || ActiveTenantFrom(nilCtx) != "" || TraceIDFrom(nilCtx) != "" {
		t.Fatal("nil context should return empty values")
	}
	ctx := WithTraceID(WithActiveTenant(context.Background(), "  tenant-a  "), "  tr-123  ")
	if ActiveTenantFrom(ctx) != "tenant-a" || TraceIDFrom(ctx) != "tr-123" {
		t.Fatalf("got tenant=%q trace=%q", ActiveTenantFrom(ctx), TraceIDFrom(ctx))
	}
}

func TestCallerIdentityFrom(t *testing.T) {
	bg := context.Background()
	for _, tc := range []struct {
		ctx           context.Context
		typ, id, name string
	}{
		{bg, "system", "", "system"},
		{WithAuthPrincipal(bg, AuthPrincipal{AuthType: "session", User: User{ID: "u-1", Username: "alice", DisplayName: "Alice", Role: "member"}}), "user", "u-1", "alice"},
		{WithAuthPrincipal(bg, AuthPrincipal{AuthType: "session", User: User{ID: "u-2", DisplayName: "Bob Display"}}), "user", "u-2", "Bob Display"},
		{WithAuthPrincipal(bg, AuthPrincipal{AuthType: "api_key", KeyID: "k-1", KeyName: "CI Bot", KeyPrefix: "axk_1234"}), "api_key", "k-1", "CI Bot (axk_1234)"},
		{WithAuthPrincipal(bg, AuthPrincipal{AuthType: "api_key", KeyID: "k-2", KeyPrefix: "axk_9999"}), "api_key", "k-2", "axk_9999"},
		{WithAuthPrincipal(bg, AuthPrincipal{AuthType: "api_key", KeyID: "k-3"}), "api_key", "k-3", "k-3"},
	} {
		if typ, id, name := CallerIdentityFrom(tc.ctx); typ != tc.typ || id != tc.id || name != tc.name {
			t.Fatalf("got (%q,%q,%q), want (%q,%q,%q)", typ, id, name, tc.typ, tc.id, tc.name)
		}
	}
}

func TestAdminScopesAndAgentAllowlist(t *testing.T) {
	bg := context.Background()
	fullAdmin := WithAuthPrincipal(bg, AuthPrincipal{AuthType: "session", User: User{ID: "admin-1", Username: "root", Role: "admin"}, Scopes: []string{"*"}})
	narrowAdminKey := WithAuthPrincipal(bg, AuthPrincipal{AuthType: "api_key", User: User{ID: "admin-1", Username: "root", Role: "admin"}, TenantID: "tenant-x", Scopes: []string{"invoke"}, AllowedAgents: []string{"agent-a"}})
	wideAdminKey := WithAuthPrincipal(bg, AuthPrincipal{AuthType: "api_key", User: User{ID: "admin-1", Role: "admin"}, Scopes: []string{"*"}, AllowedAgents: []string{"*"}})
	if !IsAdmin(bg) || !IsPlatformAdmin(bg) || !IsAdmin(fullAdmin) || !IsPlatformAdmin(fullAdmin) || IsAdmin(narrowAdminKey) || !IsPlatformAdmin(narrowAdminKey) || !IsAdmin(wideAdminKey) {
		t.Fatal("admin capability matrix failed")
	}
	pManage := AuthPrincipal{Scopes: []string{"manage"}}
	if !PrincipalHasScope(pManage, "manage") || !PrincipalHasScope(pManage, "invoke") || PrincipalHasScope(pManage, "admin") || !PrincipalHasScope(AuthPrincipal{Scopes: []string{"*"}}, "anything") {
		t.Fatal("scope checks failed")
	}
	pRes := AuthPrincipal{AuthType: "api_key", AllowedAgents: []string{"Agent-Alpha", "agent-beta"}}
	if PrincipalAllowsAllAgents(pRes) || !PrincipalAllowsAgent(pRes, "agent-alpha") || !PrincipalAllowsAgent(pRes, "AGENT-BETA") || PrincipalAllowsAgent(pRes, "agent-gamma") || PrincipalAllowsAgent(pRes, "") || !PrincipalAllowsAllAgents(AuthPrincipal{AuthType: "session", AllowedAgents: []string{"only-one"}}) {
		t.Fatal("agent allowlist checks failed")
	}
}

func TestOwnerAndCanAccessOwner(t *testing.T) {
	bg := context.Background()
	if uid, uname := OwnerFromContext(bg); uid != "" || uname != "" || !CanAccessOwner(bg, "anyone") {
		t.Fatal("empty context owner check failed")
	}
	memberCtx := WithAuthPrincipal(bg, AuthPrincipal{AuthType: "session", User: User{ID: "u-10", Username: "dev1", Role: "member"}})
	if uid, uname := OwnerFromContext(memberCtx); uid != "u-10" || uname != "dev1" || !CanAccessOwner(memberCtx, "u-10") || CanAccessOwner(memberCtx, "u-other") || CanAccessOwner(memberCtx, "") {
		t.Fatal("member owner check failed")
	}
}

func TestEndUserIDContextAndNormalization(t *testing.T) {
	var nilCtx context.Context
	if EndUserIDFrom(nilCtx) != "" || EndUserIDFrom(WithEndUserID(context.Background(), "  alice@corp.com  ")) != "alice@corp.com" {
		t.Fatal("EndUserIDFrom check failed")
	}
	for _, valid := range []string{"", "u_1001", "alice@corp.com", "auth0|507f1f77bcf86cd799439011", "org/user:42+test=1"} {
		if _, err := NormalizeEndUserID(valid); err != nil {
			t.Fatalf("expected %q valid: %v", valid, err)
		}
	}
	for _, invalid := range []string{"bad user", "user\nid", "user;drop"} {
		if _, err := NormalizeEndUserID(invalid); err == nil {
			t.Fatalf("expected %q invalid", invalid)
		}
	}
}
