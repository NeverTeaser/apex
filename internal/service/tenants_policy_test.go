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
		DefaultAIBaseURL:   "https://aigateway.example.com/v1",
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
		ID: "ds-lm", Name: "DS", Atespace: "ai-infra", BaseURL: "https://aigateway.example.com/v1",
		ModelID: "deepseek-v4", APIKey: "sk-priv", IsShared: &isPriv,
	}); err != nil {
		t.Fatalf("UpsertModelConfig private err: %v", err)
	}
	if got := sec.upsertedScopes["model-ai-infra-ds-lm-creds"]; got != "ai-infra" {
		t.Fatalf("expected tenant scope ai-infra, got %q", got)
	}

	if _, err := svc.UpsertModelConfig(adminCtx, domain.UpsertModelConfigRequest{
		ID: "shared-llm", Name: "Shared", Atespace: "default", BaseURL: "https://aigateway.example.com/v1",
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

func TestSyncDefaultGatewaysPatchesAliyunPyPIAndNPMMirrors(t *testing.T) {
	axFake := testutil.NewMemAX()
	meta := testutil.NewMemMeta()
	svc := NewHubService(config.Config{
		DefaultAtespace:         "default",
		DefaultGatewayName:      "platform-ai-gw",
		PlatformHost:            "ax-platform.ax-system.svc.cluster.local",
		PlatformPort:            8080,
		ExtraDefaultEgressHosts: []string{"*.corp.example"},
	}, axFake, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)

	// Seed a legacy default gateway missing cdn.npmmirror.com and mirrors.cloud.aliyuncs.com.
	_, err := axFake.CreateGateway(context.Background(), axResource("Gateway", "default", "platform-ai-gw", map[string]any{
		"egress": []any{
			map[string]any{"https": map[string]any{"hostnames": []string{"aigateway.example.com"}, "effects": map[string]any{"replaceHeaders": []any{map[string]any{"header": "Authorization", "prefix": "Bearer ", "credentialUri": "ate-secret://k8s.io/default/default/sec/api-key"}}}}},
			map[string]any{"https": map[string]any{"hostnames": []string{"pypi.org", "registry.npmjs.org"}}},
		},
	}))
	if err != nil {
		t.Fatalf("seed legacy gateway: %v", err)
	}

	svc.SyncDefaultGateways(context.Background())

	gw, err := svc.findGateway(context.Background(), "default", "platform-ai-gw")
	if err != nil || gw == nil {
		t.Fatalf("findGateway err=%v gw=%v", err, gw)
	}
	egress, _ := mapObj(gw, "spec")["egress"].([]any)
	var httpsHosts, httpHosts []string
	for _, entry := range egress {
		em := asMap(entry)
		if r := asMap(em["https"]); len(r) > 0 && len(asMap(r["effects"])) == 0 {
			httpsHosts = append(httpsHosts, strSlice(r["hostnames"])...)
		}
		if r := asMap(em["http"]); len(r) > 0 && len(asMap(r["ports"])) == 0 {
			httpHosts = append(httpHosts, strSlice(r["hostnames"])...)
		}
	}
	for _, want := range []string{"*.corp.example", "mirrors.aliyun.com", "mirrors.cloud.aliyuncs.com", "registry.npmmirror.com", "cdn.npmmirror.com", "npmmirror.com"} {
		if !slices.Contains(httpsHosts, want) {
			t.Fatalf("expected default gateway HTTPS hosts to include %q, got %v", want, httpsHosts)
		}
	}
	for _, want := range []string{"*.corp.example", "mirrors.aliyun.com", "registry.npmmirror.com", "cdn.npmmirror.com"} {
		if !slices.Contains(httpHosts, want) {
			t.Fatalf("expected default gateway HTTP hosts to include %q, got %v", want, httpHosts)
		}
	}
}
