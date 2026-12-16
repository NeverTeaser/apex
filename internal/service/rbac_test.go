package service

import (
	"context"
	"errors"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestResolveBundleTargetDir(t *testing.T) {
	for _, tc := range []struct {
		raw, stored, dest string
		wantErr           bool
	}{
		{"", "", "/workspace", false}, {"/workspace", "", "/workspace", false}, {"/workspace/", "", "/workspace", false},
		{"src/config", "src/config", "/workspace/src/config", false}, {"/workspace/data/reports", "/workspace/data/reports", "/workspace/data/reports", false},
		{"/opt/models", "/opt/models", "/opt/models", false}, {"/root/.omp/skills", "/root/.omp/skills", "/root/.omp/skills", false},
		{"/", "", "", true}, {"../etc", "", "", true}, {"/workspace/../etc", "", "", true},
		{"/bin", "", "", true}, {"/bin/custom", "", "", true}, {"/workspace/.ax/bin", "", "", true}, {".ax/secret", "", "", true},
	} {
		stored, dest, err := ResolveBundleTargetDir(tc.raw)
		if (err != nil) != tc.wantErr || (!tc.wantErr && (stored != tc.stored || dest != tc.dest)) {
			t.Errorf("ResolveBundleTargetDir(%q)=(%q,%q,%v) want (%q,%q,err=%v)", tc.raw, stored, dest, err, tc.stored, tc.dest, tc.wantErr)
		}
	}
}

func TestOwnerAccessHelpers(t *testing.T) {
	bg := context.Background()
	adminCtx := domain.WithAuthPrincipal(bg, domain.AuthPrincipal{User: domain.User{ID: "usr-admin", Username: "admin", Role: "admin"}})
	memberCtx := domain.WithAuthPrincipal(bg, domain.AuthPrincipal{User: domain.User{ID: "usr-alice", Username: "alice", Role: "member"}})
	if !domain.IsAdmin(bg) || !domain.CanAccessOwner(bg, "usr-a") || !domain.IsAdmin(adminCtx) || !domain.CanAccessOwner(adminCtx, "usr-other") || !domain.CanAccessOwner(adminCtx, "") ||
		domain.IsAdmin(memberCtx) || !domain.CanAccessOwner(memberCtx, "usr-alice") || domain.CanAccessOwner(memberCtx, "usr-bob") || domain.CanAccessOwner(memberCtx, "") {
		t.Fatal("owner access matrix failed")
	}
}

func TestTenantRBACAndScopedAPIKeyEnforcement(t *testing.T) {
	meta := testutil.NewMemMeta()
	meta.Tenants = map[string]domain.Tenant{"default": {ID: "default", Slug: "default", IsDefault: true}, "team-infra": {ID: "team-infra", Slug: "team-infra"}, "team-qa": {ID: "team-qa", Slug: "team-qa"}}
	meta.Members = map[string]domain.TenantMember{"team-infra:usr-dev": {TenantID: "team-infra", UserID: "usr-dev", Role: "developer"}, "team-infra:usr-caller": {TenantID: "team-infra", UserID: "usr-caller", Role: "caller"}, "team-qa:usr-dev": {TenantID: "team-qa", UserID: "usr-dev", Role: "caller"}}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)

	devCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "usr-dev", Username: "dev", Role: "member"}, AuthType: "session", Scopes: []string{"*"}})
	for _, tc := range []struct {
		tenant, role string
		wantForbid   bool
	}{{"team-infra", "developer", false}, {"team-infra", "admin", true}, {"team-qa", "caller", false}, {"team-qa", "developer", true}, {"default", "caller", true}} {
		if err := svc.RequireTenantAccess(devCtx, tc.tenant, tc.role); (errors.Is(err, domain.ErrForbidden)) != tc.wantForbid || (!tc.wantForbid && err != nil) {
			t.Fatalf("RequireTenantAccess(%s,%s)=%v wantForbid=%v", tc.tenant, tc.role, err, tc.wantForbid)
		}
	}
	scopedKeyCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "usr-admin", Username: "admin", Role: "admin"}, AuthType: "api_key", KeyID: "key-1", TenantID: "team-infra", Scopes: []string{"invoke"}, AllowedAgents: []string{"agent-a"}})
	if domain.IsAdmin(scopedKeyCtx) || svc.requireTaskAccess(scopedKeyCtx, "team-infra", "agent-a") != nil || !errors.Is(svc.requireTaskAccess(scopedKeyCtx, "team-infra", "agent-b"), domain.ErrForbidden) || !errors.Is(svc.requireTaskAccess(scopedKeyCtx, "team-qa", "agent-a"), domain.ErrForbidden) || !errors.Is(svc.requireTaskManage(scopedKeyCtx, "team-infra", "agent-a"), domain.ErrForbidden) {
		t.Fatal("scoped API key enforcement failed")
	}
}
