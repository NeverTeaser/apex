package service

import (
	"context"
	"maps"
	"slices"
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

func (s *HubService) validateAndNormalizeSessionConfig(ctx context.Context, ns, taskName string, cfg domain.SessionConfig, prev *domain.SessionConfig) (domain.SessionConfig, error) {
	wsName := strings.TrimSpace(cfg.WorkspaceName)
	isolation := strings.ToLower(strings.TrimSpace(cfg.SandboxIsolation))
	if isolation != "" && isolation != "session" && isolation != "persistent" && isolation != "shared" {
		return domain.SessionConfig{}, errInvalid("sandbox_isolation 仅支持 session、persistent 或 shared")
	}
	promptMode := strings.ToLower(strings.TrimSpace(cfg.SystemPromptMode))
	if promptMode != "" && promptMode != "append" && promptMode != "override" {
		return domain.SessionConfig{}, errInvalid("system_prompt_mode 仅支持 append 或 override")
	}
	if wsName != "" && !taskNameRegexp.MatchString(wsName) {
		return domain.SessionConfig{}, errInvalid("非法工作区名称 %q", wsName)
	}
	if wsName != "" && s.meta != nil {
		if rec, err := s.findUserWorkspaceRecord(ctx, ns, wsName); err != nil || rec == nil {
			if s.ax == nil {
				return domain.SessionConfig{}, errNotFound("工作区 %q 不存在", wsName)
			}
			if _, aerr := s.ax.GetWorkspace(ctx, ns, wsName); aerr != nil {
				return domain.SessionConfig{}, errNotFound("工作区 %q 不存在", wsName)
			}
		}
	}
	effort, effortErr := normalizeReasoningEffort(cfg.ReasoningEffort)
	if effortErr != nil {
		return domain.SessionConfig{}, effortErr
	}
	if isolation == "" {
		isolation = "shared"
	}
	var collabEnabled *bool
	if cfg.CollabEnabled != nil {
		b := *cfg.CollabEnabled
		collabEnabled = &b
	}
	var collabAllowed []string
	hasStarCollab := slices.ContainsFunc(cfg.CollabAllowedAgents, func(a string) bool { return strings.TrimSpace(a) == "*" })
	if (collabEnabled == nil || *collabEnabled) && len(cfg.CollabAllowedAgents) > 0 && !hasStarCollab {
		rawCleaned := dedupeTrimStrings(cfg.CollabAllowedAgents)
		collabAllowed = slices.DeleteFunc(slices.Clone(rawCleaned), func(a string) bool { return taskName != "" && strings.EqualFold(a, taskName) })
		if len(rawCleaned) > 0 && len(collabAllowed) == 0 {
			return domain.SessionConfig{}, errInvalid("collab_allowed_agents 不能仅包含当前 Agent 自身")
		}
	}
	if p, hasP := domain.AuthPrincipalFrom(ctx); hasP && !domain.PrincipalAllowsAllAgents(p) {
		if collabEnabled != nil && *collabEnabled && (len(collabAllowed) == 0 || hasStarCollab) {
			return domain.SessionConfig{}, errForbid("受限 API Key 开启会话协作时必须指定授权目标列表")
		}
		for _, target := range collabAllowed {
			if !domain.PrincipalAllowsAgent(p, target) {
				return domain.SessionConfig{}, errForbid("当前 API Key 未授权协作调用 Agent %q", target)
			}
		}
	}
	if taskName != "" {
		known, agentCollabEnabled, agentAllow := s.callerCollabBase(ctx, ns, taskName)
		if known && !agentCollabEnabled {
			if collabEnabled != nil && *collabEnabled {
				return domain.SessionConfig{}, errForbid("Agent %q 未开启多 Agent 协作，会话中禁止开启", taskName)
			}
			if len(collabAllowed) > 0 {
				return domain.SessionConfig{}, errForbid("Agent %q 未开启多 Agent 协作，无法配置子 Agent 白名单", taskName)
			}
		}
		if len(collabAllowed) > 0 && agentAllow != nil {
			for _, target := range collabAllowed {
				if !allowSetContains(agentAllow, target) {
					return domain.SessionConfig{}, errForbid("目标 %q 不在 Agent %q 允许协作的列表中", target, taskName)
				}
			}
		}
	}
	out := domain.SessionConfig{
		Title:               strings.TrimSpace(cfg.Title),
		WorkspaceName:       wsName,
		SandboxIsolation:    isolation,
		MemoryIDs:           dedupeTrimStrings(cfg.MemoryIDs),
		EnvProfileIDs:       dedupeTrimStrings(cfg.EnvProfileIDs),
		SkillIDs:            dedupeTrimStrings(cfg.SkillIDs),
		SystemPrompt:        strings.TrimSpace(cfg.SystemPrompt),
		SystemPromptMode:    promptMode,
		CollabEnabled:       collabEnabled,
		CollabAllowedAgents: collabAllowed,
		ModelConfigID:       strings.TrimSpace(cfg.ModelConfigID),
		ReasoningEffort:     effort,
		MaxSteps:            max(cfg.MaxSteps, 0),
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
		cleanBinds := make([]domain.MCPBinding, 0, len(cfg.MCPBindings))
		for _, b := range cfg.MCPBindings {
			mid := strings.TrimSpace(b.MCPID)
			if mid == "" || seen[mid] {
				continue
			}
			seen[mid] = true
			ids = append(ids, mid)
			cleanBinds = append(cleanBinds, domain.MCPBinding{MCPID: mid, AllowedTools: dedupeTrimStrings(b.AllowedTools)})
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
		if _, err := s.resolveModelConfigForTenant(ctx, ns, out.ModelConfigID); err != nil {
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

func (s *HubService) resolveAgentMemoryIDs(ctx context.Context, ns string, rawIDs []string) ([]string, error) {
	ids := dedupeTrimStrings(rawIDs)
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > maxSessionMemoryCount {
		return nil, errInvalid("单个 Agent 最多默认挂载 %d 份记忆文档", maxSessionMemoryCount)
	}
	ms, err := s.memoryStore()
	if err != nil {
		return nil, err
	}
	mounts, err := ms.GetMemoryMounts(ctx, ids)
	if err != nil {
		return nil, errUp(err)
	}
	for _, mid := range ids {
		m, exists := mounts[mid]
		if !exists || !canMountMemory(ctx, ns, m) {
			return nil, errForbid("记忆文档 %q 不存在或无权挂载到当前租户", mid)
		}
	}
	return ids, nil
}

// EnrichDownlinkForSession attaches the agent default & session mounted memories, resolved env overrides, and max_steps onto DownlinkMessage.
func (s *HubService) EnrichDownlinkForSession(ctx context.Context, atespace, taskName, sessionID string, dl *protocol.DownlinkMessage) {
	if s.meta == nil || dl == nil {
		return
	}
	ns := s.normalizeAtespace(atespace)
	sid := defaultStr(sessionID, "default")
	var agentMemIDs []string
	if ha, err := s.getHarnessAgent(ctx, ns, taskName); err == nil && ha != nil && len(ha.MemoryIDs) > 0 {
		agentMemIDs = ha.MemoryIDs
	}
	var cfg *domain.SessionConfig
	if scStore, ok := s.meta.(sessionConfigStore); ok {
		cfg, _ = scStore.GetSessionConfig(ctx, ns, taskName, sid)
	}
	if cfg == nil {
		s.attachMemoriesToDownlink(ctx, ns, agentMemIDs, dl)
		return
	}
	if cfg.MaxSteps > 0 {
		dl.MaxSteps = cfg.MaxSteps
	}
	if eff := strings.TrimSpace(cfg.ReasoningEffort); eff != "" && strings.TrimSpace(dl.ReasoningEffort) == "" {
		dl.ReasoningEffort = eff
	}
	if sp := strings.TrimSpace(cfg.SystemPrompt); sp != "" {
		dl.SessionSystemPrompt = sp
		dl.SessionSystemPromptMode = strings.TrimSpace(cfg.SystemPromptMode)
	}
	if cfg.CollabEnabled != nil {
		b := *cfg.CollabEnabled
		dl.SessionCollabEnabled = &b
	}
	if len(cfg.CollabAllowedAgents) > 0 {
		dl.SessionCollabAllowedAgents = slices.Clone(cfg.CollabAllowedAgents)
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
	effectiveMemIDs := dedupeTrimStrings(append(slices.Clone(agentMemIDs), cfg.MemoryIDs...))
	s.attachMemoriesToDownlink(ctx, ns, effectiveMemIDs, dl)
	effectiveEnvProfileIDs := append([]string(nil), cfg.EnvProfileIDs...)
	if wsName := strings.TrimSpace(cfg.WorkspaceName); wsName != "" {
		if rec, werr := s.findUserWorkspaceRecord(ctx, ns, wsName); werr == nil && rec != nil && len(rec.EnvProfileIDs) > 0 {
			effectiveEnvProfileIDs = dedupeTrimStrings(append(append([]string(nil), rec.EnvProfileIDs...), effectiveEnvProfileIDs...))
		}
	}
	if len(effectiveEnvProfileIDs) > 0 || len(cfg.ExtraEnv) > 0 {
		resolved := map[string]string{}
		if len(effectiveEnvProfileIDs) > 0 {
			if visible, verr := s.meta.ListEnvProfiles(ctx, ns); verr == nil {
				byID := make(map[string]domain.EnvProfile, len(visible))
				for _, p := range visible {
					byID[p.ID] = p
				}
				for _, pid := range effectiveEnvProfileIDs {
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

func (s *HubService) attachMemoriesToDownlink(ctx context.Context, ns string, memIDs []string, dl *protocol.DownlinkMessage) {
	if len(memIDs) == 0 || dl == nil {
		return
	}
	ms, mok := s.meta.(memoryStore)
	if !mok {
		return
	}
	ids := memIDs[:min(len(memIDs), maxSessionMemoryCount)]
	mounts, err := ms.GetMemoryMounts(ctx, ids)
	if err != nil {
		s.warnErr("load memories failed", err)
		return
	}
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
