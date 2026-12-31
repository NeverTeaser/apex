package service

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/workspace"
)

func (s *HubService) enrichTaskBridge(t map[string]any, ns, name string, owner *domain.TaskOwnerRecord) {
	online, runner, lastActive := s.hub.IsOnline(ns, name)
	lastStr := ""
	if !lastActive.IsZero() {
		lastStr = lastActive.Format(time.RFC3339)
	}
	t["bridge"] = map[string]any{"online": online, "runner": runner, "last_active": lastStr}
	if owner != nil {
		t["owner_id"], t["owner_username"] = owner.OwnerID, owner.OwnerUsername
	}
	maskTaskSecretEnv(t)
}

func (s *HubService) getTaskOwner(ctx context.Context, ns, name string) (rec *domain.TaskOwnerRecord) {
	if s.meta != nil {
		rec, _ = s.meta.GetTaskOwner(ctx, ns, name)
	}
	return rec
}

func (s *HubService) ListTasks(ctx context.Context, atespace string) (map[string]any, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (map[string]any, error) {
		var resp map[string]any
		var listErr error
		var harnessList []domain.HarnessAgent
		artCounts, taskOwners, wg := map[string]int{}, map[string]domain.TaskOwnerRecord(nil), sync.WaitGroup{}
		wg.Go(func() { resp, listErr = s.ax.ListTasks(ctx, ns) })
		if s.harness != nil {
			if hs, ok := s.harnessStore(); ok {
				wg.Go(func() { harnessList, _ = hs.ListHarnessAgents(ctx, ns) })
			}
		}
		if am, ok := s.meta.(artifactMetaStore); ok {
			wg.Go(func() {
				withTimeout(ctx, 2*time.Second, func(lctx context.Context) {
					if counts, err := am.CountArtifactsByTask(lctx, ns); err == nil {
						artCounts = counts
					}
				})
			})
		} else if s.store != nil {
			wg.Go(func() {
				withTimeout(ctx, 2*time.Second, func(lctx context.Context) {
					if objs, err := s.store.ListObjects(lctx, ns+"/"); err == nil {
						for _, o := range objs {
							if parts := strings.SplitN(o.Key, "/", 3); len(parts) == 3 {
								artCounts[parts[1]]++
							}
						}
					}
				})
			})
		}
		if s.meta != nil {
			wg.Go(func() { taskOwners, _ = s.meta.ListTaskOwners(ctx, ns) })
		}
		wg.Wait()
		if listErr != nil && len(harnessList) == 0 {
			return nil, errUp(listErr)
		}
		if resp == nil {
			resp = map[string]any{"tasks": []any{}}
		}
		visible := []any{}
		seen := map[string]bool{}
		p, hasP := domain.AuthPrincipalFrom(ctx)
		for _, ha := range harnessList {
			if !hasP || domain.PrincipalAllowsAgent(p, ha.Name) {
				seen[ha.Name] = true
				visible = append(visible, s.harnessAgentToTaskMap(ha, artCounts[ha.Name]))
			}
		}
		eachAXItem(resp, "tasks", func(t map[string]any, name string) {
			if !seen[name] && !isInternalLazySandboxTask(t) && (!hasP || domain.PrincipalAllowsAgent(p, name)) {
				ownerRec := taskOwners[name]
				t["artifact_count"] = artCounts[name]
				s.enrichTaskBridge(t, defaultStr(mapStr(t, "metadata", "atespace"), ns), name, &ownerRec)
				visible = append(visible, t)
			}
		})
		resp["tasks"] = visible
		return resp, nil
	})
}

