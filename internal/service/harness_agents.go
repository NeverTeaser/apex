package service

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
)

type (
	harnessAgentStore interface {
		ListHarnessAgents(ctx context.Context, atespace string) ([]domain.HarnessAgent, error)
		GetHarnessAgent(ctx context.Context, atespace, name string) (*domain.HarnessAgent, error)
		GetHarnessAgentByID(ctx context.Context, id string) (*domain.HarnessAgent, error)
		UpsertHarnessAgent(ctx context.Context, a domain.HarnessAgent) (domain.HarnessAgent, error)
		DeleteHarnessAgent(ctx context.Context, atespace, name string) (bool, error)
		UpdateHarnessSandboxState(ctx context.Context, atespace, name, sandboxTask, state string, lastUsed *time.Time) error
	}
	redisHotStore interface {
		Ping(ctx context.Context) error
		GetJSON(ctx context.Context, key string, dst any) (bool, error)
		SetJSON(ctx context.Context, key string, v any, ttl time.Duration) error
		DeleteCache(ctx context.Context, key string) error
		PublishCancel(ctx context.Context, runID string) error
		AppendRunStream(ctx context.Context, runID string, seq int, payload []byte, ttl time.Duration) error
		ListPush(ctx context.Context, key, val string) error
		ListPop(ctx context.Context, key string) (string, bool, error)
		ListLen(ctx context.Context, key string) (int64, error)
	}
)

func (s *HubService) harnessStore() (harnessAgentStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	hs, ok := s.meta.(harnessAgentStore)
	return hs, ok
}

func harnessCacheKey(ns, name string) string {
	return "harness_agent:" + ns + ":" + name
}

func (s *HubService) invalidateHarnessAgentCache(ctx context.Context, ns, name string) {
	ck := harnessCacheKey(ns, name)
	s.harnessAgentCache.Delete(ck)
	if s.redis != nil {
		_ = s.redis.DeleteCache(ctx, ck)
	}
}

// HandleCacheInvalidation evicts local hot cache entries when a peer replica broadcasts an update via Redis.
func (s *HubService) HandleCacheInvalidation(key string) {
	s.harnessAgentCache.Delete(strings.TrimSpace(key))
}

// HandleRemoteCancel cancels a local in-process harness run when a peer replica broadcasts cancel via Redis.
func (s *HubService) HandleRemoteCancel(runID string) {
	s.harnessMu.Lock()
	cancel, ok := s.harnessCancels[strings.TrimSpace(runID)]
	s.harnessMu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
}

func (s *HubService) getHarnessAgent(ctx context.Context, atespace, name string) (*domain.HarnessAgent, error) {
	hs, ok := s.harnessStore()
	if !ok || strings.TrimSpace(name) == "" {
		return nil, nil
	}
	ns := s.normalizeAtespace(atespace)
	ck := harnessCacheKey(ns, name)
	if cached, hit := s.harnessAgentCache.Get(ck); hit {
		cp := cached
		return &cp, nil
	}
	if s.redis != nil {
		var fromRedis domain.HarnessAgent
		if hit, err := s.redis.GetJSON(ctx, ck, &fromRedis); err == nil && hit && fromRedis.Name != "" {
			s.harnessAgentCache.Set(ck, fromRedis, 30*time.Second)
			return &fromRedis, nil
		}
	}
	a, err := hs.GetHarnessAgent(ctx, ns, name)
	if err != nil || a == nil {
		return nil, err
	}
	s.harnessAgentCache.Set(ck, *a, 30*time.Second)
	if s.redis != nil && len(a.Env) == 0 {
		// INV-H4: never cache agents with raw custom env values in Redis;
		// local cache + Redis pubsub invalidation still keep them fresh without losing Env.
		_ = s.redis.SetJSON(ctx, ck, *a, 60*time.Second)
	}
	return a, nil
}

func (s *HubService) isHarnessAgent(ctx context.Context, atespace, name string) bool {
	if s.harness == nil {
		return false
	}
	a, err := s.getHarnessAgent(ctx, atespace, name)
	return err == nil && a != nil
}

// IsHarnessAgent reports whether atespace/name is hosted by the in-process stateless harness engine.
func (s *HubService) IsHarnessAgent(ctx context.Context, atespace, name string) bool {
	return s.isHarnessAgent(ctx, atespace, name)
}

