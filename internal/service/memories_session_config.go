package service

import (
	"context"
	"maps"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// --- Session-Level Configuration (Memories + Env Overrides + MaxSteps) ---

func isSensitiveEnvKey(k string) bool {
	u := strings.ToUpper(strings.TrimSpace(k))
	for _, pat := range []string{"SECRET", "TOKEN", "KEY", "PASS", "AUTH", "CREDENTIAL", "PRIVATE", "COOKIE"} {
		if strings.Contains(u, pat) {
			return true
		}
	}
	return false
}

func maskSessionExtraEnv(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if isSensitiveEnvKey(k) && v != "" {
			out[k] = sessionSecretSentinel
		} else {
			out[k] = v
		}
	}
	return out
}

func (s *HubService) validateAndNormalizeSessionConfig(ctx context.Context, ns string, cfg domain.SessionConfig, prev *domain.SessionConfig) (domain.SessionConfig, error) {
	out := domain.SessionConfig{
		Title:         strings.TrimSpace(cfg.Title),
		MemoryIDs:     dedupeTrimStrings(cfg.MemoryIDs),
		EnvProfileIDs: dedupeTrimStrings(cfg.EnvProfileIDs),
		SkillIDs:      dedupeTrimStrings(cfg.SkillIDs),
		SystemPrompt:  strings.TrimSpace(cfg.SystemPrompt),
		ModelConfigID: strings.TrimSpace(cfg.ModelConfigID),
		MaxSteps:      min(max(cfg.MaxSteps, 0), 100),
	}
	if len(out.MemoryIDs) > maxSessionMemoryCount {
		return domain.SessionConfig{}, errInvalid("单个会话最多挂载 %d 份记忆", maxSessionMemoryCount)
	}
	if len(out.MemoryIDs) > 0 {
		ms, err := s.memoryStore()
		if err != nil {
			return domain.SessionConfig{}, err
		}
		mounts, err := ms.GetMemoryMounts(ctx, out.MemoryIDs)
		if err != nil {
			return domain.SessionConfig{}, errUp(err)
		}
		for _, mid := range out.MemoryIDs {
			m, ok := mounts[mid]
			if !ok || !canMountMemory(ctx, ns, m) {
				return domain.SessionConfig{}, errNotFound("记忆不存在或无权挂载")
			}
		}
	}
	if len(out.EnvProfileIDs) > 0 && s.meta != nil {
		visible, err := wrapUp(s.meta.ListEnvProfiles(ctx, ns))
		if err != nil {
			return domain.SessionConfig{}, err
		}
		byID := make(map[string]domain.EnvProfile, len(visible))
		for _, p := range visible {
			byID[p.ID] = p
		}
		for _, pid := range out.EnvProfileIDs {
			if _, ok := byID[pid]; !ok {
				return domain.SessionConfig{}, errNotFound("环境变量配置集 %q 不存在或无权访问", pid)
			}
		}
	}
	if len(out.SkillIDs) > 0 && s.meta != nil {
		sm := s.fetchSkillsByIDs(ctx, out.SkillIDs)
		for _, sid := range out.SkillIDs {
			sk, ok := sm[sid]
			if !ok || !s.canBindTenantResource(ns, sk.TenantID, sk.IsShared) {
				return domain.SessionConfig{}, errNotFound("Skill %q 不存在或无权挂载", sid)
			}
		}
	}
	if len(cfg.MCPBindings) > 0 && s.meta != nil {
		seen := map[string]bool{}
		ids := make([]string, 0, len(cfg.MCPBindings))
		cleanBinds := make([]domain.SmartAgentMCPBinding, 0, len(cfg.MCPBindings))
		for _, b := range cfg.MCPBindings {
			mid := strings.TrimSpace(b.MCPID)
			if mid == "" || seen[mid] {
				continue
			}
			seen[mid] = true
			ids = append(ids, mid)
			cleanBinds = append(cleanBinds, domain.SmartAgentMCPBinding{MCPID: mid, AllowedTools: dedupeTrimStrings(b.AllowedTools)})
		}
		if len(ids) > 0 {
			mm := s.fetchMCPServersByIDs(ctx, ids)
			for _, mid := range ids {
				m, ok := mm[mid]
				if !ok || !m.Enabled || !s.canBindTenantResource(ns, m.TenantID, m.IsShared) {
					return domain.SessionConfig{}, errNotFound("MCP 服务 %q 不存在、已禁用或无权挂载", mid)
				}
			}
			out.MCPBindings = cleanBinds
		}
	}
	if out.ModelConfigID != "" && s.meta != nil {
		if _, err := s.resolveModelConfig(ctx, out.ModelConfigID); err != nil {
			return domain.SessionConfig{}, err
		}
	}
	if len(cfg.ExtraEnv) > 0 {
		cleanEnv := make(map[string]string, len(cfg.ExtraEnv))
		for k, v := range cfg.ExtraEnv {
			key := strings.TrimSpace(k)
			if key == "" {
				continue
			}
			if !envVarKeyRegexp.MatchString(key) {
				return domain.SessionConfig{}, errInvalid("环境变量名 %q 格式不合法（仅允许字母/数字/下划线，且不能以数字开头）", key)
			}
			if isReservedSystemEnvKey(key) || strings.HasPrefix(strings.ToUpper(key), "LD_") {
				return domain.SessionConfig{}, errInvalid("环境变量 %q 为平台保留系统变量，禁止在会话中覆盖", key)
			}
			if v == sessionSecretSentinel && prev != nil {
				if oldVal, ok := prev.ExtraEnv[key]; ok {
					cleanEnv[key] = oldVal
					continue
				}
			}
			cleanEnv[key] = v
		}
		if len(cleanEnv) > 0 {
			out.ExtraEnv = cleanEnv
		}
	}
	return out, nil
}