func (s *HubService) GetTask(ctx context.Context, atespace, name string) (map[string]any, error) {
	return withTask(ctx, s, atespace, name, false, func(ns string) (map[string]any, error) {
		if s.harness != nil {
			if ha, err := s.getHarnessAgent(ctx, ns, name); err == nil && ha != nil {
				return s.harnessAgentToTaskMap(*ha, 0), nil
			}
		}
		resp, err := s.ax.GetTask(ctx, ns, name)
		if err != nil {
			if isNotFoundError(err) {
				return nil, errNotFound("Agent %s/%s 不存在或已删除", ns, name)
			}
			return nil, errUp(err)
		}
		s.enrichTaskBridge(resp, ns, name, s.getTaskOwner(ctx, ns, name))
		return resp, nil
	})
}

func (s *HubService) EnsureTaskExists(ctx context.Context, atespace, taskName string) error {
	ns := s.normalizeAtespace(atespace)
	if s.isHarnessAgent(ctx, ns, taskName) {
		return nil
	}
	if s.ax == nil {
		return nil
	}
	if _, err := s.ax.GetTask(ctx, ns, taskName); err != nil {
		if isNotFoundError(err) {
			s.hub.DisconnectBridge(ns, taskName)
			return errNotFound("Agent %s/%s 不存在或已删除", ns, taskName)
		}
		if online, _, _ := s.hub.IsOnline(ns, taskName); online {
			return nil
		}
		return errUp(err)
	}
	return nil
}

// IsTaskDeleted reports true only when AX explicitly returns NotFound for the task.
func (s *HubService) IsTaskDeleted(ctx context.Context, atespace, taskName string) bool {
	if s.isHarnessAgent(ctx, atespace, taskName) {
		return false
	}
	if s.ax == nil {
		return false
	}
	_, err := s.ax.GetTask(ctx, s.normalizeAtespace(atespace), taskName)
	return isNotFoundError(err)
}

