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

	// EnsurePlainEgressHosts appends missing Aliyun PyPI/npmmirror hosts into existing plain rule
	// without colliding with auth rules or duplicating existing entries.
	legacy := []any{
		map[string]any{"https": map[string]any{"hostnames": []string{"ai.example.com"}, "effects": BuildReplaceHeadersEffects("Authorization", "Bearer ", "sec", "api-key")}},
		map[string]any{"https": map[string]any{"hostnames": []string{"pypi.org", "mirrors.aliyun.com", "registry.npmmirror.com"}}},
	}
	patched, ch := EnsurePlainEgressHosts(legacy, "https", DefaultAliyunMirrorHTTPSHosts)
	if !ch || len(patched) != 2 {
		t.Fatalf("expected in-place plain https patch, changed=%v len=%d", ch, len(patched))
	}
	hosts := toStrSlice(patched[1].(map[string]any)["https"].(map[string]any)["hostnames"])
	for _, want := range []string{"mirrors.aliyun.com", "mirrors.cloud.aliyuncs.com", "registry.npmmirror.com", "cdn.npmmirror.com", "npmmirror.com"} {
		found := false
		for _, h := range hosts {
			if h == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing %q in patched https hosts %v", want, hosts)
		}
	}
	if _, chAgain := EnsurePlainEgressHosts(patched, "https", DefaultAliyunMirrorHTTPSHosts); chAgain {
		t.Fatalf("expected EnsurePlainEgressHosts to be idempotent")
	}
	patchedHTTP, chHTTP := EnsurePlainEgressHosts(patched, "http", DefaultAliyunMirrorHTTPHosts)
	if !chHTTP || len(patchedHTTP) != 3 {
		t.Fatalf("expected new plain http rule appended, changed=%v len=%d", chHTTP, len(patchedHTTP))
	}
}
