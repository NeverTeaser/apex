package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestTenantMembersHideAndProtectPlatformAdmins(t *testing.T) {
	meta := testutil.NewMemMeta()
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(meta)

	admin := domain.User{ID: "u-admin", Username: "rootadmin", DisplayName: "平台管理员", Role: "admin"}
	tenantAdmin := domain.User{ID: "u-ta", Username: "alice", DisplayName: "Alice", Role: "member"}
	member := domain.User{ID: "u-dev", Username: "bob", DisplayName: "Bob", Role: "member"}
	for _, u := range []domain.User{admin, tenantAdmin, member} {
		if err := meta.CreateUser(context.Background(), u); err != nil {
			t.Fatalf("CreateUser(%s): %v", u.Username, err)
		}
	}

	pAdminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{AuthType: "session", User: admin})
	tAdminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{AuthType: "session", User: tenantAdmin})

	// 1. CreateTenant should not insert the platform admin into tenant_members.
	ten, err := svc.CreateTenant(pAdminCtx, domain.CreateTenantRequest{Slug: "team-alpha", Name: "Alpha"})
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	if ten.MemberCount != 0 {
		t.Fatalf("expected new tenant MemberCount=0, got %d", ten.MemberCount)
	}
	if members, err := svc.ListTenantMembers(pAdminCtx, "team-alpha"); err != nil || len(members) != 0 {
		t.Fatalf("expected 0 members on new tenant, got %v (err=%v)", members, err)
	}

	// 2. Add regular tenant admin & legacy platform admin row directly in store.
	if _, err := svc.UpsertTenantMember(pAdminCtx, "team-alpha", domain.UpsertTenantMemberRequest{Username: "alice", Role: "admin"}); err != nil {
		t.Fatalf("UpsertTenantMember(alice): %v", err)
	}
	_ = meta.UpsertTenantMember(context.Background(), "team-alpha", admin.ID, "admin")

	// 3. ListTenantMembers must hide platform admins from both tenant admins and platform admins.
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{{"tenant-admin", tAdminCtx}, {"platform-admin", pAdminCtx}} {
		members, err := svc.ListTenantMembers(tc.ctx, "team-alpha")
		if err != nil {
			t.Fatalf("ListTenantMembers(%s): %v", tc.name, err)
		}
		if len(members) != 1 || members[0].UserID != tenantAdmin.ID {
			t.Fatalf("ListTenantMembers(%s) expected only alice, got %+v", tc.name, members)
		}
	}

	// 4. Tenant admin cannot modify or delete a platform admin (even if a legacy row exists).
	if _, err := svc.UpsertTenantMember(tAdminCtx, "team-alpha", domain.UpsertTenantMemberRequest{Username: "rootadmin", Role: "caller"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden modifying platform admin, got %v", err)
	}
	if err := svc.DeleteTenantMember(tAdminCtx, "team-alpha", admin.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden deleting platform admin, got %v", err)
	}

	// 5. Tenant admin can still manage regular members normally.
	if _, err := svc.UpsertTenantMember(tAdminCtx, "team-alpha", domain.UpsertTenantMemberRequest{Username: "bob", Role: "developer"}); err != nil {
		t.Fatalf("UpsertTenantMember(bob): %v", err)
	}
	if err := svc.DeleteTenantMember(tAdminCtx, "team-alpha", member.ID); err != nil {
		t.Fatalf("DeleteTenantMember(bob): %v", err)
	}

	// 6. CreateUser(role="admin") should not insert into default tenant, whereas role="member" should.
	if _, err := svc.CreateUser(pAdminCtx, domain.CreateUserRequest{Username: "opsadmin", Password: "password123", Role: "admin"}); err != nil {
		t.Fatalf("CreateUser(admin): %v", err)
	}
	if _, err := svc.CreateUser(pAdminCtx, domain.CreateUserRequest{Username: "charlie", Password: "password123", Role: "member"}); err != nil {
		t.Fatalf("CreateUser(member): %v", err)
	}
	defMembers, err := svc.ListTenantMembers(pAdminCtx, "default")
	if err != nil {
		t.Fatalf("ListTenantMembers(default): %v", err)
	}
	for _, m := range defMembers {
		if m.Username == "opsadmin" {
			t.Fatalf("platform admin opsadmin should not appear in default tenant members")
		}
	}
	foundCharlie := false
	for _, m := range defMembers {
		if m.Username == "charlie" {
			foundCharlie = true
		}
	}
	if !foundCharlie {
		t.Fatalf("expected regular member charlie in default tenant members, got %+v", defMembers)
	}
}

func TestCreateUserInitialMembership(t *testing.T) {
	meta := testutil.NewMemMeta()
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(meta)
	meta.Tenants["design"] = domain.Tenant{ID: "design", Slug: "design"}
	ctx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{AuthType: "session", User: domain.User{Role: "admin"}})
	req := domain.CreateUserRequest{Username: "designer", Password: "test-password", TenantID: "design", TenantRole: "caller"}
	memberCtx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{AuthType: "session", User: domain.User{Role: "member"}})
	if _, err := svc.CreateUser(memberCtx, req); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-admin create: %v", err)
	}
	for _, bad := range []domain.CreateUserRequest{
		{TenantID: "missing"}, {TenantID: "design", TenantRole: "unknown"}, {Role: "admin", TenantID: "design"}, {TenantRole: "admin"},
	} {
		bad.Username, bad.Password = req.Username, req.Password
		if _, err := svc.CreateUser(ctx, bad); err == nil {
			t.Fatal("invalid assignment accepted")
		}
		if u, _ := meta.GetUserByUsername(ctx, req.Username); u != nil {
			t.Fatal("failed assignment left a user")
		}
	}
	u, err := svc.CreateUser(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	tenants, err := meta.ListUserTenants(ctx, u.ID)
	if err != nil || len(tenants) != 1 || tenants[0].ID != "design" || tenants[0].MemberRole != "caller" {
		t.Fatalf("unexpected access: %+v, %v", tenants, err)
	}
}
