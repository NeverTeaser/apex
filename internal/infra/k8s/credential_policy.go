package k8s

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	CredentialPolicyNamespace = "ate-system"
	CredentialPolicyConfigMap = "k8s-credential-provider-namespace-policy"
	CredentialPolicyDataKey   = "namespace-policy.yaml"
	LabelAXCredential         = "ax.io/credential"
	LabelManagedBy            = "app.kubernetes.io/managed-by"
	LabelTenantScope          = "apex.io/tenant"
	LabelSharedCredential     = "apex.io/shared"
	ScopeShared               = "shared"
)

var k8sLabelValRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9._-]{0,61}[a-zA-Z0-9])?$`)

type (
	credentialPolicyFile struct {
		Policies []atespaceNamespacePolicy `yaml:"policies" json:"policies"`
	}
	atespaceNamespacePolicy struct {
		Atespace          string               `yaml:"atespace" json:"atespace"`
		AllowedNamespaces []string             `yaml:"allowedNamespaces" json:"allowedNamespaces"`
		SecretSelector    *credentialSecretSel `yaml:"secretSelector,omitempty" json:"secretSelector,omitempty"`
	}
	credentialSecretSel struct {
		MatchLabels map[string]string `yaml:"matchLabels,omitempty" json:"matchLabels,omitempty"`
	}
)

func buildCredentialSecretLabels(tenantScope string) (map[string]string, error) {
	labels := map[string]string{
		LabelAXCredential: "true",
		LabelManagedBy:    "ax-platform-mvp",
	}
	scope := strings.ToLower(strings.TrimSpace(tenantScope))
	if scope == "" {
		return labels, nil
	}
	if scope == ScopeShared {
		labels[LabelSharedCredential] = "true"
		return labels, nil
	}
	if !k8sLabelValRe.MatchString(scope) {
		return nil, fmt.Errorf("invalid tenant scope label %q", tenantScope)
	}
	labels[LabelTenantScope] = scope
	return labels, nil
}

// UpsertScopedCredentialSecret creates or updates a credential Secret carrying tenant or shared scope labels.
func (c *Client) UpsertScopedCredentialSecret(ctx context.Context, namespace, name, key, value, tenantScope string) error {
	ns, key, ck, base, err := c.prepSecret(namespace, name, key)
	if err != nil {
		return err
	}
	labels, err := buildCredentialSecretLabels(tenantScope)
	if err != nil {
		return err
	}
	scope := strings.ToLower(strings.TrimSpace(tenantScope))
	if scope != "" {
		if existingLabels, found, lerr := c.getObjectLabels(ctx, base+"/"+name); lerr != nil {
			return lerr
		} else if found {
			existingTenant := strings.ToLower(strings.TrimSpace(existingLabels[LabelTenantScope]))
			existingShared := existingLabels[LabelSharedCredential] == "true"
			if scope == ScopeShared {
				if existingTenant != "" {
					return fmt.Errorf("secret %s/%s already owned by tenant %q, cannot overwrite with shared scope", ns, name, existingTenant)
				}
			} else {
				if existingTenant != "" && existingTenant != scope {
					return fmt.Errorf("secret %s/%s already owned by tenant %q, cannot overwrite from tenant %q", ns, name, existingTenant, scope)
				}
				if existingShared {
					return fmt.Errorf("secret %s/%s is platform-shared, cannot overwrite with tenant scope %q", ns, name, scope)
				}
			}
		}
	}
	payload := map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"type":       "Opaque",
		"metadata": map[string]any{
			"name":      name,
			"namespace": ns,
			"labels":    labels,
		},
		"data": map[string]string{
			key: base64.StdEncoding.EncodeToString([]byte(value)),
		},
	}
	var status int
	if status, _, err = c.doK8s(ctx, http.MethodPut, base+"/"+name, payload, true, "upsert secret "+ns+"/"+name); err == nil && status == http.StatusNotFound {
		_, _, err = c.doK8s(ctx, http.MethodPost, base, payload, false, "upsert secret "+ns+"/"+name)
	}
	if err == nil {
		c.cacheSet(ck, value, ns+"/"+name+"/")
	}
	return err
}

// EnsureCredentialSecretLabel idempotently patches scope labels onto an existing credential Secret
// without touching its secret data. It refuses to re-label a Secret already owned by a different tenant.
func (c *Client) EnsureCredentialSecretLabel(ctx context.Context, namespace, name, tenantScope string) error {
	ns, _, _, base, err := c.prepSecret(namespace, name, "api-key")
	if err != nil {
		return err
	}
	scope := strings.ToLower(strings.TrimSpace(tenantScope))
	if scope == "" {
		return nil
	}
	if scope != ScopeShared && !k8sLabelValRe.MatchString(scope) {
		return fmt.Errorf("invalid tenant scope label %q", tenantScope)
	}
	labels, found, err := c.getObjectLabels(ctx, base+"/"+name)
	if err != nil || !found {
		return err
	}
	existingTenant := strings.ToLower(strings.TrimSpace(labels[LabelTenantScope]))
	if scope == ScopeShared {
		if existingTenant != "" {
			return nil
		}
		if labels[LabelAXCredential] == "true" && labels[LabelSharedCredential] == "true" {
			return nil
		}
		return c.patchObjectLabels(ctx, base+"/"+name, map[string]any{
			LabelAXCredential:     "true",
			LabelSharedCredential: "true",
		})
	}
	if existingTenant != "" && existingTenant != scope {
		return fmt.Errorf("secret %s/%s already scoped to tenant %q, cannot relabel to %q", ns, name, existingTenant, scope)
	}
	if labels[LabelAXCredential] == "true" && existingTenant == scope {
		return nil
	}
	return c.patchObjectLabels(ctx, base+"/"+name, map[string]any{
		LabelAXCredential: "true",
		LabelTenantScope:  scope,
	})
}

// EnsureTenantCredentialPolicy ensures ate-system/k8s-credential-provider-namespace-policy grants
// the given atespace access to its own tenant-scoped Secrets and platform-shared Secrets in allowedNamespaces,
// while preserving all existing policy entries written by cluster admins.
func (c *Client) EnsureTenantCredentialPolicy(ctx context.Context, atespace string, allowedNamespaces []string) error {
	atespace = strings.ToLower(strings.TrimSpace(atespace))
	if c == nil || !rfc1123NameRe.MatchString(atespace) {
		return fmt.Errorf("unavailable client or invalid atespace %q", atespace)
	}
	namespaces := normalizeNamespaces(allowedNamespaces)
	cmPath := CredentialPolicyNamespace + "/configmaps/" + CredentialPolicyConfigMap
	status, data, err := c.doK8s(ctx, http.MethodGet, cmPath, nil, true, "get configmap "+CredentialPolicyNamespace+"/"+CredentialPolicyConfigMap)
	if err != nil {
		return err
	}
	var pf credentialPolicyFile
	if raw := strings.TrimSpace(data[CredentialPolicyDataKey]); raw != "" {
		if err := yaml.Unmarshal([]byte(raw), &pf); err != nil {
			return fmt.Errorf("parse %s: %w", CredentialPolicyDataKey, err)
		}
	}

	if hasBroadGrant(pf.Policies, atespace, namespaces) {
		return nil
	}
	changed := false
	required := []map[string]string{
		{LabelAXCredential: "true", LabelTenantScope: atespace},
		{LabelAXCredential: "true", LabelSharedCredential: "true"},
	}
	for _, wantLabels := range required {
		if !hasMatchingGrant(pf.Policies, atespace, namespaces, wantLabels) {
			pf.Policies = append(pf.Policies, atespaceNamespacePolicy{
				Atespace:          atespace,
				AllowedNamespaces: slices.Clone(namespaces),
				SecretSelector:    &credentialSecretSel{MatchLabels: wantLabels},
			})
			changed = true
		}
	}
	if !changed {
		return nil
	}
	outYAML, err := yaml.Marshal(pf)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", CredentialPolicyDataKey, err)
	}
	if data == nil {
		data = map[string]string{}
	}
	data[CredentialPolicyDataKey] = string(outYAML)
	method, relPath := http.MethodPut, cmPath
	if status == http.StatusNotFound {
		method, relPath = http.MethodPost, CredentialPolicyNamespace+"/configmaps"
	}
	_, _, err = c.doK8s(ctx, method, relPath, map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]any{
			"name":      CredentialPolicyConfigMap,
			"namespace": CredentialPolicyNamespace,
		},
		"data": data,
	}, false, "sync configmap "+CredentialPolicyNamespace+"/"+CredentialPolicyConfigMap)
	return err
}

func normalizeNamespaces(in []string) []string {
	if len(in) == 0 {
		return []string{"ax-system", "default"}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		ns := strings.TrimSpace(raw)
		if ns != "" && rfc1123NameRe.MatchString(ns) && !seen[ns] {
			seen[ns] = true
			out = append(out, ns)
		}
	}
	if len(out) == 0 {
		return []string{"ax-system", "default"}
	}
	slices.Sort(out)
	return out
}

func coversAllNamespaces(granted, want []string) bool {
	for _, w := range want {
		if !slices.Contains(granted, w) {
			return false
		}
	}
	return true
}

func hasBroadGrant(policies []atespaceNamespacePolicy, atespace string, namespaces []string) bool {
	for _, p := range policies {
		if p.Atespace != atespace || !coversAllNamespaces(p.AllowedNamespaces, namespaces) {
			continue
		}
		if p.SecretSelector == nil || len(p.SecretSelector.MatchLabels) == 0 {
			return true
		}
		if len(p.SecretSelector.MatchLabels) == 1 && p.SecretSelector.MatchLabels[LabelAXCredential] == "true" {
			return true
		}
	}
	return false
}

func hasMatchingGrant(policies []atespaceNamespacePolicy, atespace string, namespaces []string, wantLabels map[string]string) bool {
	for _, p := range policies {
		if p.Atespace != atespace || !coversAllNamespaces(p.AllowedNamespaces, namespaces) {
			continue
		}
		if p.SecretSelector != nil && maps.Equal(p.SecretSelector.MatchLabels, wantLabels) {
			return true
		}
	}
	return false
}

func (c *Client) getObjectLabels(ctx context.Context, relPath string) (map[string]string, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/namespaces/"+relPath, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header = http.Header{"Authorization": {"Bearer " + c.token}, "Accept": {"application/json"}}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, false, nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, fmt.Errorf("get %s failed (HTTP %d): %s", relPath, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var obj struct {
		Metadata struct {
			Labels map[string]string `json:"labels"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, false, err
	}
	if obj.Metadata.Labels == nil {
		obj.Metadata.Labels = map[string]string{}
	}
	return obj.Metadata.Labels, true, nil
}

func (c *Client) patchObjectLabels(ctx context.Context, relPath string, labels map[string]any) error {
	body, err := json.Marshal(map[string]any{"metadata": map[string]any{"labels": labels}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, c.baseURL+"/api/v1/namespaces/"+relPath, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header = http.Header{
		"Authorization": {"Bearer " + c.token},
		"Content-Type":  {"application/merge-patch+json"},
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return fmt.Errorf("patch labels %s failed (HTTP %d): %s", relPath, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
