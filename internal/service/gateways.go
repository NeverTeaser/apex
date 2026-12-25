package service

import (
	"cmp"
	"context"
	"crypto/hmac"
	"encoding/base64"
	"maps"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/gateway"
)

func (s *HubService) findGateway(ctx context.Context, atespace, gwName string) (found map[string]any, _ error) {
	resp, err := wrapUp(s.ax.ListGateways(ctx, atespace))
	eachAXItem(resp, "gateways", func(m map[string]any, name string) {
		if found == nil && name == gwName {
			found = m
		}
	})
	return found, err
}

func (s *HubService) syncCoreDNSAliases(ctx context.Context, aliasDomain string, ipAliases map[string]string, warnOnly bool) error {
	if syncer, ok := s.secrets.(CoreDNSAliasSyncer); len(ipAliases) > 0 && ok && syncer != nil {
		if err := syncer.SyncCoreDNSIPAliases(ctx, aliasDomain, ipAliases); err != nil && !warnOnly {
			return errUp(err)
		} else {
			s.warnErr("sync CoreDNS IP alias failed", err)
		}
	}
	return nil
}

func (s *HubService) ListGateways(ctx context.Context, atespace string) (map[string]any, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (map[string]any, error) { return s.ax.ListGateways(ctx, ns) })
}

