package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
)

func isLegacyAXBuiltinTask(t map[string]any) bool {
	if isInternalLazySandboxTask(t) {
		return false
	}
	runner := strings.ToLower(strings.TrimSpace(firstNonEmpty(taskEnvValue(t, "AGENT_RUNNER"), mapStr(t, "metadata", "labels", "runner"))))
	if runner != "" && runner != "builtin-react" {
		return false
	}
	if cmds, ok := mapObj(t, "spec")["commands"].([]any); ok && len(cmds) > 0 {
		hasBridge := false
		for _, c := range cmds {
			if strings.Contains(strVal(c), "agent-bridge") {
				hasBridge = true
				break
			}
		}
		if !hasBridge {
			return false
		}
	}
	return true
}

func isInternalTaskEnvKey(k string) bool {
	for _, pfx := range []string{"AX_", "AGENT_", "AI_", "OPENAI_", "OMP_", "PI_"} {
		if strings.HasPrefix(k, pfx) {
			return true
		}
	}
	return false
}

// MigrateLegacyBuiltinTasks upgrades pre-existing AX builtin-react sandbox tasks into
// stateless control-plane HarnessAgents and deletes the redundant AX tasks.
func (s *HubService) MigrateLegacyBuiltinTasks(ctx context.Context) int {
	hs, ok := s.harnessStore()
	if !ok || s.harness == nil || s.ax == nil {
		return 0
	}
	nsSet := map[string]bool{s.normalizeAtespace(""): true}
	if s.meta != nil {
		if tenants, err := s.meta.ListTenants(ctx); err == nil {
			for _, tn := range tenants {
				if id := strings.TrimSpace(tn.ID); id != "" {
					nsSet[id] = true
				}
			}
		}
	}
	migrated := 0
	for ns := range nsSet {
		resp, err := s.ax.ListTasks(ctx, ns)
		if err != nil {
			continue
		}
		eachAXItem(resp, "tasks", func(tm map[string]any, name string) {
			if name == "" || !isLegacyAXBuiltinTask(tm) || s.hub.HasActiveRun(ns, name) {
				return
			}
			if _, merr := s.migrateOneLegacyBuiltinTask(ctx, hs, ns, name, tm); merr != nil {
				s.log.Warn("migrate legacy builtin-react AX task failed", "atespace", ns, "task", name, "error", merr)
				return
			}
			migrated++
		})
	}
	if migrated > 0 {
		s.log.Info("migrated legacy builtin-react AX tasks to stateless harness", "count", migrated)
	}
	return migrated
}

