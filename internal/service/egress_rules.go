package service

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const DefaultEgressAliasDomain = "egress.apex.local"

type (
	CoreDNSAliasSyncer interface {
		SyncCoreDNSIPAliases(ctx context.Context, aliasZone string, ipToHost map[string]string) error
	}
	parsedEgressRule struct {
		Scheme, Hostname string
		Port             int
	}
)

var (
	ipv4AliasPrefixRegexp = regexp.MustCompile(`^ip-(\d{1,3})-(\d{1,3})-(\d{1,3})-(\d{1,3})\.(.+)$`)
	egressHostRegexp      = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
)

func normalizeAliasDomain(d string) string {
	return defaultStr(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "."), DefaultEgressAliasDomain)
}
func ipToAliasDomain(ip net.IP, aliasDomain string) string {
	zone := normalizeAliasDomain(aliasDomain)
	if v4 := ip.To4(); v4 != nil {
		return fmt.Sprintf("ip-%d-%d-%d-%d.%s", v4[0], v4[1], v4[2], v4[3], zone)
	}
	return fmt.Sprintf("ip-%s.%s", strings.ToLower(strings.NewReplacer(":", "-", ".", "-").Replace(strings.Trim(ip.String(), "[]"))), zone)
}
func rewriteEndpointForSandbox(endpoint, aliasDomain string) string {
	if u, err := url.Parse(strings.TrimSpace(endpoint)); err == nil && u != nil && u.Host != "" {
		if ip := net.ParseIP(u.Hostname()); ip != nil {
			alias := ipToAliasDomain(ip, aliasDomain)
			u.Host = pick(u.Port() != "", net.JoinHostPort(alias, u.Port()), alias)
			return u.String()
		}
	}
	return endpoint
}
func aliasDomainToIP(host, aliasDomain string) (string, bool) {
	if m := ipv4AliasPrefixRegexp.FindStringSubmatch(strings.ToLower(strings.TrimSpace(host))); len(m) == 6 && (m[5] == normalizeAliasDomain(aliasDomain) || m[5] == DefaultEgressAliasDomain) {
		if ip := net.ParseIP(strings.Join(m[1:5], ".")); ip != nil && ip.To4() != nil {
			return ip.To4().String(), true
		}
	}
	return "", false
}
func parseEgressTarget(raw, defaultScheme, aliasDomain string) ([]parsedEgressRule, map[string]string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil, nil
	} else if strings.ContainsAny(s, "\r\n\t ") {
		return nil, nil, errInvalid("invalid egress entry %q: whitespace/control chars forbidden", raw)
	}
	defaultScheme, zone, explicitIP, scheme, explicitScheme := pick(defaultScheme == "http", "http", "https"), normalizeAliasDomain(aliasDomain), "", "", false
	if left, right, ok := strings.Cut(s, "="); ok && left != "" {
		if ip := net.ParseIP(strings.Trim(strings.TrimSpace(right), "[]")); ip != nil {
			explicitIP, s = ip.String(), strings.TrimSpace(left)
		}
	}
	if low := strings.ToLower(s); strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		isTLS := strings.HasPrefix(low, "https://")
		scheme, explicitScheme, s = pick(isTLS, "https", "http"), true, s[pick(isTLS, 8, 7):]
	}
	if cut := strings.IndexAny(s, "/?#"); cut >= 0 {
		s = s[:cut]
	}
	if s = strings.TrimSpace(s); s == "" {
		return nil, nil, nil
	}
	host, portStr, port, err := s, "", 0, error(nil)
	if strings.HasPrefix(s, "[") || strings.Count(s, ":") == 1 {
		if h, p, serr := net.SplitHostPort(s); serr == nil {
			host, portStr = h, p
		} else if strings.HasPrefix(s, "[") {
			host = strings.Trim(s, "[]")
		} else {
			err = serr
		}
	} else if u, uerr := url.Parse("http://" + s); uerr == nil && u.Hostname() != "" {
		host, portStr = u.Hostname(), u.Port()
	}
	if err == nil && portStr != "" {
		if port, err = strconv.Atoi(strings.TrimSpace(portStr)); err != nil || port < 1 || port > 65535 {
			err = fmt.Errorf("port %q must be 1-65535", portStr)
		}
	}
	if err != nil {
		return nil, nil, errInvalid("invalid egress entry %q: %v", raw, err)
	} else if host = strings.ToLower(strings.TrimSpace(host)); host == "" {
		return nil, nil, errInvalid("empty hostname in egress entry %q", raw)
	}
	ipAliases, isLiteralIP := map[string]string{}, false
	if ip := net.ParseIP(host); ip != nil {
		isLiteralIP, host = true, ipToAliasDomain(ip, zone)
		ipAliases[ip.String()] = host
	} else if !egressHostRegexp.MatchString(host) {
		return nil, nil, errInvalid("invalid egress hostname %q", host)
	} else if explicitIP != "" {
		if !strings.HasSuffix(host, "."+zone) {
			host = strings.TrimSuffix(host, ".") + "." + zone
		}
		// INV-20a: Prevent poisoning deterministic ip-a-b-c-d.<zone> aliases with a mismatched IP.
		if expectedIP, isAuto := aliasDomainToIP(host, zone); isAuto && expectedIP != explicitIP {
			return nil, nil, errInvalid("cannot override deterministic IP alias %q with %s", host, explicitIP)
		}
		ipAliases[explicitIP] = host
	} else if recoveredIP, ok := aliasDomainToIP(host, zone); ok {
		ipAliases[recoveredIP] = host
	}
	if explicitScheme {
		return []parsedEgressRule{{scheme, host, pick((scheme == "https" && port == 443) || (scheme == "http" && port == 80), 0, port)}}, ipAliases, nil
	} else if port == 0 && isLiteralIP {
		return []parsedEgressRule{{"https", host, 0}, {"http", host, 0}}, ipAliases, nil
	} else if port == 80 || port == 443 {
		return []parsedEgressRule{{pick(port == 443, "https", "http"), host, 0}}, ipAliases, nil
	}
	return []parsedEgressRule{{pick(port > 0, pick(port == 8443, "https", "http"), defaultScheme), host, port}}, ipAliases, nil
}
func resolveAuthHostPort(raw, aliasDomain string) (string, int, map[string]string, error) {
	rules, aliases, err := parseEgressTarget(raw, "https", aliasDomain)
	if err != nil || len(rules) == 0 {
		return "", 0, nil, err
	}
	return rules[0].Hostname, pick(rules[0].Port == 443, 0, rules[0].Port), aliases, nil
}
func buildGatewayIPHints(gw map[string]any, aliasDomain string) string {
	rawEgress, _ := mapObj(gw, "spec")["egress"].([]any)
	var lines []string
	for _, entry := range rawEgress {
		em := asMap(entry)
		for _, scheme := range []string{"http", "https"} {
			if rule := asMap(em[scheme]); rule != nil {
				ports := extractRulePorts(rule)
				for _, host := range strSlice(rule["hostnames"]) {
					if ip, ok := aliasDomainToIP(host, aliasDomain); ok {
						for _, p := range pick(len(ports) == 0, []int{0}, ports) {
							suf := pick(p > 0, fmt.Sprintf(":%d", p), "")
							line := fmt.Sprintf("- %s://%s%s -> %s://%s%s", scheme, ip, suf, scheme, host, suf)
							appendIf(&lines, !slices.Contains(lines, line), line)
						}
					}
				}
			}
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "[Sandbox Egress IP Aliases]\nDirect requests to literal IP addresses are blocked by the AX egress proxy. Whenever you need to access any IP endpoint listed below (whether from user prompts, skills, scripts, or configs), ALWAYS replace the IP with its mapped internal DNS alias:\n" + strings.Join(lines, "\n")
}
