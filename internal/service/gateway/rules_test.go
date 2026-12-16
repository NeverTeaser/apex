package gateway

import "testing"

func TestGatewayRuleHelpers(t *testing.T) {
	if got := NormalizeHostname("HTTPS://Api.Example.Com:8443/v1"); got != "api.example.com" {
		t.Fatalf("unexpected normalized host: %q", got)
	}
	if h, p := ResolveAuthHeader("x-api-key", "", "", true); h != "x-api-key" || p != "" {
		t.Fatalf("unexpected x-api-key header: %q %q", h, p)
	}
	if s1, s2 := GitHostSecretName("tenant-a", "gw", "git.corp.local"), GitHostSecretName("tenant-b", "gw", "git.corp.local"); s1 == s2 {
		t.Fatalf("INV-17c violated: tenant secrets collided: %q", s1)
	}
	raw := []any{
		map[string]any{"https": map[string]any{"hostnames": []string{"a.com", "b.com"}}},
		map[string]any{"http": map[string]any{"hostnames": []string{"a.com"}}},
	}
	next := PatchEgressRules(raw, []string{"https"}, "a.com", 0, false, []any{map[string]any{"https": map[string]any{"hostnames": []string{"a.com"}}}})
	if len(next) != 3 {
		t.Fatalf("expected 3 patched rules (prepend + remaining b.com + untouched http), got %d: %+v", len(next), next)
	}
	withPlat, changed := EnsureHTTPPortRule(next, "ax-platform.ax-system.svc.cluster.local", 8080)
	if !changed || len(withPlat) != 4 {
		t.Fatalf("expected platform rule appended, changed=%v len=%d", changed, len(withPlat))
	}
	again, changed2 := EnsureHTTPPortRule(withPlat, "AX-PLATFORM.ax-system.svc.cluster.local", 8080)
	if changed2 || len(again) != 4 {
		t.Fatalf("expected EnsureHTTPPortRule idempotent, changed=%v len=%d", changed2, len(again))
	}
}