func (s *HubService) migrateOneLegacyBuiltinTask(ctx context.Context, hs harnessAgentStore, ns, name string, tm map[string]any) (*domain.HarnessAgent, error) {
	if existing, err := hs.GetHarnessAgent(ctx, ns, name); err == nil && existing != nil {
		s.hub.DisconnectBridge(ns, name)
		_ = s.ax.DeleteTask(ctx, ns, name)
		return existing, nil
	}
	envMap := map[string]string{}
	customEnv := map[string]string{}
	if envList, ok := mapObj(tm, "spec")["env"].([]any); ok {
		for _, item := range envList {
			m := asMap(item)
			k := strings.TrimSpace(strVal(m["name"]))
			v := strVal(m["value"])
			if k == "" {
				continue
			}
			envMap[k] = v
			if !isInternalTaskEnvKey(k) {
				customEnv[k] = v
			}
		}
	}
	wsName := strings.TrimSpace(mapStr(tm, "spec", "workspace", "name"))
	if strings.HasPrefix(wsName, "platform-go-ws") {
		wsName = ""
	}
	toolMode := strings.ToLower(strings.TrimSpace(envMap["AX_TOOL_MODE"]))
	enabledTools := splitNonEmptyCSV(envMap["AX_ENABLED_TOOLS"])
	if toolMode == "" {
		if preset := strings.TrimSpace(envMap["AX_TOOL_PRESET"]); preset != "" {
			toolMode, enabledTools = resolveToolPreset(preset, enabledTools)
		} else {
			toolMode = "default"
		}
	}
	var mcpBindings []domain.MCPBinding
	if raw := strings.TrimSpace(envMap["AX_MCP_BINDINGS_JSON"]); raw != "" {
		_ = json.Unmarshal([]byte(raw), &mcpBindings)
	}
	var toolPerms map[string]string
	if raw := strings.TrimSpace(envMap["AX_TOOL_PERMISSIONS"]); raw != "" {
		_ = json.Unmarshal([]byte(raw), &toolPerms)
	}
	collabEnabled := envMap["AX_ENABLE_COLLAB"] == "1" || strings.EqualFold(envMap["AX_ENABLE_COLLAB"], "true")
	var collabTargets []string
	if raw := strings.TrimSpace(firstNonEmpty(envMap["AX_COLLAB_ALLOWED_AGENTS"], envMap["AX_ALLOWED_COLLAB_AGENTS"])); raw != "" && raw != "*" {
		collabTargets = splitNonEmptyCSV(raw)
	}
	webSearch := strings.EqualFold(strings.TrimSpace(envMap["AI_WEB_SEARCH"]), "true") || strings.TrimSpace(envMap["AI_WEB_SEARCH"]) == "1"
	var ownerID, ownerName string
	if rec := s.getTaskOwner(ctx, ns, name); rec != nil {
		ownerID, ownerName = rec.OwnerID, rec.OwnerUsername
	}
	h, _ := randomHexBytes(8)
	now := time.Now().UTC()
	saved, err := hs.UpsertHarnessAgent(ctx, domain.HarnessAgent{
		ID:              "ha-" + h,
		Atespace:        ns,
		Name:            name,
		Description:     strings.TrimSpace(mapStr(tm, "spec", "goal", "text")),
		ModelConfigID:   strings.TrimSpace(envMap["AI_MODEL_CONFIG_ID"]),
		Model:           defaultStr(envMap["AI_MODEL"], s.cfg.DefaultModel),
		SystemPrompt:    strings.TrimSpace(envMap["AGENT_SYSTEM_PROMPT"]),
		GatewayName:     defaultStr(mapStr(tm, "spec", "gateway", "name"), s.DefaultGatewayName()),
		WorkspaceName:   wsName,
		CPU:             defaultStr(envMap["AX_CPU_LIMIT"], s.defaultTaskCPU()),
		Memory:          defaultStr(envMap["AX_MEMORY_LIMIT"], s.defaultTaskMemory()),
		Image:           firstNonEmpty(envMap["AX_IMAGE"], mapStr(tm, "spec", "profile", "image"), mapStr(tm, "spec", "image"), s.runnerImage(harness.RunnerName, "")),
		WebSearch:       webSearch,
		CollabEnabled:   collabEnabled,
		CollabTargets:   collabTargets,
		ToolMode:        defaultStr(toolMode, "default"),
		EnabledTools:    enabledTools,
		SkillIDs:        splitNonEmptyCSV(envMap["AX_SKILL_IDS"]),
		MCPBindings:     mcpBindings,
		MCPJSON:         strings.TrimSpace(envMap["AX_MCP_JSON"]),
		ApprovalTools:   splitNonEmptyCSV(envMap["AX_APPROVAL_TOOLS"]),
		ToolPermissions: toolPerms,
		Env:             customEnv,
		SandboxState:    "none",
		MaxSteps:        0,
		ContextMaxTurns: 30,
		OwnerID:         ownerID,
		OwnerUsername:   ownerName,
		CreatedAt:       now,
		UpdatedAt:       now,
	})
	if err != nil {
		return nil, err
	}
	s.invalidateHarnessAgentCache(ctx, ns, name)
	s.hub.DisconnectBridge(ns, name)
	_ = s.ax.DeleteTask(ctx, ns, name)
	return &saved, nil
}

func splitNonEmptyCSV(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return dedupeTrimStrings(out)
}
