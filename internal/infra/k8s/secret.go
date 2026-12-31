package k8s

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	coreDNSServerKey = "apex-egress.server"
	coreDNSHostsKey  = "apex-egress.hosts"
)

func buildCoreDNSTemplateBlock(aliasZone string) string {
	escapedZone := strings.ReplaceAll(aliasZone, ".", `\.`)
	return fmt.Sprintf(`# BEGIN APEX EGRESS ALIAS
%s:53 {
    errors
    template IN A %s {
        match ^ip-([0-9]+)-([0-9]+)-([0-9]+)-([0-9]+)\.%s\.$
        answer "{{ .Name }} 60 IN A {{ index .Match 1 }}.{{ index .Match 2 }}.{{ index .Match 3 }}.{{ index .Match 4 }}"
    }
    template IN AAAA %s {
        match ^ip-([0-9]+)-([0-9]+)-([0-9]+)-([0-9]+)\.%s\.$
        rcode NOERROR
    }
}
# END APEX EGRESS ALIAS
`, aliasZone, aliasZone, escapedZone, aliasZone, escapedZone)
}

// ensureStandardCoreDNSTemplate checks kube-system/coredns Corefile.
// If the cluster uses standard K8s CoreDNS (without K3s coredns-custom imports), it idempotently
// appends a template server block for aliasZone and returns handled=true.
func (c *Client) ensureStandardCoreDNSTemplate(ctx context.Context, aliasZone string) (handled bool, err error) {
	status, data, gerr := c.doK8s(ctx, http.MethodGet, "kube-system/configmaps/coredns", nil, true, "get configmap kube-system/coredns")
	if gerr != nil {
		return false, gerr
	}
	if status == http.StatusNotFound {
		return false, nil
	}
	corefile := data["Corefile"]
	if strings.TrimSpace(corefile) == "" || strings.Contains(corefile, "/etc/coredns/custom") {
		return false, nil
	}
	if strings.Contains(strings.ToLower(corefile), strings.ToLower(aliasZone)+":53") {
		return true, nil
	}
	if !strings.HasSuffix(corefile, "\n") {
		corefile += "\n"
	}
	data["Corefile"] = corefile + buildCoreDNSTemplateBlock(aliasZone)
	_, _, err = c.doK8s(ctx, http.MethodPut, "kube-system/configmaps/coredns", map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]any{"name": "coredns", "namespace": "kube-system"},
		"data":       data,
	}, false, "sync configmap kube-system/coredns")
	return true, err
}

// EnsureCoreDNSEgressZone idempotently ensures standard K8s CoreDNS resolves ip-A-B-C-D.<aliasZone>.
func (c *Client) EnsureCoreDNSEgressZone(ctx context.Context, aliasZone string) error {
	aliasZone = cmp.Or(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(aliasZone)), "."), "egress.apex.local")
	if c == nil || !dnsHostRe.MatchString(aliasZone) {
		return fmt.Errorf("cannot sync CoreDNS alias zone %q", aliasZone)
	}
	_, err := c.ensureStandardCoreDNSTemplate(ctx, aliasZone)
	return err
}

var (
	// INV-17b: strict RFC-1123 name validation prevents K8s API path traversal.
	rfc1123NameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	// INV-20b: strict DNS hostname validation prevents CoreDNS hosts/Corefile injection.
	dnsHostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
)

type cachedSecret struct {
	val string
	exp time.Time
}
type Client struct {
	baseURL, token string
	httpClient     *http.Client
	cacheMu        sync.RWMutex
	cache          map[string]cachedSecret
}

