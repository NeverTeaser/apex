package service

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

var envVarKeyRegexp = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

type resolvedTaskEnv struct {
	Vars                                                 map[string]string
	SecretKeys, ManagedKeys, ExplicitIDs, AutoAppliedIDs []string
}

func isReservedSystemEnvKey(key string) bool {
	u := strings.ToUpper(strings.TrimSpace(key))
	return u == "" || strings.HasPrefix(u, "AX_") || strings.HasPrefix(u, "AI_") || strings.HasPrefix(u, "AGENT_") || u == "OPENAI_API_KEY" || u == "ANTHROPIC_API_KEY" || u == "PATH" || u == "HOME"
}
func maskEnvProfile(p domain.EnvProfile) domain.EnvProfile {
	p.Entries = slices.Clone(p.Entries)
	for i := range p.Entries {
		e := &p.Entries[i]
		e.HasValue, e.Value = e.Value != "" || (e.Secret && e.HasValue), pick(e.Secret, "", e.Value)
	}
	return p
}
func (s *HubService) canEditEnvProfile(ctx context.Context, p domain.EnvProfile) bool {
	if !s.AuthEnabled() {
		return true
	}
	resTenant := defaultStr(p.TenantID, s.cfg.DefaultAtespace)
	if !p.IsShared {
		if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(resTenant, activeNS) {
			return false
		}
	}
	if domain.IsAdmin(ctx) {
		return true
	}
	pr, ok := domain.AuthPrincipalFrom(ctx)
	if !ok || p.IsShared || s.RequireTenantAccess(ctx, resTenant, "developer") != nil {
		return false
	}
	// INV-07c: Require tenant membership & ownership (no blank-OwnerID bypass).
	return (p.OwnerID != "" && p.OwnerID == pr.User.ID) || s.RequireTenantAccess(ctx, resTenant, "admin") == nil
}
func (s *HubService) ListEnvProfiles(ctx context.Context, atespace string) ([]domain.EnvProfile, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]domain.EnvProfile, error) {
		if s.meta == nil {
			return []domain.EnvProfile{}, nil
		}
		items, err := wrapUp(s.meta.ListEnvProfiles(ctx, ns))
		for i := range items {
			items[i] = maskEnvProfile(items[i])
		}
		return items, err
	})
}
func (s *HubService) UpsertEnvProfile(ctx context.Context, req domain.UpsertEnvProfileRequest) (domain.EnvProfile, error) {
	return withTenant(ctx, s, "", "developer", true, func(ns string) (domain.EnvProfile, error) {
		name := strings.TrimSpace(req.Name)
		if name == "" {
			return domain.EnvProfile{}, errInvalid("配置集名称不能为空")
		}
		id, existing, err := prepareUpsert(ctx, req.ID, "envp-", 6, s.meta.GetEnvProfile, s.canEditEnvProfile, "无权修改该环境变量配置集")
		if err != nil {
			return domain.EnvProfile{}, err
		}
		prev, existingValues := ptrOr(existing, domain.EnvProfile{}), map[string]string{}
		for _, e := range prev.Entries {
			existingValues[e.Key] = e.Value
		}
		seen, cleanEntries := map[string]bool{}, make([]domain.EnvVarEntry, 0, len(req.Entries))
		for _, raw := range req.Entries {
			if k := strings.TrimSpace(raw.Key); k == "" && strings.TrimSpace(raw.Value) == "" {
				continue
			} else if err := firstErr(invalidIf(!envVarKeyRegexp.MatchString(k), "环境变量名 %q 不合法，仅支持字母、数字与下划线且不能以数字开头", k), invalidIf(isReservedSystemEnvKey(k), "环境变量名 %q 为系统保留键，禁止覆盖", k), invalidIf(seen[k], "存在重复环境变量名 %q", k)); err != nil {
				return domain.EnvProfile{}, err
			} else {
				seen[k], cleanEntries = true, append(cleanEntries, domain.EnvVarEntry{Key: k, Value: pick(raw.Secret && raw.Value == "", existingValues[k], raw.Value), Secret: raw.Secret})
			}
		}
		if len(cleanEntries) == 0 {
			return domain.EnvProfile{}, errInvalid("请至少添加一条环境变量")
		}
		ownerID, ownerUsername := preserveOwner(ctx, prev.OwnerID, prev.OwnerUsername)
		isShared := req.IsShared && (!s.AuthEnabled() || domain.IsAdmin(ctx))
		saved, err := saveAndReload(ctx, id, domain.EnvProfile{ID: id, TenantID: preserveResourceTenant(existing == nil, prev.TenantID, ns, s.cfg.DefaultAtespace), Name: name, Description: strings.TrimSpace(req.Description), Entries: cleanEntries, AutoInject: req.AutoInject, TargetRunners: dedupeTrimStrings(req.TargetRunners), Enabled: ptrOr(req.Enabled, existing == nil || prev.Enabled), IsShared: isShared, OwnerID: ownerID, OwnerUsername: ownerUsername}, s.meta.UpsertEnvProfile, s.meta.GetEnvProfile, nil)
		return maskEnvProfile(saved), err
	})
}
func (s *HubService) DeleteEnvProfile(ctx context.Context, id string) error {
	if err := s.requireMeta(""); err != nil {
		return err
	}
	return deleteOwned(ctx, s, id, "环境变量配置集不存在", "无权删除该环境变量配置集", s.meta.GetEnvProfile, s.canEditEnvProfile, s.meta.DeleteEnvProfile, true, nil)
}
func (s *HubService) resolveTaskEnv(ctx context.Context, atespace, runner, baseRunner string, explicitProfileIDs []string, extraEnv map[string]string) (resolvedTaskEnv, error) {
	out, secretSet, managedSet := resolvedTaskEnv{Vars: map[string]string{}}, map[string]bool{}, map[string]bool{}
	apply := func(entries []domain.EnvVarEntry) {
		for _, e := range entries {
			if !isReservedSystemEnvKey(e.Key) {
				out.Vars[e.Key], managedSet[e.Key] = e.Value, true
				if e.Secret {
					secretSet[e.Key] = true
				}
			}
		}
	}
	if s.meta != nil {
		visible, err := wrapUp(s.meta.ListEnvProfiles(ctx, atespace))
		if err != nil {
			return out, err
		}
		byID := make(map[string]domain.EnvProfile, len(visible))
		for _, p := range visible {
			byID[p.ID] = p
			if p.Enabled && p.AutoInject && (len(p.TargetRunners) == 0 || slices.ContainsFunc(p.TargetRunners, func(r string) bool { return r == "*" || r == runner || (baseRunner != "" && r == baseRunner) })) {
				out.AutoAppliedIDs = append(out.AutoAppliedIDs, p.ID)
				apply(p.Entries)
			}
		}
		for _, pid := range dedupeTrimStrings(explicitProfileIDs) {
			p, ok := byID[pid]
			if !ok {
				return out, errNotFound("环境变量配置集 %q 不存在或无权访问", pid)
			}
			out.ExplicitIDs = append(out.ExplicitIDs, p.ID)
			apply(p.Entries)
		}
	}
	// INV-19: Enforce reserved system env protection on ExtraEnv as well.
	for k, v := range extraEnv {
		if key := strings.TrimSpace(k); key != "" && !isReservedSystemEnvKey(key) {
			out.Vars[key] = v
		}
	}
	out.SecretKeys, out.ManagedKeys = slices.Sorted(maps.Keys(secretSet)), slices.Sorted(maps.Keys(managedSet))
	return out, nil
}

// maskTaskSecretEnv masks governed secrets AND internal platform secrets (AX_BRIDGE_TOKEN, AX_MCP_JSON) (INV-16).
func maskTaskSecretEnv(task map[string]any) {
	envList, _ := mapObj(task, "spec")["env"].([]any)
	secretKeys := map[string]bool{"AX_BRIDGE_TOKEN": true, "AX_MCP_JSON": true}
	for _, raw := range envList {
		if m := asMap(raw); strVal(m["name"]) == "AX_SECRET_ENV_KEYS" {
			for k := range strings.SplitSeq(strVal(m["value"]), ",") {
				if kk := strings.TrimSpace(k); kk != "" {
					secretKeys[kk] = true
				}
			}
		}
	}
	for _, raw := range envList {
		if m := asMap(raw); secretKeys[strVal(m["name"])] {
			m["value"] = "••••••••"
		}
	}
}