func (s *HubService) CreateTask(ctx context.Context, req domain.CreateTaskRequest) (map[string]any, error) {
	req.Name, req.GatewayName = strings.TrimSpace(req.Name), strings.TrimSpace(req.GatewayName)
	if err := firstErr(invalidIf(req.Name == "", "name is required"), invalidIf(!taskNameRegexp.MatchString(req.Name), "实例名称仅允许小写字母、数字和连字符（不能包含空格或斜杠）")); err != nil {
		return nil, err
	}
	targetNS := s.activeTenantOf(ctx, req.Atespace)
	var modelCfg *domain.ModelConfig
	if strings.TrimSpace(req.ModelConfigID) != "" {
		var err error
		if modelCfg, err = s.resolveModelConfigForTenant(ctx, targetNS, req.ModelConfigID); err != nil {
			return nil, err
		}
	} else {
		modelCfg, _ = s.resolveModelConfigForTenant(ctx, targetNS, "")
	}
	mc := ptrOr(modelCfg, domain.ModelConfig{Reasoning: true})
	if req.GatewayName = defaultStr(req.GatewayName, mc.GatewayName); req.GatewayName == "" {
		return nil, errInvalid("gateway_name is required")
	}
	return withTask(ctx, s, req.Atespace, req.Name, true, func(ns string) (map[string]any, error) {
		if req.GatewayName == s.DefaultGatewayName() {
			s.ensureTenantDefaultGateway(ctx, ns)
		}
		runner := defaultStr(req.Runner, "builtin-react")
		actualBridgeRunner, cliCmd, defWS, defImg := runner, strings.TrimSpace(req.CLICommand), cmp.Or(map[string]string{"omp": "platform-omp-ws", "pi": "platform-pi-ws"}[runner], "platform-go-ws"), s.runnerImage(runner, "")
		mcpJSON, systemPrompt, skills, toolPreset := strings.TrimSpace(req.MCPJSON), strings.TrimSpace(req.SystemPrompt), slices.Clone(req.Skills), strings.ToLower(strings.TrimSpace(req.ToolPreset))
		rawMCPJSON := mcpJSON
		toolPreset = pick(toolPreset == "all", "full", toolPreset)
		toolPreset = pick(toolPreset == "" && len(req.EnabledTools) > 0, "custom", toolPreset)
		if !slices.Contains([]string{"", "full", "default", "files", "readonly", "none", "custom"}, toolPreset) {
			return nil, errInvalid("不支持的工具策略 %q", req.ToolPreset)
		}
		toolMode, enabledTools := resolveToolPreset(toolPreset, req.EnabledTools)
		var resolvedSkillIDs []string
		skills, resolvedSkillIDs = s.resolveSkillsByIDs(ctx, ns, req.SkillIDs, skills)
		resolvedMemoryIDs, memErr := s.resolveAgentMemoryIDs(ctx, ns, req.MemoryIDs)
		if memErr != nil {
			return nil, memErr
		}
		mcpJSON, resolvedMCPBindings, err := s.resolveMCPBindingsToJSON(ctx, ns, req.MCPBindings, mcpJSON)
		if err != nil {
			return nil, err
		}
		var extraFiles []domain.TemplateFile
		customTemplateImg := ""
		if ct := s.findCustomTemplate(ctx, runner); ct != nil && s.canBindTenantResource(ns, ct.TenantID, ct.IsShared) {
			actualBridgeRunner, cliCmd, defWS, defImg, extraFiles = defaultStr(ct.BaseRunner, "cli-json"), defaultStr(cliCmd, ct.Command), ct.DefaultWorkspace, s.runnerImage(defaultStr(ct.BaseRunner, "cli-json"), ct.Image), ct.Files
			customTemplateImg = strings.TrimSpace(ct.Image)
			req.Model, mcpJSON, rawMCPJSON, systemPrompt, skills = defaultStr(req.Model, ct.DefaultModel), defaultStr(mcpJSON, ct.MCPJSON), defaultStr(rawMCPJSON, strings.TrimSpace(ct.MCPJSON)), defaultStr(systemPrompt, ct.SystemPrompt), append(slices.Clone(ct.Skills), skills...)
		}
		var js map[string]any
		reqCPU, reqMem, wsPath := strings.TrimSpace(req.CPULimit), strings.TrimSpace(req.MemoryLimit), defaultStr(req.WorkspacePath, "/workspace")
		apiProtocol, protoErr := normalizeAPIProtocol(mc.APIProtocol)
		toolPerms, permErr := normalizeToolPermissions(req.ToolPermissions)
		var agentEffort string
		var effortErr error
		if req.ReasoningEffort != nil {
			agentEffort, effortErr = normalizeReasoningEffort(*req.ReasoningEffort)
		}
		if err := firstErr(
			invalidIf((actualBridgeRunner == "cli-json" || actualBridgeRunner == "acp") && cliCmd == "", "cli_command is required when runner="+actualBridgeRunner),
			invalidIf(mcpJSON != "" && json.Unmarshal([]byte(mcpJSON), &js) != nil, "mcp_json 格式不合法"),
			workspace.ValidateResourceLimits(reqCPU, reqMem),
			invalidIf(!strings.HasPrefix(wsPath, "/") || strings.Contains(wsPath, ".."), "workspace_path 必须是以 / 开头的合法绝对路径（如 /workspace）"),
			protoErr,
			permErr,
			effortErr,
		); err != nil {
			return nil, err
		}
		if isExternalRuntime(actualBridgeRunner) && !domain.IsAdmin(ctx) {
			if err := s.RequireTenantAccess(ctx, ns, "developer"); err != nil {
				return nil, errForbid("外部运行时（omp/pi/acp/cli-json）仅限开发者或管理员使用")
			}
		}
		wsPath, effectiveCPU, effectiveMem, wsName := path.Clean(wsPath), defaultStr(reqCPU, s.defaultTaskCPU()), defaultStr(reqMem, s.defaultTaskMemory()), strings.TrimSpace(req.WorkspaceName)
		if actualBridgeRunner == "builtin-react" {
			if s.harness == nil || s.meta == nil {
				return nil, errUnavail("builtin-react 需要启用控制面 Harness 与 PostgreSQL")
			}
			resolvedEnv, envErr := s.resolveTaskEnv(ctx, ns, runner, actualBridgeRunner, req.EnvProfileIDs, req.ExtraEnv)
			if envErr != nil {
				return nil, envErr
			}
			effectiveWebSearch := pick(modelCfg != nil, mc.WebSearch && ptrOr(req.WebSearch, mc.WebSearch), ptrOr(req.WebSearch, false))
			var collabTargets []string
			if req.EnableCollab && len(req.CollabAllowedAgents) > 0 && !slices.ContainsFunc(req.CollabAllowedAgents, func(a string) bool { return strings.TrimSpace(a) == "*" }) {
				collabTargets = slices.DeleteFunc(dedupeTrimStrings(req.CollabAllowedAgents), func(a string) bool { return a == req.Name })
			}
			return s.createHarnessAgent(ctx, ns, req, mc, systemPrompt, defaultStr(customTemplateImg, defImg), resolvedSkillIDs, resolvedMemoryIDs, resolvedMCPBindings, rawMCPJSON, toolPerms, resolvedEnv.Vars, effectiveCPU, effectiveMem, agentEffort, effectiveWebSearch, toolMode, enabledTools, collabTargets)
		}
		if !req.Overwrite {
			if err := s.CheckTaskQuota(ctx, ns); err != nil {
				return nil, err
			}
		}
		var taskProfileOverride map[string]any
		if wsName == "" {
			baseWS := workspace.SystemNameForResources(defWS, effectiveCPU, effectiveMem)
			var werr error
			wsName, werr = s.ensureSystemWorkspaceForRunner(ctx, ns, baseWS, req.GatewayName, defImg, actualBridgeRunner, effectiveCPU, effectiveMem, extraFiles)
			if werr != nil {
				return nil, errUp(werr)
			}
		} else {
			wsImg, wsCPU, wsMem := "", effectiveCPU, effectiveMem
			if wsObj, werr := s.ax.GetWorkspace(ctx, ns, wsName); werr == nil && wsObj != nil {
				wsImg = strings.TrimSpace(mapStr(wsObj, "spec", "profile", "image"))
				wsCPU = defaultStr(mapStr(wsObj, "spec", "profile", "resources", "limits", "cpu"), wsCPU)
				wsMem = defaultStr(mapStr(wsObj, "spec", "profile", "resources", "limits", "memory"), wsMem)
			}
			effectiveCPU, effectiveMem = defaultStr(reqCPU, wsCPU), defaultStr(reqMem, wsMem)
			requiresRunnerImg := actualBridgeRunner == "omp" || actualBridgeRunner == "pi" || customTemplateImg != ""
			wsIsOtherBuiltinImg := wsImg != "" && defImg != "" && wsImg != defImg && (wsImg == s.cfg.DefaultImage || wsImg == s.cfg.OMPImage || wsImg == s.cfg.PiImage)
			targetImg := pick(requiresRunnerImg && wsIsOtherBuiltinImg, defImg, defaultStr(wsImg, defImg))
			imgMismatch := targetImg != "" && wsImg != "" && targetImg != wsImg
			if imgMismatch || effectiveCPU != wsCPU || effectiveMem != wsMem {
				taskProfileOverride = axProfile(targetImg, effectiveCPU, effectiveMem)
			}
		}
		resolvedEnv, err := s.resolveTaskEnv(ctx, ns, runner, actualBridgeRunner, req.EnvProfileIDs, req.ExtraEnv)
		if err != nil {
			return nil, err
		}
		ipHints, collabAllow, hasToolLimit := "", "", toolPreset != "" && toolPreset != "full" && toolPreset != "default"
		if gm, _ := s.findGateway(ctx, ns, req.GatewayName); gm != nil {
			s.ensureGatewayPlatformRule(ctx, ns, req.GatewayName, gm)
			ipHints = buildGatewayIPHints(gm, s.EgressAliasDomain())
		}
		if req.EnableCollab && len(req.CollabAllowedAgents) > 0 && !slices.ContainsFunc(req.CollabAllowedAgents, func(a string) bool { return strings.TrimSpace(a) == "*" }) {
			collabAllow = strings.Join(slices.DeleteFunc(dedupeTrimStrings(req.CollabAllowedAgents), func(a string) bool { return a == req.Name }), ",")
		}
		effectiveWebSearch := pick(modelCfg != nil, mc.WebSearch && ptrOr(req.WebSearch, mc.WebSearch), ptrOr(req.WebSearch, false))
		env := make([]any, 0, 32)
		for _, p := range [][2]string{
			{"AX_PLATFORM_URL", s.cfg.BridgeBaseURL()}, {"AX_TASK_NAME", req.Name}, {"AX_ATESPACE", ns}, {"AX_BRIDGE_TOKEN", s.ScopedAgentBridgeToken(ns, req.Name)}, {"AX_WORKSPACE_DIR", wsPath},
			{"AGENT_RUNNER", actualBridgeRunner}, {"AGENT_OFFLINE", fmt.Sprintf("%t", ptrOr(req.Offline, true))}, {"AI_BASE_URL", defaultStr(mc.BaseURL, s.cfg.DefaultAIBaseURL)},
			{"AI_MODEL", defaultStr(req.Model, defaultStr(mc.ModelID, s.cfg.DefaultModel))}, {"AI_API_PROTOCOL", apiProtocol}, {"AI_AUTH_HEADER_MODE", pick(strings.EqualFold(strings.TrimSpace(mc.HeaderName), "x-api-key"), "x-api-key", "bearer")},
			{"AI_CONTEXT_WINDOW", fmt.Sprintf("%d", pick(mc.ContextWindow > 0, mc.ContextWindow, 131072))}, {"AI_MAX_TOKENS", fmt.Sprintf("%d", pick(mc.MaxTokens > 0, mc.MaxTokens, 16384))},
			{"AI_REASONING", fmt.Sprintf("%t", mc.Reasoning)}, {"AI_WEB_SEARCH", fmt.Sprintf("%t", effectiveWebSearch)}, {"OPENAI_API_KEY", "placeholder"}, {"ANTHROPIC_API_KEY", "placeholder"},
		} {
			env = append(env, map[string]any{"name": p[0], "value": p[1]})
		}
		for _, p := range [][2]string{
			{"AI_MODEL_CONFIG_ID", mc.ID}, {"AI_REASONING_EFFORT", cmp.Or(agentEffort, mc.ReasoningEffort)}, {"AGENT_CLI_CMD", cliCmd}, {"AGENT_SYSTEM_PROMPT", systemPrompt}, {"AGENT_DESCRIPTION", strings.TrimSpace(req.Goal)}, {"AX_EGRESS_IP_HINTS", ipHints}, {"AX_MCP_JSON", mcpJSON},
			{"AX_SKILL_IDS", strings.Join(resolvedSkillIDs, ",")}, {"AX_MEMORY_IDS", strings.Join(resolvedMemoryIDs, ",")}, {"AX_CPU_LIMIT", effectiveCPU}, {"AX_MEMORY_LIMIT", effectiveMem}, {"AX_TEAM_ID", strings.TrimSpace(req.TeamID)},
			{"AX_ENV_PROFILE_IDS", strings.Join(resolvedEnv.ExplicitIDs, ",")}, {"AX_AUTO_ENV_PROFILE_IDS", strings.Join(resolvedEnv.AutoAppliedIDs, ",")}, {"AX_MANAGED_ENV_KEYS", strings.Join(resolvedEnv.ManagedKeys, ",")},
			{"AX_SECRET_ENV_KEYS", strings.Join(resolvedEnv.SecretKeys, ",")}, {"AX_MCP_BINDINGS_JSON", jsonStrIf(len(resolvedMCPBindings) > 0, resolvedMCPBindings)}, {"AX_SKILLS_JSON", jsonStrIf(len(skills) > 0, skills)},
			{"AX_TOOL_PRESET", pick(hasToolLimit, toolPreset, "")}, {"AX_TOOL_MODE", pick(hasToolLimit && toolMode != "default", toolMode, "")}, {"AX_ENABLED_TOOLS", pick(hasToolLimit, strings.Join(enabledTools, ","), "")},
			{"AX_APPROVAL_TOOLS", strings.Join(dedupeTrimStrings(req.ApprovalTools), ",")},
			{"AX_TOOL_PERMISSIONS", jsonStrIf(len(toolPerms) > 0, toolPerms)},
			{"AX_ENABLE_COLLAB", pick(req.EnableCollab, "1", "")}, {"AX_COLLAB_ALLOWED_AGENTS", collabAllow},
		} {
			appendIf(&env, p[1] != "", any(map[string]any{"name": p[0], "value": p[1]}))
		}
		for _, k := range slices.Sorted(maps.Keys(resolvedEnv.Vars)) {
			env = append(env, map[string]any{"name": k, "value": resolvedEnv.Vars[k]})
		}
		labels := map[string]string{"platform": "ax-agent-hub", "runner": runner}
		if tid := strings.TrimSpace(req.TeamID); tid != "" {
			labels["team"] = tid
		}
		if req.EnableCollab {
			labels["collab"] = "enabled"
		}
		bootCmd := workspace.BridgeBootCmd(wsPath, s.cfg.BridgeBaseURL()+"/downloads/agent-bridge", s.bridgeBinarySHA256())
		taskSpec := map[string]any{"workspace": map[string]any{"name": wsName, "path": wsPath}, "gateway": map[string]any{"name": req.GatewayName}, "goal": map[string]any{"text": defaultStr(req.Goal, "Managed AI agent sandbox hosted on AX Agent Hub.")}, "commands": []string{"sh", "-c", bootCmd}, "env": env, "debug": true}
		mapSetIf(taskSpec, "profile", taskProfileOverride != nil, taskProfileOverride)
		task := axResource("Task", ns, req.Name, taskSpec)
		mapObj(task, "metadata")["labels"] = labels
		var prevRec domain.TaskOwnerRecord
		if req.Overwrite {
			prevRec = ptrOr(s.getTaskOwner(ctx, ns, req.Name), prevRec)
			if existing, gerr := s.ax.GetTask(ctx, ns, req.Name); gerr == nil && existing != nil {
				s.AbortRunningRunsForTask(ctx, ns, req.Name, "实例正在重新创建")
				s.hub.DisconnectBridge(ns, req.Name)
				if derr := s.ax.DeleteTask(ctx, ns, req.Name); derr != nil {
					return nil, errUp(derr)
				}
				s.finishStart(ctx, ns, req.Name, 0, "", "deleted")
			}
		}
		ownerID, ownerUsername := preserveOwner(ctx, prevRec.OwnerID, prevRec.OwnerUsername)
		var resp map[string]any
		for range pick(req.Overwrite, 6, 1) {
			if resp, err = s.ax.CreateTask(ctx, task); err == nil || !req.Overwrite || !isAlreadyExists(err) {
				break
			}
			select {
			case <-ctx.Done():
				return nil, errWrap(domain.ErrTimeout, "%v", ctx.Err())
			case <-time.After(400 * time.Millisecond):
			}
		}
		if err != nil {
			return nil, errUp(err)
		}
		if s.meta != nil {
			_ = s.meta.UpsertTaskOwner(ctx, domain.TaskOwnerRecord{Atespace: ns, TaskName: req.Name, OwnerID: ownerID, OwnerUsername: ownerUsername})
		}
		if ptrOr(req.AutoResume, true) {
			if resumed, rerr := s.resumeInstance(ctx, ns, req.Name, "create"); rerr == nil {
				resp = resumed
			} else {
				s.log.Warn("auto-resume failed after task creation", "atespace", ns, "task", req.Name, "error", rerr)
			}
		}
		maskTaskSecretEnv(resp)
		return resp, nil
	})
}

