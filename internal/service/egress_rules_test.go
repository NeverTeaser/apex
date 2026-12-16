package service

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
)

type fakeSecretStoreWithDNS struct {
	fakeSecretStore
	dnsZone    string
	dnsAliases map[string]string
}

func (f *fakeSecretStoreWithDNS) SyncCoreDNSIPAliases(_ context.Context, zone string, m map[string]string) error {
	f.dnsZone = zone
	if f.dnsAliases == nil {
		f.dnsAliases = map[string]string{}
	}
	maps.Copy(f.dnsAliases, m)
	return nil
}

func TestParseEgressTargetIPAndCustomPorts(t *testing.T) {
	for _, tc := range []struct {
		raw, dom, sc, host, ip string
		n, port                int
	}{
		{"http://192.0.2.10:65040", DefaultEgressAliasDomain, "http", "ip-192-0-2-10.egress.apex.local", "192.0.2.10", 1, 65040},
		{"192.0.2.10:65040", DefaultEgressAliasDomain, "http", "ip-192-0-2-10.egress.apex.local", "192.0.2.10", 1, 65040},
		{"192.0.2.10", DefaultEgressAliasDomain, "https", "ip-192-0-2-10.egress.apex.local", "192.0.2.10", 2, 0},
		{"http://ip-192-0-2-10.egress.apex.local:65040", DefaultEgressAliasDomain, "http", "ip-192-0-2-10.egress.apex.local", "192.0.2.10", 1, 65040},
		{"https://api.example.com:8443/v1", DefaultEgressAliasDomain, "https", "api.example.com", "", 1, 8443},
		{"http://192.0.2.10:65040", "egress.custom.local", "http", "ip-192-0-2-10.egress.custom.local", "192.0.2.10", 1, 65040},
	} {
		rules, aliases, err := parseEgressTarget(tc.raw, "https", tc.dom)
		if err != nil || len(rules) != tc.n || rules[0].Scheme != tc.sc || rules[0].Hostname != tc.host || rules[0].Port != tc.port || (tc.ip != "" && aliases[tc.ip] != tc.host) || (tc.ip == "" && len(aliases) != 0) {
			t.Fatalf("%q: err=%v rules=%+v aliases=%+v", tc.raw, err, rules, aliases)
		}
	}
}

func TestUpsertGatewayWithIPAndCustomPortSyncsCoreDNS(t *testing.T) {
	fakeAX, fakeSec := &fakeAXClient{}, &fakeSecretStoreWithDNS{}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultSecret: "platform-ai-creds", PlatformHost: "ax-platform", PlatformPort: 8080}, fakeAX, fakeSec, nil, NewSessionHub(), nil, "")
	resp, err := svc.UpsertGateway(context.Background(), domain.CreateGatewayRequest{Name: "platform-ai-gw", AIHostname: "api.openai.com", ExtraHTTPS: []string{"http://192.0.2.10:65040", "docs.python.org"}})
	aliasesResp, _ := resp["ip_aliases"].(map[string]string)
	if err != nil || fakeSec.dnsAliases["192.0.2.10"] != "ip-192-0-2-10.egress.apex.local" || aliasesResp["192.0.2.10"] != "ip-192-0-2-10.egress.apex.local" {
		t.Fatalf("UpsertGateway failed: err=%v aliases=%+v resp=%+v", err, fakeSec.dnsAliases, resp)
	}
	foundCustom := false
	for _, entry := range mapObj(fakeAX.lastGateway, "spec")["egress"].([]any) {
		h := mapObj(entry.(map[string]any), "http")
		nums, _ := mapObj(h, "ports")["numbers"].([]int)
		hosts, _ := h["hostnames"].([]string)
		foundCustom = foundCustom || (len(nums) == 1 && nums[0] == 65040 && len(hosts) == 1 && hosts[0] == "ip-192-0-2-10.egress.apex.local")
	}
	if !foundCustom {
		t.Fatalf("missing custom port 65040 rule")
	}
	if hints := buildGatewayIPHints(map[string]any{"spec": map[string]any{"egress": []any{map[string]any{"http": map[string]any{"hostnames": []any{"ip-192-0-2-10.egress.apex.local"}, "ports": map[string]any{"numbers": []any{float64(65040)}}}}}}}, DefaultEgressAliasDomain); !strings.Contains(hints, "- http://192.0.2.10:65040 -> http://ip-192-0-2-10.egress.apex.local:65040") {
		t.Fatalf("unexpected hints: %q", hints)
	}
}
