package k8s

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func chk(t *testing.T, ok bool, msg string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(msg, args...)
	}
}
func mockK8s(t *testing.T, tok string) (*Client, *sync.Mutex, map[string]map[string]any) {
	t.Helper()
	var mu sync.Mutex
	objs := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		key := strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/")
		if r.Method == http.MethodGet {
			if obj, ok := objs[key]; ok {
				_ = json.NewEncoder(w).Encode(obj)
			} else {
				http.Error(w, "not found", http.StatusNotFound)
			}
			return
		}
		var obj map[string]any
		_ = json.NewDecoder(r.Body).Decode(&obj)
		if r.Method == http.MethodPost {
			objs[key+"/"+obj["metadata"].(map[string]any)["name"].(string)] = obj
			w.WriteHeader(http.StatusCreated)
		} else if r.Method == http.MethodPut && objs[key] != nil {
			objs[key] = obj
		} else {
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return &Client{baseURL: srv.URL, token: tok, httpClient: srv.Client()}, &mu, objs
}
func TestNilClientSafety(t *testing.T) {
	var c *Client
	ctx := context.Background()
	_, e2 := c.GetCredentialSecret(ctx, "default", "sec-1", "api-key")
	chk(t, c.UpsertCredentialSecret(ctx, "default", "sec-1", "api-key", "val") != nil && e2 != nil && c.SyncCoreDNSIPAliases(ctx, "egress.apex.local", nil) == nil && c.SyncCoreDNSIPAliases(ctx, "egress.apex.local", map[string]string{"10.0.0.1": "a.egress.apex.local"}) != nil, "nil client")
}
func TestUpsertAndGetCredentialSecret(t *testing.T) {
	c, _, objs := mockK8s(t, "sa-token-123")
	ctx, key := context.Background(), "default/secrets/llm-key"
	chk(t, c.UpsertCredentialSecret(ctx, "", "llm-key", "", "sk-first-secret") == nil, "create failed")
	got, err := c.GetCredentialSecret(ctx, "", "llm-key", "")
	chk(t, err == nil && got == "sk-first-secret" && objs[key]["metadata"].(map[string]any)["labels"].(map[string]any)["ax.io/credential"] == "true", "create/get/label: %q %v", got, err)
	chk(t, c.UpsertCredentialSecret(ctx, "default", "llm-key", "api-key", "sk-rotated-secret") == nil, "update failed")
	got, err = c.GetCredentialSecret(ctx, "default", "llm-key", "api-key")
	chk(t, err == nil && got == "sk-rotated-secret" && objs[key]["data"].(map[string]any)["api-key"] == base64.StdEncoding.EncodeToString([]byte("sk-rotated-secret")), "update/get/b64: %q %v", got, err)
	objs["default/secrets/bad-b64"] = map[string]any{"data": map[string]string{"api-key": "!!!not-base64!!!"}}
	for _, tc := range [][3]string{{"missing", "api-key", "not found"}, {"llm-key", "other-key", "not found in secret"}, {"bad-b64", "api-key", ""}} {
		_, err := c.GetCredentialSecret(ctx, "default", tc[0], tc[1])
		chk(t, err != nil && (tc[2] == "" || strings.Contains(err.Error(), tc[2])), "error case %v: %v", tc, err)
	}
}
func TestSyncCoreDNSIPAliasesCreateMergeAndLegacyCleanup(t *testing.T) {
	c, mu, objs := mockK8s(t, "sa-tok")
	ctx, key := context.Background(), "kube-system/configmaps/coredns-custom"
	chk(t, c.SyncCoreDNSIPAliases(ctx, "", map[string]string{"10.1.2.3": "ip-10-1-2-3.egress.apex.local"}) == nil, "create failed")
	d := objs[key]["data"].(map[string]any)
	chk(t, strings.Contains(d[coreDNSServerKey].(string), "egress.apex.local:53") && strings.Contains(d[coreDNSHostsKey].(string), "10.1.2.3 ip-10-1-2-3.egress.apex.local"), "created cm: %+v", d)
	mu.Lock()
	d["other.server"], d["old-egress.server"], d["old-egress.hosts"] = "keep-me", "egress.apex.local:53 { }", "10.9.9.9 legacy.egress.apex.local\n"
	mu.Unlock()
	chk(t, c.SyncCoreDNSIPAliases(ctx, ".EGRESS.APEX.LOCAL", map[string]string{"10.1.2.4": "ip-10-1-2-4.egress.apex.local"}) == nil, "merge failed")
	d = objs[key]["data"].(map[string]any)
	hosts := d[coreDNSHostsKey].(string)
	chk(t, d["other.server"] == "keep-me" && d["old-egress.server"] == nil && strings.Contains(hosts, "10.1.2.3 ip-10-1-2-3.egress.apex.local") && strings.Contains(hosts, "10.1.2.4 ip-10-1-2-4.egress.apex.local") && strings.Contains(hosts, "10.9.9.9 legacy.egress.apex.local"), "merged cm: %+v", d)
}

func TestSyncCoreDNSStandardK8sCorefileTemplate(t *testing.T) {
	c, mu, objs := mockK8s(t, "sa-tok")
	ctx := context.Background()
	mu.Lock()
	objs["kube-system/configmaps/coredns"] = map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]any{"name": "coredns", "namespace": "kube-system"},
		"data": map[string]any{
			"Corefile": ".:53 {\n    errors\n    reload\n}\n",
		},
	}
	mu.Unlock()

	chk(t, c.SyncCoreDNSIPAliases(ctx, "egress.apex.local", map[string]string{"10.195.136.60": "ip-10-195-136-60.egress.apex.local"}) == nil, "standard coredns sync failed")
	cf := objs["kube-system/configmaps/coredns"]["data"].(map[string]any)["Corefile"].(string)
	chk(t, strings.Contains(cf, "egress.apex.local:53") && strings.Contains(cf, `match ^ip-([0-9]+)-([0-9]+)-([0-9]+)-([0-9]+)\.egress\.apex\.local\.$`) && strings.Contains(cf, `{{ index .Match 1 }}.{{ index .Match 2 }}.{{ index .Match 3 }}.{{ index .Match 4 }}`) && strings.Contains(cf, ".:53"), "unexpected Corefile: %s", cf)
	chk(t, objs["kube-system/configmaps/coredns-custom"] == nil, "should not write coredns-custom on standard K8s CoreDNS")

	// Second call must be idempotent without duplicating the block.
	chk(t, c.EnsureCoreDNSEgressZone(ctx, "egress.apex.local") == nil, "idempotent ensure failed")
	cf2 := objs["kube-system/configmaps/coredns"]["data"].(map[string]any)["Corefile"].(string)
	chk(t, strings.Count(cf2, "egress.apex.local:53") == 1, "expected single server block, got: %s", cf2)
}