func (s *HubService) SuspendTask(ctx context.Context, atespace, name string) (map[string]any, error) {
	return withTask(ctx, s, atespace, name, true, func(ns string) (map[string]any, error) {
		if s.harness != nil {
			if ha, err := s.getHarnessAgent(ctx, ns, name); err == nil && ha != nil {
				s.AbortRunningRunsForTask(ctx, ns, name, "实例已休眠")
				if ha.SandboxTaskName != "" && s.ax != nil {
					if ha.SnapshotDirty {
						_ = s.saveSharedAgentSnapshotBestEffort(ctx, ns, name, ha.SandboxTaskName)
					}
					s.hub.DisconnectBridge(ns, ha.SandboxTaskName)
					_, _ = s.ax.SuspendTask(ctx, ns, ha.SandboxTaskName)
					if hs, ok := s.harnessStore(); ok {
						_ = hs.UpdateHarnessSandboxState(ctx, ns, name, ha.SandboxTaskName, "suspended", ha.SandboxLastUsedAt)
						s.invalidateHarnessAgentCache(ctx, ns, name)
					}
					ha.SandboxState = "suspended"
				}
				return s.harnessAgentToTaskMap(*ha, 0), nil
			}
		}
		s.AbortRunningRunsForTask(ctx, ns, name, "实例已休眠")
		result, err := s.ax.SuspendTask(ctx, ns, name)
		if err != nil {
			if isNotFoundError(err) {
				s.hub.DisconnectBridge(ns, name)
				return nil, errNotFound("Agent %s/%s 不存在或已删除", ns, name)
			}
			return nil, errUp(err)
		}
		s.finishStart(ctx, ns, name, 0, "", "suspended")
		maskTaskSecretEnv(result) // INV-16b
		return result, nil
	})
}

