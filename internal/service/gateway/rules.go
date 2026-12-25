package gateway

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
)

var (
	DefaultAliyunMirrorHTTPSHosts = []string{
		"mirrors.aliyun.com", "mirrors.cloud.aliyuncs.com",
		"registry.npmmirror.com", "cdn.npmmirror.com", "npmmirror.com",
	}
	DefaultAliyunMirrorHTTPHosts = []string{
		"mirrors.aliyun.com", "mirrors.cloud.aliyuncs.com",
		"registry.npmmirror.com", "cdn.npmmirror.com",
	}
	DefaultDevHTTPSHosts = []string{
		"pypi.org", "files.pythonhosted.org", "pypi.tuna.tsinghua.edu.cn",
		"mirrors.aliyun.com", "mirrors.cloud.aliyuncs.com",
		"registry.npmjs.org", "registry.npmmirror.com", "cdn.npmmirror.com", "npmmirror.com",
		"github.com", "api.github.com", "*.githubusercontent.com",
		"deb.debian.org", "security.debian.org", "archive.ubuntu.com", "security.ubuntu.com",
	}
	DefaultDevHTTPHosts = []string{
		"deb.debian.org", "security.debian.org", "archive.ubuntu.com", "security.ubuntu.com",
		"mirrors.aliyun.com", "mirrors.cloud.aliyuncs.com", "pypi.tuna.tsinghua.edu.cn",
		"registry.npmmirror.com", "cdn.npmmirror.com",
	}
)

func BuildReplaceHeadersEffects(hdr, pfx, sec, key string) map[string]any {
	return map[string]any{
		"replaceHeaders": []any{
			map[string]any{
				"header":        hdr,
				"prefix":        pfx,
				"credentialUri": fmt.Sprintf("ate-secret://k8s.io/default/default/%s/%s", sec, key),
			},
		},
	}
}

func ExtractRulePorts(ruleMap map[string]any) (out []int) {
	pm, _ := ruleMap["ports"].(map[string]any)
	if ints, ok := pm["numbers"].([]int); ok {
		return slices.Clone(ints)
	}
	if raw, ok := pm["numbers"].([]any); ok {
		for _, n := range raw {
			var v int
			switch x := n.(type) {
			case float64:
				v = int(x)
			case int64:
				v = int(x)
			case int:
				v = x
			}
			if v > 0 {
				out = append(out, v)
			}
		}
	}
	return out
}

