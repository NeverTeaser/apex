package k8s

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestEnsureTenantCredentialPolicyPreservesExistingAndIdempotent(t *testing.T) {
	cmData := "policies:\n  - atespace: default\n    allowedNamespaces:\n      - ax-system\n      - default\n    secretSelector:\n      matchLabels:\n        ax.io/credential: \"true\"\n"
	putCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/ate-system/configmaps/k8s-credential-provider-namespace-policy" {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{CredentialPolicyDataKey: cmData}})
		case http.MethodPut:
			putCount++
			var body struct {
				Data map[string]string `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			cmData = body.Data[CredentialPolicyDataKey]
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	cli := &Client{baseURL: srv.URL, token: "tok", httpClient: srv.Client()}

	// 1. Existing broad grant for default should not modify the ConfigMap.
	if err := cli.EnsureTenantCredentialPolicy(context.Background(), "default", []string{"default", "ax-system"}); err != nil {
		t.Fatalf("default policy ensure err: %v", err)
	}
	if putCount != 0 {
		t.Fatalf("expected 0 writes when broad grant exists, got %d", putCount)
	}

	// 2. Adding ai-infra appends tenant-scoped + shared grants while preserving default.
	if err := cli.EnsureTenantCredentialPolicy(context.Background(), "ai-infra", []string{"default", "ax-system"}); err != nil {
		t.Fatalf("ai-infra policy ensure err: %v", err)
	}
	if putCount != 1 {
		t.Fatalf("expected 1 write for new tenant, got %d", putCount)
	}
	var parsed credentialPolicyFile
	if err := yaml.Unmarshal([]byte(cmData), &parsed); err != nil {
		t.Fatalf("invalid generated YAML: %v\n%s", err, cmData)
	}
	if len(parsed.Policies) != 3 {
		t.Fatalf("expected 3 policy entries (default + ai-infra tenant + ai-infra shared), got %+v", parsed.Policies)
	}
	if parsed.Policies[1].Atespace != "ai-infra" || parsed.Policies[1].SecretSelector.MatchLabels[LabelTenantScope] != "ai-infra" {
		t.Fatalf("unexpected tenant policy: %+v", parsed.Policies[1])
	}
	if parsed.Policies[2].Atespace != "ai-infra" || parsed.Policies[2].SecretSelector.MatchLabels[LabelSharedCredential] != "true" {
		t.Fatalf("unexpected shared policy: %+v", parsed.Policies[2])
	}

	// 3. Re-running for ai-infra is completely idempotent.
	if err := cli.EnsureTenantCredentialPolicy(context.Background(), "ai-infra", []string{"default", "ax-system"}); err != nil {
		t.Fatalf("second ai-infra policy ensure err: %v", err)
	}
	if putCount != 1 {
		t.Fatalf("expected idempotent no-op, got putCount=%d", putCount)
	}
}

func TestScopedCredentialSecretAndLabelPatch(t *testing.T) {
	secrets := map[string]map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/default/secrets/")
		switch r.Method {
		case http.MethodPut:
			var obj struct {
				Metadata struct {
					Labels map[string]string `json:"labels"`
				} `json:"metadata"`
			}
			_ = json.NewDecoder(r.Body).Decode(&obj)
			secrets[name] = obj.Metadata.Labels
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			lbls, ok := secrets[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{"labels": lbls}})
		case http.MethodPatch:
			raw, _ := io.ReadAll(r.Body)
			var patch struct {
				Metadata struct {
					Labels map[string]string `json:"labels"`
				} `json:"metadata"`
			}
			_ = json.Unmarshal(raw, &patch)
			for k, v := range patch.Metadata.Labels {
				secrets[name][k] = v
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	cli := &Client{baseURL: srv.URL, token: "tok", httpClient: srv.Client()}

	if err := cli.UpsertScopedCredentialSecret(context.Background(), "default", "model-ai-infra-ds-creds", "api-key", "sk-1", "ai-infra"); err != nil {
		t.Fatalf("UpsertScopedCredentialSecret err: %v", err)
	}
	if got := secrets["model-ai-infra-ds-creds"]; got[LabelAXCredential] != "true" || got[LabelTenantScope] != "ai-infra" {
		t.Fatalf("unexpected tenant secret labels: %+v", got)
	}

	// Relabeling an existing secret belonging to ai-infra to another tenant must fail.
	if err := cli.EnsureCredentialSecretLabel(context.Background(), "default", "model-ai-infra-ds-creds", "other-team"); err == nil {
		t.Fatalf("expected cross-tenant relabel refusal")
	}

	// Overwriting an existing secret belonging to ai-infra from another tenant must fail.
	if err := cli.UpsertScopedCredentialSecret(context.Background(), "default", "model-ai-infra-ds-creds", "api-key", "sk-hijack", "other-team"); err == nil {
		t.Fatalf("expected cross-tenant secret overwrite refusal")
	}
	// Overwriting an existing secret belonging to ai-infra with shared scope must also fail.
	if err := cli.UpsertScopedCredentialSecret(context.Background(), "default", "model-ai-infra-ds-creds", "api-key", "sk-hijack", ScopeShared); err == nil {
		t.Fatalf("expected tenant-to-shared secret overwrite refusal")
	}

	// Legacy unlabeled secret gets patched to shared cleanly.
	secrets["platform-ai-creds"] = map[string]string{LabelAXCredential: "true"}
	if err := cli.EnsureCredentialSecretLabel(context.Background(), "default", "platform-ai-creds", ScopeShared); err != nil {
		t.Fatalf("EnsureCredentialSecretLabel shared err: %v", err)
	}
	if secrets["platform-ai-creds"][LabelSharedCredential] != "true" {
		t.Fatalf("expected shared label patched, got %+v", secrets["platform-ai-creds"])
	}
	// Overwriting a platform-shared secret with a tenant scope must fail.
	if err := cli.UpsertScopedCredentialSecret(context.Background(), "default", "platform-ai-creds", "api-key", "sk-hijack", "other-team"); err == nil {
		t.Fatalf("expected shared-to-tenant secret overwrite refusal")
	}
}
