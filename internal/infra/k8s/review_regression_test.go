package k8s

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReview_SyncCoreDNSNullDataNoPanic(t *testing.T) {
	var putReceived bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"coredns-custom"},"data":null}`))
			return
		}
		putReceived = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cli := &Client{baseURL: srv.URL, token: "tok", httpClient: srv.Client(), cache: map[string]cachedSecret{}}
	if err := cli.SyncCoreDNSIPAliases(context.Background(), "egress.apex.local", map[string]string{"10.1.2.3": "svc.egress.apex.local"}); err != nil {
		t.Fatalf("SyncCoreDNSIPAliases failed on null data: %v", err)
	}
	if !putReceived {
		t.Fatal("expected PUT to kube-system/configmaps/coredns-custom")
	}
}

func TestReview_UpsertSecretInvalidatesSiblingKeys(t *testing.T) {
	cli, mu, objs := mockK8s(t, "tok")
	ctx := context.Background()
	mu.Lock()
	objs["default/secrets/sec-multi"] = map[string]any{
		"data": map[string]any{
			"k1": base64.StdEncoding.EncodeToString([]byte("v1")),
			"k2": base64.StdEncoding.EncodeToString([]byte("v2")),
		},
	}
	mu.Unlock()

	if v, err := cli.GetCredentialSecret(ctx, "default", "sec-multi", "k2"); err != nil || v != "v2" {
		t.Fatalf("initial GetCredentialSecret k2: %q %v", v, err)
	}
	if err := cli.UpsertCredentialSecret(ctx, "default", "sec-multi", "k1", "v1-new"); err != nil {
		t.Fatalf("UpsertCredentialSecret: %v", err)
	}
	if _, err := cli.GetCredentialSecret(ctx, "default", "sec-multi", "k2"); err == nil {
		t.Fatal("expected stale sibling key k2 to be invalidated after PUT replaced Secret")
	}
}