func (s *HubService) UpsertGateway(ctx context.Context, req domain.CreateGatewayRequest) (map[string]any, error) {
	gwName := strings.TrimSpace(req.Name)
	if gwName == "" || strings.TrimSpace(req.AIHostname) == "" {
		return nil, errInvalid("name and ai_hostname are required")
	}
	return withTenant(ctx, s, req.Atespace, "developer", false, func(atespace string) (map[string]any, error) {
		aliasDomain, ipAliases := s.EgressAliasDomain(), map[string]string{}
		aiHost, aiPort, aiIPMap, err := resolveAuthHostPort(req.AIHostname, aliasDomain)
		if err = firstErr(err, invalidIf(aiHost == "", "invalid ai_hostname")); err != nil {
			return nil, err
		}
		maps.Copy(ipAliases, aiIPMap)
		var gitHost, existingAIHeader, existingAIPrefix string
		var gitPort int
		if strings.TrimSpace(req.GitHostname) != "" {
			var gitIPMap map[string]string
			if gitHost, gitPort, gitIPMap, err = resolveAuthHostPort(req.GitHostname, aliasDomain); err != nil {
				return nil, err
			}
			maps.Copy(ipAliases, gitIPMap)
		}
		var preservedAuthRules []any
		var preservedAuthHosts []string
		if existing, _ := s.findGateway(ctx, atespace, gwName); existing != nil {
			rawEgress, _ := mapObj(existing, "spec")["egress"].([]any)
			for _, entry := range rawEgress {
				em := asMap(entry)
				hr := asMap(em["https"])
				if rhs, _ := mapObj(hr, "effects")["replaceHeaders"].([]any); len(rhs) > 0 {
					if hosts, rh0 := strSlice(hr["hostnames"]), asMap(rhs[0]); len(hosts) > 0 {
						if strings.EqualFold(hosts[0], aiHost) {
							existingAIHeader, existingAIPrefix = strVal(rh0["header"]), strVal(rh0["prefix"])
						} else if !(gitHost != "" && strings.EqualFold(hosts[0], gitHost)) && !strings.HasSuffix(strVal(rh0["credentialUri"]), "/git-auth") && !strings.EqualFold(strVal(rh0["header"]), "PRIVATE-TOKEN") && !strings.HasPrefix(strings.ToLower(strVal(rh0["prefix"])), "basic") {
							preservedAuthRules, preservedAuthHosts = append(preservedAuthRules, em), append(preservedAuthHosts, hosts...)
						}
					}
				}
			}
		}
		apiKey := strings.TrimSpace(req.APIKey)
		reqSecretName := strings.TrimSpace(req.SecretName)
		if reqSecretName != "" && !domain.IsAdmin(ctx) && !(reqSecretName == s.cfg.DefaultSecret && apiKey == "") {
			return nil, errForbid("仅平台管理员可指定自定义网关凭证 Secret 名称")
		}
		autoSecretName := pick(atespace == s.cfg.DefaultAtespace, gwName+"-creds", "gw-"+sanitizeSlug(atespace, 14)+"-"+sanitizeSlug(gwName, 24)+"-creds")
		secretName, secretKey, headerName, headerPrefix := defaultStr(reqSecretName, pick(apiKey != "", autoSecretName, s.cfg.DefaultSecret)), defaultStr(req.SecretKey, "api-key"), strings.TrimSpace(req.HeaderName), req.HeaderPrefix
		if headerName == "" {
			headerName, headerPrefix = pick(existingAIHeader != "", existingAIHeader, "Authorization"), pick(existingAIHeader != "", existingAIPrefix, cmp.Or(headerPrefix, "Bearer "))
		}
		if apiKey != "" {
			if secretName == s.cfg.DefaultSecret && !domain.IsAdmin(ctx) {
				return nil, errForbid("无权覆写平台默认凭证 Secret")
			}
			if err := s.putScopedSecret(ctx, atespace, secretName, secretKey, apiKey); err != nil {
				return nil, err
			}
		} else if secretName == s.cfg.DefaultSecret {
			_ = s.ensureSecretScopeLabel(ctx, secretName, "shared")
		} else if secretName != "" {
			if err := s.ensureSecretScopeLabel(ctx, secretName, atespace); err != nil {
				return nil, err
			}
		}
		s.ensureTenantCredentialPolicy(ctx, atespace)
		makeAuthRule := func(host string, port int, hdr, pfx, sec, key string) map[string]any {
			r := map[string]any{"hostnames": []string{host}, "effects": gateway.BuildReplaceHeadersEffects(hdr, pfx, sec, key)}
			mapSetIf(r, "ports", port > 0, map[string]any{"numbers": []int{port}})
			return map[string]any{"https": r}
		}
		egress := append([]any{makeAuthRule(aiHost, aiPort, headerName, headerPrefix, secretName, secretKey)}, preservedAuthRules...)
		if gitHost != "" {
			reqGitSecret := strings.TrimSpace(req.GitSecretName)
			if reqGitSecret != "" && !domain.IsAdmin(ctx) {
				return nil, errForbid("仅平台管理员可指定自定义 Git 凭证 Secret 名称")
			}
			autoGitSecret := pick(atespace == s.cfg.DefaultAtespace, gwName+"-git-creds", "gw-"+sanitizeSlug(atespace, 14)+"-"+sanitizeSlug(gwName, 24)+"-git-creds")
			gitSecretName, gitMode := defaultStr(reqGitSecret, autoGitSecret), strings.ToLower(defaultStr(req.GitHeaderMode, "basic"))
			gitHdrs, ok := map[string][2]string{"basic": {"Authorization", "Basic "}, "bearer": {"Authorization", "Bearer "}, "private-token": {"PRIVATE-TOKEN", ""}}[gitMode]
			if !ok {
				return nil, errInvalid("不支持的 git_header_mode %q（仅支持 basic / bearer / private-token）", gitMode)
			} else if tok := strings.TrimSpace(req.GitToken); tok != "" {
				if err := s.putScopedSecret(ctx, atespace, gitSecretName, "git-auth", pick(gitMode == "basic", base64.StdEncoding.EncodeToString([]byte(defaultStr(req.GitUsername, "oauth2")+":"+tok)), tok)); err != nil {
					return nil, err
				}
			} else if gitSecretName != "" {
				if err := s.ensureSecretScopeLabel(ctx, gitSecretName, atespace); err != nil {
					return nil, err
				}
			}
			egress = append(egress, makeAuthRule(gitHost, gitPort, gitHdrs[0], gitHdrs[1], gitSecretName, "git-auth"))
		}
		allowPlatform := ptrOr(req.AllowPlatform, true)
		appendIf(&egress, allowPlatform, any(map[string]any{"http": map[string]any{"hostnames": []string{s.cfg.PlatformHost}, "ports": map[string]any{"numbers": []int{s.cfg.PlatformPort}}}}))
		type sp struct {
			s string
			p int
		}
		var extraHTTPS, extraHTTP []string
		var customPortOrder []sp
		customPortHosts, seenHostPort := map[sp][]string{}, map[sp]bool{}
		// INV-20d: Pre-seed custom host:port set with aiHost:aiPort, gitHost:gitPort, and platform bridge host:port to avoid Substrate rule ties.
		for _, pre := range [3]sp{{strings.ToLower(aiHost), aiPort}, {strings.ToLower(gitHost), gitPort}, {pick(allowPlatform, strings.ToLower(s.cfg.PlatformHost), ""), pick(allowPlatform, s.cfg.PlatformPort, 0)}} {
			if pre.s != "" && pre.p > 0 {
				seenHostPort[pre] = true
			}
		}
		for _, g := range [2]struct {
			items []string
			sc    string
		}{{req.ExtraHTTPS, "https"}, {req.ExtraHTTP, "http"}} {
			for _, raw := range g.items {
				rules, aliases, perr := parseEgressTarget(raw, g.sc, aliasDomain)
				if perr != nil {
					return nil, perr
				}
				maps.Copy(ipAliases, aliases)
				for _, r := range rules {
					if r.Port == 0 {
						appendIf(pick(r.Scheme == "http", &extraHTTP, &extraHTTPS), true, r.Hostname)
					} else if hpk := (sp{strings.ToLower(r.Hostname), r.Port}); !seenHostPort[hpk] {
						seenHostPort[hpk] = true
						pk := sp{r.Scheme, r.Port}
						appendIf(&customPortOrder, customPortHosts[pk] == nil, pk)
						customPortHosts[pk] = append(customPortHosts[pk], r.Hostname)
					}
				}
			}
		}
		if ptrOr(req.AllowDevNet, true) {
			extraHTTPS, extraHTTP = mergeUnique(extraHTTPS, mergeUnique(s.cfg.ExtraDefaultEgressHosts, gateway.DefaultDevHTTPSHosts)), mergeUnique(extraHTTP, mergeUnique(s.cfg.ExtraDefaultEgressHosts, gateway.DefaultDevHTTPHosts))
		}
		excludeHosts := append([]string{aiHost, gitHost}, preservedAuthHosts...)
		extraHTTPS = slices.DeleteFunc(mergeUnique(extraHTTPS, nil), func(h string) bool {
			return slices.ContainsFunc(excludeHosts, func(e string) bool { return e != "" && strings.EqualFold(h, e) })
		})
		appendIf(&egress, len(extraHTTPS) > 0, any(map[string]any{"https": map[string]any{"hostnames": extraHTTPS}}))
		extraHTTP = mergeUnique(extraHTTP, nil)
		appendIf(&egress, len(extraHTTP) > 0, any(map[string]any{"http": map[string]any{"hostnames": extraHTTP}}))
		for _, pk := range customPortOrder {
			if hosts := mergeUnique(customPortHosts[pk], nil); len(hosts) > 0 {
				egress = append(egress, map[string]any{pk.s: map[string]any{"hostnames": hosts, "ports": map[string]any{"numbers": []int{pk.p}}}})
			}
		}
		if err := s.syncCoreDNSAliases(ctx, aliasDomain, ipAliases, false); err != nil {
			return nil, err
		}
		gw := axResource("Gateway", atespace, gwName, map[string]any{"egress": egress})
		resp, err := s.ax.CreateGateway(ctx, gw)
		if isAlreadyExists(err) {
			resp, err = s.ax.UpdateGateway(ctx, gw)
		}
		if err != nil {
			return nil, errUp(err)
		}
		if resp != nil {
			mapSetIf(resp, "ip_aliases", len(ipAliases) > 0, ipAliases)
		}
		s.RecordAudit(ctx, atespace, "gateway.upsert", "gateway", gwName, "ok", map[string]any{"ai_hostname": aiHost})
		return resp, nil
	})
}