func (s *HubService) harnessAgentToTaskMap(a domain.HarnessAgent, artCount int) map[string]any {
	env := []any{
		map[string]any{"name": "AGENT_RUNNER", "value": harness.RunnerName},
		map[string]any{"name": "AI_MODEL", "value": defaultStr(a.Model, s.cfg.DefaultModel)},
		map[string]any{"name": "AI_WEB_SEARCH", "value": fmt.Sprintf("%t", a.WebSearch)},
	}
	for _, p := range [][2]string{
		{"AI_MODEL_CONFIG_ID", a.ModelConfigID},
		{"AI_REASONING_EFFORT", a.ReasoningEffort},
		{"AGENT_SYSTEM_PROMPT", a.SystemPrompt},
		{"AX_SKILL_IDS", strings.Join(a.SkillIDs, ",")},
		{"AX_MEMORY_IDS", strings.Join(a.MemoryIDs, ",")},
		{"AX_MCP_BINDINGS_JSON", jsonStrIf(len(a.MCPBindings) > 0, a.MCPBindings)},
		{"AX_MCP_JSON", a.MCPJSON},
		{"AX_TOOL_MODE", pick(a.ToolMode != "" && a.ToolMode != "default", a.ToolMode, "")},
		{"AX_ENABLED_TOOLS", strings.Join(a.EnabledTools, ",")},
		{"AX_APPROVAL_TOOLS", strings.Join(a.ApprovalTools, ",")},
		{"AX_TOOL_PERMISSIONS", jsonStrIf(len(a.ToolPermissions) > 0, a.ToolPermissions)},
		{"AX_CPU_LIMIT", defaultStr(a.CPU, s.defaultTaskCPU())},
		{"AX_MEMORY_LIMIT", defaultStr(a.Memory, s.defaultTaskMemory())},
		{"AX_ENABLE_COLLAB", pick(a.CollabEnabled, "1", "")},
		{"AX_COLLAB_ALLOWED_AGENTS", strings.Join(a.CollabTargets, ",")},
	} {
		appendIf(&env, p[1] != "", any(map[string]any{"name": p[0], "value": p[1]}))
	}
	for _, k := range slices.Sorted(maps.Keys(a.Env)) {
		env = append(env, map[string]any{"name": k, "value": a.Env[k]})
	}
	labels := map[string]string{
		"platform":       "ax-agent-hub",
		"runner":         harness.RunnerName,
		"execution_mode": "harness",
	}
	if a.CollabEnabled {
		labels["collab"] = "enabled"
	}
	spec := map[string]any{
		"gateway": map[string]any{"name": defaultStr(a.GatewayName, s.DefaultGatewayName())},
		"goal":    map[string]any{"text": defaultStr(a.Description, "Stateless-brain managed agent hosted on Apex.")},
		"env":     env,
	}
	if strings.TrimSpace(a.WorkspaceName) != "" {
		spec["workspace"] = map[string]any{"name": a.WorkspaceName, "path": "/workspace"}
	}
	m := map[string]any{
		"apiVersion": "ax.google.com/v1alpha1",
		"kind":       "Task",
		"metadata": map[string]any{
			"id":         a.ID,
			"name":       a.Name,
			"atespace":   a.Atespace,
			"labels":     labels,
			"createTime": a.CreatedAt.UTC().Format(time.RFC3339),
			"createdAt":  a.CreatedAt.UTC().Format(time.RFC3339),
			"updatedAt":  a.UpdatedAt.UTC().Format(time.RFC3339),
		},
		"spec": spec,
		"status": map[string]any{
			"state":         "STATE_RUNNING",
			"sandbox_state": defaultStr(a.SandboxState, "none"),
		},
		"bridge": map[string]any{
			"online":      true,
			"runner":      harness.RunnerName,
			"last_active": a.UpdatedAt.UTC().Format(time.RFC3339),
		},
		"execution_mode": "harness",
		"sandbox_state":  defaultStr(a.SandboxState, "none"),
		"artifact_count": artCount,
		"owner_id":       a.OwnerID,
		"owner_username": a.OwnerUsername,
	}
	maskTaskSecretEnv(m)
	return m
}