// EnrichDownlinkForSession attaches the session's mounted memories, resolved env overrides, and max_steps onto DownlinkMessage.
func (s *HubService) EnrichDownlinkForSession(ctx context.Context, atespace, taskName, sessionID string, dl *protocol.DownlinkMessage) {
	if s.meta == nil || dl == nil {
		return
	}
	scStore, ok := s.meta.(sessionConfigStore)
	if !ok {
		return
	}
	ns := s.normalizeAtespace(atespace)
	sid := defaultStr(sessionID, "default")
	cfg, err := scStore.GetSessionConfig(ctx, ns, taskName, sid)
	if err != nil || cfg == nil {
		return
	}
	if cfg.MaxSteps > 0 {
		dl.MaxSteps = min(cfg.MaxSteps, 100)
	}
	if sp := strings.TrimSpace(cfg.SystemPrompt); sp != "" {
		dl.SessionSystemPrompt = sp
	}
	if len(cfg.SkillIDs) > 0 {
		sm := s.fetchSkillsByIDs(ctx, cfg.SkillIDs)
		for _, id := range cfg.SkillIDs {
			if sk, exists := sm[strings.TrimSpace(id)]; exists && s.canBindTenantResource(ns, sk.TenantID, sk.IsShared) {
				dl.SessionSkills = append(dl.SessionSkills, protocol.BridgeRuntimeSkill{
					Name: sk.Slug, Content: sk.Content, BundleURL: s.SkillBundleDownloadURL(sk.BundleURL),
				})
			}
		}
	}
	if len(cfg.MCPBindings) > 0 {
		ids := make([]string, 0, len(cfg.MCPBindings))
		for _, b := range cfg.MCPBindings {
			ids = append(ids, b.MCPID)
		}
		mm := s.fetchMCPServersByIDs(ctx, ids)
		directTarget := s.isHarnessAgent(ctx, ns, taskName)
		for _, b := range cfg.MCPBindings {
			if m, exists := mm[strings.TrimSpace(b.MCPID)]; exists && m.Enabled && s.canBindTenantResource(ns, m.TenantID, m.IsShared) {
				allowed := intersectAllowlists(m.DefaultAllowedTools, b.AllowedTools)
				if directTarget {
					if srv, okSrv := s.buildDirectMCPServer(ctx, m, allowed); okSrv {
						dl.SessionMCPServers = append(dl.SessionMCPServers, srv)
					}
				} else {
					dl.SessionMCPServers = append(dl.SessionMCPServers, s.buildSandboxMCPServer(ctx, m, allowed))
				}
			}
		}
	}
	if len(cfg.MemoryIDs) > 0 {
		if ms, mok := s.meta.(memoryStore); mok {
			ids := cfg.MemoryIDs[:min(len(cfg.MemoryIDs), maxSessionMemoryCount)]
			mounts, err := ms.GetMemoryMounts(ctx, ids)
			if err != nil {
				s.warnErr("load session memories failed", err)
			} else {
				remaining := maxSessionMemoryPayload
				for _, id := range ids {
					m, exists := mounts[id]
					if !exists || !canMountMemory(ctx, ns, m) {
						continue
					}
					item := protocol.BridgeRuntimeMemory{ID: id, Slug: m.Slug, Name: m.Name, Summary: m.Summary, Description: m.Description, InjectMode: m.InjectMode}
					if m.Content != "" && len(m.Content) <= remaining {
						item.Content = m.Content
						remaining -= len(m.Content)
					} else {
						item.ReadKey = m.ReadKey
						item.InjectMode = "on_demand"
					}
					dl.Memories = append(dl.Memories, item)
				}
			}
		}
	}
	if len(cfg.EnvProfileIDs) > 0 || len(cfg.ExtraEnv) > 0 {
		resolved := map[string]string{}
		if len(cfg.EnvProfileIDs) > 0 {
			if visible, verr := s.meta.ListEnvProfiles(ctx, ns); verr == nil {
				byID := make(map[string]domain.EnvProfile, len(visible))
				for _, p := range visible {
					byID[p.ID] = p
				}
				for _, pid := range cfg.EnvProfileIDs {
					if p, exists := byID[pid]; exists && p.Enabled {
						for _, e := range p.Entries {
							if !isReservedSystemEnvKey(e.Key) {
								resolved[e.Key] = e.Value
							}
						}
					}
				}
			}
		}
		for k, v := range cfg.ExtraEnv {
			if key := strings.TrimSpace(k); key != "" && !isReservedSystemEnvKey(key) {
				resolved[key] = v
			}
		}
		if len(resolved) > 0 {
			dl.SessionEnv = maps.Clone(resolved)
		}
	}
}