func (s *HubService) DeleteGateway(ctx context.Context, atespace, name string) error {
	if ns, err := s.tenantScope(ctx, atespace, "developer", false); err != nil {
		return err
	} else if err := s.ax.DeleteGateway(ctx, ns, name); err != nil {
		return err
	} else {
		s.RecordAudit(ctx, ns, "gateway.delete", "gateway", name, "ok", nil)
		return nil
	}
}

func (s *HubService) GitProxySignature(secretName, host string) string {
	return gateway.HMACHex32(s.controlPlaneSigningKey("git-proxy"), secretName+"|"+strings.ToLower(strings.TrimSpace(host)))
}

func (s *HubService) VerifyGitProxySignature(sec, host, sig string) bool {
	return hmac.Equal([]byte(s.GitProxySignature(sec, host)), []byte(sig))
}

func (s *HubService) GetCredentialSecret(ctx context.Context, namespace, name, key string) (string, error) {
	if s.secrets == nil {
		return "", errUnavail("secret store unavailable")
	}
	return s.secrets.GetCredentialSecret(ctx, namespace, name, key)
}

func (s *HubService) ensureGatewayPlatformRule(ctx context.Context, atespace, gwName string, existing map[string]any) {
	if s.ax == nil || existing == nil || strings.TrimSpace(gwName) == "" {
		return
	}
	rawEgress, _ := mapObj(existing, "spec")["egress"].([]any)
	next, changed := gateway.EnsureHTTPPortRule(rawEgress, s.cfg.PlatformHost, s.cfg.PlatformPort)
	if !changed {
		return
	}
	if _, err := s.ax.UpdateGateway(ctx, axResource("Gateway", atespace, gwName, map[string]any{"egress": next})); err != nil {
		s.log.Warn("auto-append platform bridge egress rule failed", "atespace", atespace, "gateway", gwName, "error", err)
	} else {
		s.log.Info("auto-appended platform bridge egress rule to gateway", "atespace", atespace, "gateway", gwName, "host", s.cfg.PlatformHost, "port", s.cfg.PlatformPort)
	}
}

