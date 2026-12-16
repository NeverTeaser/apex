package service_test

import (
	"context"
	"testing"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestUnsharePreservesCreationTenant(t *testing.T) {
	svc, store, _ := newMemoryTestSvc()
	store.Tenants["ipms-demo"] = domain.Tenant{ID: "ipms-demo", Slug: "ipms-demo", Name: "IPMS"}
	_ = store.UpsertTenantMember(context.Background(), "ipms-demo", "u-ipms", "developer")

	adminDefault := adminCtx("default")
	adminInIPMS := adminCtx("ipms-demo")
	ipmsMember := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		AuthType: "session",
		User:     domain.User{ID: "u-ipms", Username: "ipms-demo", Role: "member"},
	}), "ipms-demo")

	sharedTrue, sharedFalse := true, false
	created, err := svc.UpsertModelConfig(adminDefault, domain.UpsertModelConfigRequest{
		ID: "kqx", Name: "deepseek-v4.1-flash", BaseURL: "https://api.example.com/v1", ModelID: "deepseek-v4", IsShared: &sharedTrue,
	})
	if err != nil {
		t.Fatalf("create shared model: %v", err)
	}
	if !created.IsShared || created.TenantID != "default" {
		t.Fatalf("expected creation tenant default with is_shared=true, got %+v", created)
	}
	if len(svc.ListModelConfigs(ipmsMember)) != 1 {
		t.Fatalf("expected ipms-demo to see shared model")
	}

	// Admin switches into ipms-demo and unshares the model: must stay in original creation space "default".
	updated, err := svc.UpsertModelConfig(adminInIPMS, domain.UpsertModelConfigRequest{
		ID: "kqx", Name: "deepseek-v4.1-flash", BaseURL: "https://api.example.com/v1", ModelID: "deepseek-v4", IsShared: &sharedFalse,
	})
	if err != nil {
		t.Fatalf("unshare model from ipms-demo: %v", err)
	}
	if updated.IsShared || updated.TenantID != "default" {
		t.Fatalf("expected unshared model to remain in creation tenant default, got %+v", updated)
	}
	if got := svc.ListModelConfigs(ipmsMember); len(got) != 0 {
		t.Fatalf("ipms-demo should not see unshared model created in default, got %+v", got)
	}
	if got := svc.ListModelConfigs(adminDefault); len(got) != 1 || got[0].ID != "kqx" {
		t.Fatalf("default space should still see kqx, got %+v", got)
	}

	// Legacy shared row with blank tenant_id must fall back to default, never active tenant ipms-demo.
	store.Models["legacy"] = domain.ModelConfig{ID: "legacy", Name: "Legacy", BaseURL: "https://api.example.com/v1", ModelID: "legacy", TenantID: "", IsShared: true, OwnerID: "u-admin", OwnerUsername: "admin"}
	leg, err := svc.UpsertModelConfig(adminInIPMS, domain.UpsertModelConfigRequest{
		ID: "legacy", Name: "Legacy", BaseURL: "https://api.example.com/v1", ModelID: "legacy", IsShared: &sharedFalse,
	})
	if err != nil || leg.TenantID != "default" || leg.IsShared {
		t.Fatalf("expected legacy unshare to fall back to default, got %+v err=%v", leg, err)
	}

	// Same invariant for Skills and EnvProfiles.
	sk, err := svc.UpsertSkill(adminDefault, domain.UpsertSkillRequest{Name: "Shared Skill", Content: "body", IsShared: &sharedTrue})
	if err != nil || sk.TenantID != "default" || !sk.IsShared {
		t.Fatalf("create shared skill: %+v %v", sk, err)
	}
	sk2, err := svc.UpsertSkill(adminInIPMS, domain.UpsertSkillRequest{ID: sk.ID, Name: "Shared Skill", Content: "body", IsShared: &sharedFalse})
	if err != nil || sk2.TenantID != "default" || sk2.IsShared {
		t.Fatalf("unshare skill should preserve default tenant: %+v %v", sk2, err)
	}
	if list, _ := svc.ListSkills(ipmsMember, "ipms-demo"); len(list) != 0 {
		t.Fatalf("ipms-demo should not see unshared skill: %+v", list)
	}
}

func TestCreateUserCanLoginImmediately(t *testing.T) {
	svc, _, _ := newMemoryTestSvc()
	u, err := svc.CreateUser(adminCtx("default"), domain.CreateUserRequest{
		Username: "fresh-user", DisplayName: "Fresh", Password: "InitPass#2026", Role: "member",
	})
	if err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}
	loggedIn, tok, _, err := svc.Login(context.Background(), domain.LoginRequest{Username: "fresh-user", Password: "InitPass#2026"})
	if err != nil || loggedIn.ID != u.ID || tok == "" {
		t.Fatalf("Login with initial password failed: user=%+v tok=%q err=%v", loggedIn, tok, err)
	}
}