func (s *HubService) ResumeTask(ctx context.Context, atespace, name string) (map[string]any, error) {
	return withTask(ctx, s, atespace, name, true, func(ns string) (map[string]any, error) {
		if s.harness != nil {
			if ha, err := s.getHarnessAgent(ctx, ns, name); err == nil && ha != nil {
				return s.harnessAgentToTaskMap(*ha, 0), nil
			}
		}
		if online, _, _ := s.hub.IsOnline(ns, name); !online {
			if err := s.CheckTaskQuota(ctx, ns); err != nil {
				return nil, err
			}
		}
		result, err := s.resumeInstance(ctx, ns, name, "manual")
		if err != nil {
			if isNotFoundError(err) {
				s.hub.DisconnectBridge(ns, name)
				return nil, errNotFound("Agent %s/%s 不存在或已删除", ns, name)
			}
			return nil, errUp(err)
		}
		maskTaskSecretEnv(result) // INV-16b
		return result, nil
	})
}

func (s *HubService) DeleteTask(ctx context.Context, atespace, name string) error {
	ns, err := s.taskScope(ctx, atespace, name, true)
	if err != nil {
		return err
	}
	if s.harness != nil {
		if deleted, derr := s.deleteHarnessAgent(ctx, ns, name); derr != nil {
			return derr
		} else if deleted {
			return nil
		}
	}
	s.AbortRunningRunsForTask(ctx, ns, name, "实例已删除")
	s.hub.DisconnectBridge(ns, name)
	err = s.ax.DeleteTask(ctx, ns, name)
	if err == nil || isNotFoundError(err) {
		s.finishStart(ctx, ns, name, 0, "", "deleted")
		if s.meta != nil {
			_ = s.meta.DeleteTaskOwner(ctx, ns, name)
			if am, ok := s.meta.(artifactMetaStore); ok {
				_ = am.DeleteTaskArtifactMeta(ctx, ns, name)
			}
		}
		if isNotFoundError(err) {
			return errNotFound("Agent %s/%s 不存在或已删除", ns, name)
		}
		return nil
	}
	return errUp(err)
}