func (s *HubService) ensureGatewayDefaultMirrorRules(ctx context.Context, atespace, gwName string, existing map[string]any) {
	if s.ax == nil || existing == nil || strings.TrimSpace(gwName) == "" {
		return
	}
	rawEgress, _ := mapObj(existing, "spec")["egress"].([]any)
	wantHTTPS := mergeUnique(s.cfg.ExtraDefaultEgressHosts, gateway.DefaultAliyunMirrorHTTPSHosts)
	wantHTTP := mergeUnique(s.cfg.ExtraDefaultEgressHosts, gateway.DefaultAliyunMirrorHTTPHosts)
	next, chHTTPS := gateway.EnsurePlainEgressHosts(rawEgress, "https", wantHTTPS)
	next, chHTTP := gateway.EnsurePlainEgressHosts(next, "http", wantHTTP)
	next, chPlat := gateway.EnsureHTTPPortRule(next, s.cfg.PlatformHost, s.cfg.PlatformPort)
	if !chHTTPS && !chHTTP && !chPlat {
		return
	}
	if _, err := s.ax.UpdateGateway(ctx, axResource("Gateway", atespace, gwName, map[string]any{"egress": next})); err != nil {
		s.log.Warn("auto-append default mirror egress rules failed", "atespace", atespace, "gateway", gwName, "error", err)
	} else {
		s.log.Info("auto-appended default mirror egress rules to gateway", "atespace", atespace, "gateway", gwName)
	}
}