func HMACHex32(key, msg string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

func NormalizeHostname(raw string) string {
	s := strings.TrimSpace(raw)
	if u, err := url.Parse(s); strings.Contains(s, "://") && err == nil && u.Hostname() != "" {
		return strings.ToLower(u.Hostname())
	}
	s, _, _ = strings.Cut(strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://"), "/")
	s, _, _ = strings.Cut(s, ":")
	return strings.ToLower(strings.TrimSpace(s))
}

func ResolveAuthHeader(mode, name, prefix string, normAuth bool) (string, string) {
	if m := strings.ToLower(strings.TrimSpace(mode)); m == "x-api-key" {
		return "x-api-key", ""
	} else if m == "bearer" || strings.TrimSpace(name) == "" {
		return "Authorization", "Bearer "
	}
	name = strings.TrimSpace(name)
	if normAuth && strings.EqualFold(name, "x-api-key") {
		return "x-api-key", ""
	}
	if normAuth && strings.EqualFold(name, "authorization") && prefix == "" {
		return name, "Bearer "
	}
	return name, prefix
}

// PatchEgressRules strips matching host rules for stripSchemes and prepends replacement rules.
func PatchEgressRules(rawEgress []any, stripSchemes []string, host string, port int, matchPort bool, prepend []any) []any {
	next := append(make([]any, 0, len(rawEgress)+len(prepend)), prepend...)
	for _, entry := range rawEgress {
		em, _ := entry.(map[string]any)
		if em == nil {
			continue
		}
		handled := false
		for _, sc := range stripSchemes {
			if rm, _ := em[sc].(map[string]any); rm != nil {
				handled = true
				if ports := ExtractRulePorts(rm); matchPort && ((port == 0 && len(ports) != 0) || (port > 0 && (len(ports) != 1 || ports[0] != port))) {
					next = append(next, map[string]any{sc: rm})
				} else if kept := slices.DeleteFunc(toStrSlice(rm["hostnames"]), func(h string) bool { return strings.EqualFold(h, host) }); len(kept) > 0 {
					cl := maps.Clone(rm)
					cl["hostnames"] = kept
					next = append(next, map[string]any{sc: cl})
				}
				break
			}
		}
		if !handled {
			next = append(next, em)
		}
	}
	return next
}

// EnsureHTTPPortRule ensures an HTTP egress rule exists for host:port (idempotent; no-op if already present).
func EnsureHTTPPortRule(rawEgress []any, host string, port int) ([]any, bool) {
	host = strings.TrimSpace(host)
	if host == "" || port <= 0 {
		return rawEgress, false
	}
	for _, entry := range rawEgress {
		em, _ := entry.(map[string]any)
		hm, _ := em["http"].(map[string]any)
		if hm == nil {
			continue
		}
		if !slices.ContainsFunc(toStrSlice(hm["hostnames"]), func(h string) bool { return strings.EqualFold(h, host) }) {
			continue
		}
		ports := ExtractRulePorts(hm)
		if slices.Contains(ports, port) || (port == 80 && len(ports) == 0) {
			return rawEgress, false
		}
	}
	next := make([]any, 0, len(rawEgress)+1)
	next = append(next, rawEgress...)
	next = append(next, map[string]any{"http": map[string]any{"hostnames": []string{host}, "ports": map[string]any{"numbers": []int{port}}}})
	return next, true
}

// EnsurePlainEgressHosts idempotently ensures every host in hosts is allowed on the given scheme
// without duplicating hosts already present in any rule (including auth or port-scoped rules).
func EnsurePlainEgressHosts(rawEgress []any, scheme string, hosts []string) ([]any, bool) {
	if scheme == "" || len(hosts) == 0 {
		return rawEgress, false
	}
	seen := make(map[string]bool, len(hosts))
	plainIdx := -1
	for i, entry := range rawEgress {
		em, _ := entry.(map[string]any)
		rm, _ := em[scheme].(map[string]any)
		if rm == nil {
			continue
		}
		for _, h := range toStrSlice(rm["hostnames"]) {
			seen[strings.ToLower(strings.TrimSpace(h))] = true
		}
		if plainIdx == -1 && len(ExtractRulePorts(rm)) == 0 {
			eff, _ := rm["effects"].(map[string]any)
			if len(eff) == 0 {
				plainIdx = i
			}
		}
	}
	var missing []string
	for _, raw := range hosts {
		h := strings.TrimSpace(raw)
		low := strings.ToLower(h)
		if h == "" || seen[low] {
			continue
		}
		seen[low] = true
		missing = append(missing, h)
	}
	if len(missing) == 0 {
		return rawEgress, false
	}
	next := slices.Clone(rawEgress)
	if plainIdx >= 0 {
		em, _ := next[plainIdx].(map[string]any)
		rm, _ := em[scheme].(map[string]any)
		clonedRule := maps.Clone(rm)
		clonedRule["hostnames"] = append(toStrSlice(rm["hostnames"]), missing...)
		clonedEntry := maps.Clone(em)
		clonedEntry[scheme] = clonedRule
		next[plainIdx] = clonedEntry
		return next, true
	}
	next = append(next, map[string]any{scheme: map[string]any{"hostnames": missing}})
	return next, true
}

func SanitizeSlug(s string, maxLen int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if r == '_' || r == ' ' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > maxLen {
		out = out[:maxLen]
	}
	return cmp.Or(strings.TrimRight(out, "-"), "agent")
}

// GitHostSecretName scopes Git credential Secrets by tenant so tenants cannot collide or reuse each other's secrets (INV-17c).
func GitHostSecretName(ns, gw, host string) string {
	return SanitizeSlug(cmp.Or(strings.TrimSpace(ns), "default"), 14) + "-" +
		SanitizeSlug(gw, 16) + "-git-" +
		SanitizeSlug(strings.ReplaceAll(host, ".", "-"), 20)
}

func toStrSlice(v any) []string {
	if ss, ok := v.([]string); ok {
		return slices.Clone(ss)
	}
	raw, _ := v.([]any)
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