func NewInCluster() (*Client, error) {
	tok, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/token")
	if os.IsNotExist(err) {
		return nil, nil
	}
	ca, caErr := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/ca.crt")
	pool := x509.NewCertPool()
	if err != nil || caErr != nil || !pool.AppendCertsFromPEM(ca) {
		return nil, fmt.Errorf("load serviceaccount credentials: %w / %w", err, caErr)
	}
	return &Client{baseURL: "https://" + net.JoinHostPort(strings.Trim(cmp.Or(os.Getenv("KUBERNETES_SERVICE_HOST"), "kubernetes.default.svc"), "[]"), cmp.Or(os.Getenv("KUBERNETES_SERVICE_PORT"), "443")), token: strings.TrimSpace(string(tok)), httpClient: &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}, cache: map[string]cachedSecret{}}, nil
}
func (c *Client) prepSecret(ns, name, key string) (string, string, string, string, error) {
	ns, key = cmp.Or(ns, "default"), cmp.Or(key, "api-key")
	if c == nil || !rfc1123NameRe.MatchString(ns) || strings.Contains(ns, "..") || !rfc1123NameRe.MatchString(name) || strings.Contains(name, "..") {
		return "", "", "", "", fmt.Errorf("unavailable client or invalid kubernetes secret %q/%q", ns, name)
	}
	return ns, key, ns + "/" + name + "/" + key, ns + "/secrets", nil
}
func (c *Client) cacheGet(ck string) (string, bool) {
	c.cacheMu.RLock()
	e, ok := c.cache[ck]
	c.cacheMu.RUnlock()
	if ok && time.Now().Before(e.exp) {
		return e.val, true
	}
	return "", false
}
func (c *Client) cacheSet(ck, val string, invalidatePrefix string) {
	now := time.Now()
	c.cacheMu.Lock()
	if c.cache == nil {
		c.cache = map[string]cachedSecret{}
	}
	if invalidatePrefix != "" {
		maps.DeleteFunc(c.cache, func(k string, _ cachedSecret) bool { return strings.HasPrefix(k, invalidatePrefix) })
	}
	if _, exists := c.cache[ck]; !exists && len(c.cache) >= 512 {
		maps.DeleteFunc(c.cache, func(_ string, v cachedSecret) bool { return !now.Before(v.exp) })
		if len(c.cache) >= 512 {
			clear(c.cache)
		}
	}
	c.cache[ck] = cachedSecret{val: val, exp: now.Add(30 * time.Second)}
	c.cacheMu.Unlock()
}
func (c *Client) UpsertCredentialSecret(ctx context.Context, namespace, name, key, value string) error {
	ns, key, ck, base, err := c.prepSecret(namespace, name, key)
	if err == nil {
		payload := map[string]any{"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "metadata": map[string]any{"name": name, "namespace": ns, "labels": map[string]string{"ax.io/credential": "true", "app.kubernetes.io/managed-by": "ax-platform-mvp"}}, "data": map[string]string{key: base64.StdEncoding.EncodeToString([]byte(value))}}
		var status int
		if status, _, err = c.doK8s(ctx, http.MethodPut, base+"/"+name, payload, true, "upsert secret "+ns+"/"+name); err == nil && status == http.StatusNotFound {
			_, _, err = c.doK8s(ctx, http.MethodPost, base, payload, false, "upsert secret "+ns+"/"+name)
		}
		if err == nil {
			// PUT replaces the entire secret data map, so invalidate any sibling cached keys under ns/name/.
			c.cacheSet(ck, value, ns+"/"+name+"/")
		}
	}
	return err
}
func (c *Client) GetCredentialSecret(ctx context.Context, namespace, name, key string) (string, error) {
	ns, key, ck, base, err := c.prepSecret(namespace, name, key)
	if err != nil {
		return "", err
	}
	if v, ok := c.cacheGet(ck); ok {
		return v, nil
	}
	_, data, err := c.doK8s(ctx, http.MethodGet, base+"/"+name, nil, false, "get secret "+ns+"/"+name)
	if err != nil {
		return "", err
	}
	b64, ok := data[key]
	if !ok {
		return "", fmt.Errorf("key %q not found in secret %s/%s", key, ns, name)
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err == nil {
		c.cacheSet(ck, string(raw), "")
	}
	return string(raw), err
}
func (c *Client) SyncCoreDNSIPAliases(ctx context.Context, aliasZone string, ipToHost map[string]string) error {
	if len(ipToHost) == 0 {
		return nil
	}
	aliasZone = cmp.Or(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(aliasZone)), "."), "egress.apex.local")
	if c == nil || !dnsHostRe.MatchString(aliasZone) {
		return fmt.Errorf("cannot sync CoreDNS alias zone %q", aliasZone)
	}
	cleanEntries := make(map[string]string, len(ipToHost))
	for ip, host := range ipToHost {
		ip, host = strings.TrimSpace(ip), strings.ToLower(strings.TrimSpace(host))
		if net.ParseIP(ip) == nil || !dnsHostRe.MatchString(host) {
			return fmt.Errorf("invalid CoreDNS alias entry ip=%q host=%q", ip, host)
		}
		cleanEntries[host] = ip
	}
	if handled, cerr := c.ensureStandardCoreDNSTemplate(ctx, aliasZone); handled {
		return cerr
	}
	status, data, err := c.doK8s(ctx, http.MethodGet, "kube-system/configmaps/coredns-custom", nil, true, "get configmap kube-system/coredns-custom")
	if err != nil {
		return err
	}
	blocks, hostToIP := data[coreDNSHostsKey], map[string]string{}
	for k, v := range data {
		if k != coreDNSServerKey && strings.HasSuffix(k, "-egress.server") && strings.Contains(strings.ToLower(v), aliasZone+":53") {
			legacy := strings.TrimSuffix(k, ".server") + ".hosts"
			blocks += "\n" + data[legacy]
			delete(data, k)
			delete(data, legacy)
		}
	}
	for line := range strings.SplitSeq(blocks, "\n") {
		if f := strings.Fields(line); len(f) >= 2 && !strings.HasPrefix(f[0], "#") && net.ParseIP(f[0]) != nil && dnsHostRe.MatchString(strings.ToLower(f[1])) {
			hostToIP[strings.ToLower(f[1])] = f[0]
		}
	}
	maps.Copy(hostToIP, cleanEntries)
	var hb strings.Builder
	for _, h := range slices.Sorted(maps.Keys(hostToIP)) {
		fmt.Fprintf(&hb, "%s %s\n", hostToIP[h], h)
	}
	data[coreDNSServerKey], data[coreDNSHostsKey] = fmt.Sprintf("%s:53 {\n    errors\n    hosts /etc/coredns/custom/%s {\n        ttl 15\n        reload 5s\n        fallthrough\n    }\n}\n", aliasZone, coreDNSHostsKey), hb.String()
	method, path := http.MethodPut, "kube-system/configmaps/coredns-custom"
	if status == http.StatusNotFound {
		method, path = http.MethodPost, "kube-system/configmaps"
	}
	_, _, err = c.doK8s(ctx, method, path, map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "coredns-custom", "namespace": "kube-system"}, "data": data}, false, "sync configmap kube-system/coredns-custom")
	return err
}
func (c *Client) doK8s(ctx context.Context, method, relPath string, payload any, allow404 bool, op string) (int, map[string]string, error) {
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
	}
	req, rErr := http.NewRequestWithContext(ctx, method, c.baseURL+"/api/v1/namespaces/"+relPath, strings.NewReader(string(body)))
	var resp *http.Response
	if err = cmp.Or(err, rErr); err == nil {
		req.Header = http.Header{"Authorization": {"Bearer " + c.token}, "Content-Type": {"application/json"}}
		resp, err = c.httpClient.Do(req)
	}
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if (resp.StatusCode < 200 || resp.StatusCode >= 300) && (!allow404 || resp.StatusCode != http.StatusNotFound) {
		return resp.StatusCode, nil, fmt.Errorf("%s failed (HTTP %d %s): %s", op, resp.StatusCode, strings.ToLower(http.StatusText(resp.StatusCode)), strings.TrimSpace(string(respBytes)))
	}
	if method != http.MethodGet {
		return resp.StatusCode, nil, nil
	}
	obj := struct{ Data map[string]string }{Data: map[string]string{}}
	if resp.StatusCode != http.StatusNotFound {
		err = json.Unmarshal(respBytes, &obj)
		if obj.Data == nil {
			obj.Data = map[string]string{}
		}
	}
	return resp.StatusCode, obj.Data, err
}
