package service

import (
	"context"
	"slices"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

type fakeScopedSecrets struct {
	upsertedScopes map[string]string
	labeledScopes  map[string]string
	policyTenants  []string
}

func newFakeScopedSecrets() *fakeScopedSecrets {
	return &fakeScopedSecrets{
		upsertedScopes: map[string]string{},
		labeledScopes:  map[string]string{},
	}
}

func (f *fakeScopedSecrets) UpsertCredentialSecret(_ context.Context, _, name, _, _ string) error {
	f.upsertedScopes[name] = ""
	return nil
}
func (f *fakeScopedSecrets) GetCredentialSecret(_ context.Context, _, _, _ string) (string, error) {
	return "", nil
}
func (f *fakeScopedSecrets) UpsertScopedCredentialSecret(_ context.Context, _, name, _, _, scope string) error {
	f.upsertedScopes[name] = scope
	return nil
}
func (f *fakeScopedSecrets) EnsureCredentialSecretLabel(_ context.Context, _, name, scope string) error {
	f.labeledScopes[name] = scope
	return nil
}
func (f *fakeScopedSecrets) EnsureTenantCredentialPolicy(_ context.Context, atespace string, _ []string) error {
	if !slices.Contains(f.policyTenants, atespace) {
		f.policyTenants = append(f.policyTenants, atespace)
	}
	return nil
}

func TestTenantCredentialPolicyAutoSyncAndSecretScoping(t *testing.T) {
	axFake := testutil.NewMemAX()
	meta := testutil.NewMemMeta()
	sec := newFakeScopedSecrets()
	svc := NewHubService(config.Config{
		DefaultAtespace:    "default",
		DefaultGatewayName: "platform-ai-gw",
		DefaultSecret:      "platform-ai-creds",
		DefaultAIBaseURL:   "https://aigateway.leapmotor.com/v1",
	}, axFake, sec, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)

	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}})
	svc.ensureTenantDefaultGateway(adminCtx, "default")

	// 1. Creating a new tenant automatically syncs credential policy for that atespace.
	if _, err := svc.CreateTenant(adminCtx, domain.CreateTenantRequest{Slug: "ai-infra", Name: "AI Infra"}); err != nil {
		t.Fatalf("CreateTenant err: %v", err)
	}
	if !slices.Contains(sec.policyTenants, "ai-infra") {
		t.Fatalf("expected ai-infra credential policy synced, got %v", sec.policyTenants)
	}

	// 2. Tenant-private model writes tenant-scoped secret; shared model writes shared-scoped secret.
	isPriv, isSh := false, true
	if _, err := svc.UpsertModelConfig(adminCtx, domain.UpsertModelConfigRequest{
		ID: "ds-lm", Name: "DS", Atespace: "ai-infra", BaseURL: "https://aigateway.leapmotor.com/v1",
		ModelID: "deepseek-v4", APIKey: "sk-priv", IsShared: &isPriv,
	}); err != nil {
		t.Fatalf("UpsertModelConfig private err: %v", err)
	}
	if got := sec.upsertedScopes["model-ai-infra-ds-lm-creds"]; got != "ai-infra" {
		t.Fatalf("expected tenant scope ai-infra, got %q", got)
	}

	if _, err := svc.UpsertModelConfig(adminCtx, domain.UpsertModelConfigRequest{
		ID: "shared-llm", Name: "Shared", Atespace: "default", BaseURL: "https://aigateway.leapmotor.com/v1",
		ModelID: "deepseek-shared", APIKey: "sk-shared", IsShared: &isSh,
	}); err != nil {
		t.Fatalf("UpsertModelConfig shared err: %v", err)
	}
	if got := sec.upsertedScopes["model-default-shared-llm-creds"]; got != "shared" {
		t.Fatalf("expected shared scope, got %q", got)
	}

	// 3. Startup reconciliation re-syncs default secret, all tenants, and all models.
	sec.labeledScopes = map[string]string{}
	sec.policyTenants = nil
	svc.SyncTenantCredentialPolicies(context.Background())
	if sec.labeledScopes["platform-ai-creds"] != "shared" ||
		sec.labeledScopes["model-ai-infra-ds-lm-creds"] != "ai-infra" ||
		sec.labeledScopes["model-default-shared-llm-creds"] != "shared" {
		t.Fatalf("unexpected startup reconciled secret labels: %+v", sec.labeledScopes)
	}
	if !slices.Contains(sec.policyTenants, "default") || !slices.Contains(sec.policyTenants, "ai-infra") {
		t.Fatalf("unexpected startup reconciled tenant policies: %v", sec.policyTenants)
	}
}