// SyncDefaultGateways idempotently ensures existing default gateways across all tenants
// allow the default Aliyun PyPI and npmmirror egress hosts.
func (s *HubService) SyncDefaultGateways(ctx context.Context) {
	if s.ax == nil {
		return
	}
	gwName := defaultStr(s.DefaultGatewayName(), "platform-ai-gw")
	seen := map[string]bool{}
	syncOne := func(ns string) {
		ns = strings.TrimSpace(ns)
		if ns == "" || seen[ns] {
			return
		}
		seen[ns] = true
		if gw, err := s.findGateway(ctx, ns, gwName); err == nil && gw != nil {
			s.ensureGatewayDefaultMirrorRules(ctx, ns, gwName, gw)
		}
	}
	syncOne(defaultStr(s.cfg.DefaultAtespace, "default"))
	if s.meta != nil {
		if tenants, err := s.meta.ListTenants(ctx); err == nil {
			for _, tn := range tenants {
				syncOne(tn.Slug)
			}
		}
	}
}

func (s *HubService) patchGatewayEgress(ctx context.Context, atespace, gwName string, stripSchemes []string, host string, port int, matchPort bool, prepend []any) error {
	existing, err := s.findGateway(ctx, atespace, gwName)
	if err = firstErr(err, rejectf(existing == nil, errNF, "网关 %q 不存在，请先创建网关", gwName)); err != nil {
		return err
	}
	rawEgress, _ := mapObj(existing, "spec")["egress"].([]any)
	next := gateway.PatchEgressRules(rawEgress, stripSchemes, host, port, matchPort, prepend)
	next, _ = gateway.EnsureHTTPPortRule(next, s.cfg.PlatformHost, s.cfg.PlatformPort)
	_, err = s.ax.UpdateGateway(ctx, axResource("Gateway", atespace, gwName, map[string]any{"egress": next}))
	return errUp(err)
}

func (s *HubService) upsertGatewayAuthRule(ctx context.Context, atespace, gwName, host, headerName, headerPrefix, secretName, secretKey string, includeHTTP bool) error {
	prepend := []any{map[string]any{"https": map[string]any{"hostnames": []string{host}, "effects": gateway.BuildReplaceHeadersEffects(headerName, headerPrefix, secretName, secretKey)}}}
	appendIf(&prepend, includeHTTP, any(map[string]any{"http": map[string]any{"hostnames": []string{host}}}))
	return s.patchGatewayEgress(ctx, atespace, gwName, pick(includeHTTP, []string{"https", "http"}, []string{"https"}), host, 0, false, prepend)
}

func (s *HubService) upsertGatewayEgressForEndpoint(ctx context.Context, atespace, gwName, endpoint, headerName, headerPrefix, secretName, secretKey string) error {
	if s.ax == nil || strings.TrimSpace(gwName) == "" || strings.TrimSpace(endpoint) == "" {
		return nil
	}
	aliasDomain := s.EgressAliasDomain()
	rules, ipAliases, err := parseEgressTarget(endpoint, "https", aliasDomain)
	if err != nil || len(rules) == 0 {
		return err
	}
	_ = s.syncCoreDNSAliases(ctx, aliasDomain, ipAliases, true)
	t := rules[0]
	newRule := map[string]any{"hostnames": []string{t.Hostname}}
	mapSetIf(newRule, "ports", t.Port > 0, map[string]any{"numbers": []int{t.Port}})
	mapSetIf(newRule, "effects", t.Scheme == "https" && secretName != "", gateway.BuildReplaceHeadersEffects(defaultStr(headerName, "Authorization"), headerPrefix, secretName, secretKey))
	return s.patchGatewayEgress(ctx, atespace, gwName, []string{t.Scheme}, t.Hostname, t.Port, true, []any{map[string]any{t.Scheme: newRule}})
}