func (s *HubService) createHarnessAgent(
	ctx context.Context,
	ns string,
	req domain.CreateTaskRequest,
	mc domain.ModelConfig,
	systemPrompt, image string,
	resolvedSkillIDs []string,
	resolvedMemoryIDs []string,
	resolvedMCPBindings []domain.MCPBinding,
	mcpJSON string,
	toolPerms map[string]string,
	resolvedEnv map[string]string,
	effectiveCPU, effectiveMem string,
	reasoningEffort string,
	effectiveWebSearch bool,
	toolMode string,
	enabledTools []string,
	collabTargets []string,
) (map[string]any, error) {
	hs, ok := s.harnessStore()
	if !ok {
		return nil, errUnavail("harness store unavailable")
	}
	existing, err := hs.GetHarnessAgent(ctx, ns, req.Name)
	if err != nil {
		return nil, errUp(err)
	}
	if existing != nil && !req.Overwrite {
		return nil, errWrap(domain.ErrConflict, "Agent %s/%s 已存在", ns, req.Name)
	}
	// Ensure no naming conflict with an existing AX sandbox task of the same name.
	if s.ax != nil {
		if axTask, gerr := s.ax.GetTask(ctx, ns, req.Name); gerr == nil && axTask != nil {
			if !req.Overwrite {
				return nil, errWrap(domain.ErrConflict, "Agent %s/%s 已存在", ns, req.Name)
			}
			s.AbortRunningRunsForTask(ctx, ns, req.Name, "实例正在升级为按需沙箱模式")
			s.hub.DisconnectBridge(ns, req.Name)
			_ = s.ax.DeleteTask(ctx, ns, req.Name)
		}
	}

	var prevOwnerID, prevOwnerName, id, prevSB, prevSBState string
	var prevSBLastUsed *time.Time
	newWS := strings.TrimSpace(req.WorkspaceName)
	newImg := defaultStr(image, s.runnerImage(harness.RunnerName, ""))
	if existing != nil {
		id, prevOwnerID, prevOwnerName = existing.ID, existing.OwnerID, existing.OwnerUsername
		imgChanged := newWS == "" && existing.Image != "" && existing.Image != newImg
		if existing.SandboxTaskName != "" && (existing.WorkspaceName != newWS || imgChanged) && s.ax != nil {
			s.hub.DisconnectBridge(ns, existing.SandboxTaskName)
			_ = s.ax.DeleteTask(ctx, ns, existing.SandboxTaskName)
		} else {
			prevSB, prevSBState, prevSBLastUsed = existing.SandboxTaskName, existing.SandboxState, existing.SandboxLastUsedAt
		}
	} else {
		h, _ := randomHexBytes(8)
		id = "ha-" + h
	}
	ownerID, ownerName := preserveOwner(ctx, prevOwnerID, prevOwnerName)
	savedEffort := reasoningEffort
	if req.ReasoningEffort == nil && existing != nil {
		savedEffort = existing.ReasoningEffort
	}
	saved, err := hs.UpsertHarnessAgent(ctx, domain.HarnessAgent{
		ID:                id,
		Atespace:          ns,
		Name:              req.Name,
		Description:       strings.TrimSpace(req.Goal),
		ModelConfigID:     mc.ID,
		Model:             defaultStr(req.Model, defaultStr(mc.ModelID, s.cfg.DefaultModel)),
		ReasoningEffort:   savedEffort,
		SystemPrompt:      strings.TrimSpace(systemPrompt),
		GatewayName:       defaultStr(req.GatewayName, s.DefaultGatewayName()),
		WorkspaceName:     newWS,
		CPU:               effectiveCPU,
		Memory:            effectiveMem,
		Image:             newImg,
		WebSearch:         effectiveWebSearch,
		CollabEnabled:     req.EnableCollab,
		CollabTargets:     collabTargets,
		ToolMode:          defaultStr(toolMode, "default"),
		EnabledTools:      enabledTools,
		SkillIDs:          resolvedSkillIDs,
		MemoryIDs:         resolvedMemoryIDs,
		MCPBindings:       resolvedMCPBindings,
		MCPJSON:           mcpJSON,
		ApprovalTools:     dedupeTrimStrings(req.ApprovalTools),
		ToolPermissions:   toolPerms,
		Env:               resolvedEnv,
		SandboxTaskName:   prevSB,
		SandboxState:      defaultStr(prevSBState, "none"),
		SandboxLastUsedAt: prevSBLastUsed,
		MaxSteps:          0,
		ContextMaxTurns:   30,
		OwnerID:           ownerID,
		OwnerUsername:     ownerName,
	})
	if err != nil {
		return nil, errUp(err)
	}
	if s.meta != nil {
		_ = s.meta.UpsertTaskOwner(ctx, domain.TaskOwnerRecord{Atespace: ns, TaskName: req.Name, OwnerID: ownerID, OwnerUsername: ownerName})
	}
	s.invalidateHarnessAgentCache(ctx, ns, req.Name)
	return s.harnessAgentToTaskMap(saved, 0), nil
}

func (s *HubService) deleteHarnessAgent(ctx context.Context, ns, name string) (bool, error) {
	hs, ok := s.harnessStore()
	if !ok {
		return false, nil
	}
	a, err := hs.GetHarnessAgent(ctx, ns, name)
	if err != nil || a == nil {
		return false, err
	}
	s.AbortRunningRunsForTask(ctx, ns, name, "实例已删除")
	if a.SandboxTaskName != "" && s.ax != nil {
		s.hub.DisconnectBridge(ns, a.SandboxTaskName)
		_ = s.ax.DeleteTask(ctx, ns, a.SandboxTaskName)
	}
	s.deleteSessionSnapshotObject(ctx, ns, name, sharedAgentSnapshotSessionID)
	if ls, ok := s.lazySandboxStore(); ok && s.ax != nil {
		if leases, lerr := ls.ListSessionSandboxesForTask(ctx, ns, name); lerr == nil {
			for _, l := range leases {
				s.hub.DisconnectBridge(ns, l.SandboxTaskName)
				_ = s.ax.DeleteTask(ctx, ns, l.SandboxTaskName)
				_ = ls.UpdateSessionSandbox(ctx, ns, name, l.SessionID, "", nil)
			}
		}
	}
	deleted, err := hs.DeleteHarnessAgent(ctx, ns, name)
	if err != nil {
		return false, errUp(err)
	}
	s.invalidateHarnessAgentCache(ctx, ns, name)
	if s.meta != nil {
		_ = s.meta.DeleteTaskOwner(ctx, ns, name)
		if am, ok := s.meta.(artifactMetaStore); ok {
			_ = am.DeleteTaskArtifactMeta(ctx, ns, name)
		}
	}
	return deleted, nil
}
