package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/NeverTeaser/apex/internal/domain"
)

// --- Smart Agents ---

func (s *HubService) canViewSmartAgentWithRole(ctx context.Context, a domain.SmartAgent, role string) bool {
	if p, ok := domain.AuthPrincipalFrom(ctx); ok && p.AuthType == "api_key" && !domain.PrincipalAllowsAgent(p, a.ID) {
		return false
	}
	return domain.IsAdmin(ctx) || (tenantRoleRank(role) >= 1 && (a.Visibility == "tenant" || domain.CanAccessOwner(ctx, a.OwnerID)))
}
func (s *HubService) canEditSmartAgentWithRole(ctx context.Context, a domain.SmartAgent, role string) bool {
	return domain.IsAdmin(ctx) || tenantRoleRank(role) >= 3 || (tenantRoleRank(role) >= 1 && a.OwnerID != "" && domain.CanAccessOwner(ctx, a.OwnerID))
}
func (s *HubService) canEditSmartAgent(ctx context.Context, a domain.SmartAgent) bool {
	if domain.IsAdmin(ctx) {
		return true
	}
	role, err := s.ResolveTenantRole(ctx, a.Atespace)
	return err == nil && s.canEditSmartAgentWithRole(ctx, a, role)
}
func (s *HubService) singleModelMap(ctx context.Context, modelConfigID string) map[string]domain.ModelConfig {
	out := map[string]domain.ModelConfig{}
	if modelConfigID != "" {
		if mc, err := s.meta.GetModelConfig(ctx, modelConfigID); err == nil && mc != nil {
			out[mc.ID] = *mc
		}
	}
	return out
}
func (s *HubService) enrichSmartAgent(ctx context.Context, a *domain.SmartAgent, modelMap map[string]domain.ModelConfig, agentNames map[string]string, role string) {
	if a.TargetTask != "" {
		a.Online, _, _ = s.hub.IsOnline(a.Atespace, a.TargetTask)
	}
	a.CanEdit, a.SkillCount, a.MCPCount = s.canEditSmartAgentWithRole(ctx, *a, role), len(a.SkillIDs), len(a.MCPBindings)
	if m, ok := modelMap[a.ModelConfigID]; ok {
		a.ModelName = m.Name
	}
	if len(a.ApprovalTools) == 0 {
		a.ApprovalTools = s.loadAgentApprovalTools(ctx, a.ID)
	}
	for i := range a.CallableAgents {
		if aid := strings.TrimSpace(a.CallableAgents[i].AgentID); aid != "" {
			if name := agentNames[aid]; name != "" {
				a.CallableAgents[i].AgentName = name
			} else if a.CallableAgents[i].AgentName == "" && s.meta != nil {
				if target, err := s.meta.GetSmartAgent(ctx, aid); err == nil && target != nil {
					a.CallableAgents[i].AgentName = target.Name
				}
			}
		}
	}
}
func (s *HubService) ListSmartAgents(ctx context.Context, atespace string) ([]domain.SmartAgent, error) {
	ns, role, err := s.tenantRoleAtLeast(ctx, atespace, "caller")
	if err != nil {
		return nil, err
	}
	var items []domain.SmartAgent
	var listErr error
	modelMap := map[string]domain.ModelConfig{}
	var wg sync.WaitGroup
	wg.Go(func() { items, listErr = wrapUp(s.meta.ListSmartAgents(ctx, ns)) })
	wg.Go(func() {
		if models, merr := s.meta.ListModelConfigs(ctx); merr == nil {
			for _, m := range models {
				modelMap[m.ID] = m
			}
		}
	})
	wg.Wait()
	if listErr != nil {
		return nil, listErr
	}
	agentNames, visible := make(map[string]string, len(items)), make([]domain.SmartAgent, 0, len(items))
	for _, a := range items {
		agentNames[a.ID] = a.Name
	}
	var missingCallable []string
	for _, a := range items {
		if s.canViewSmartAgentWithRole(ctx, a, role) {
			for _, c := range a.CallableAgents {
				if aid := strings.TrimSpace(c.AgentID); aid != "" && agentNames[aid] == "" && c.AgentName == "" {
					missingCallable = append(missingCallable, aid)
				}
			}
			visible = append(visible, a)
		}
	}
	for id, sa := range s.fetchSmartAgentsByIDs(ctx, missingCallable) {
		agentNames[id] = sa.Name
	}
	for i := range visible {
		s.enrichSmartAgent(ctx, &visible[i], modelMap, agentNames, role)
	}
	return visible, nil
}
func (s *HubService) GetSmartAgent(ctx context.Context, id string) (*domain.SmartAgent, error) {
	if err := s.requireMeta(""); err != nil {
		return nil, err
	} else if a, err := mustGet(ctx, id, s.meta.GetSmartAgent, "智能体不存在"); err != nil {
		return nil, err
	} else if role, _ := s.ResolveTenantRole(ctx, a.Atespace); !s.canViewSmartAgentWithRole(ctx, *a, role) {
		return nil, errForbid("无权访问智能体 %q", id)
	} else {
		s.enrichSmartAgent(ctx, a, s.singleModelMap(ctx, a.ModelConfigID), nil, role)
		return a, nil
	}
}
func ToPublicSmartAgentView(a domain.SmartAgent) domain.SmartAgentPublicView {
	return domain.SmartAgentPublicView{ID: a.ID, Name: a.Name, Description: a.Description, Icon: a.Icon, Visibility: a.Visibility, WelcomeMessage: a.WelcomeMessage, SuggestedPrompts: a.SuggestedPrompts, ToolPreset: a.ToolPreset, Online: a.Online, SkillCount: a.SkillCount, MCPCount: a.MCPCount, ModelName: a.ModelName, WebSearch: a.WebSearch, OwnerUsername: a.OwnerUsername, CanEdit: a.CanEdit, UpdatedAt: a.UpdatedAt}
}
func (s *HubService) UpsertSmartAgent(ctx context.Context, atespace string, req domain.UpsertSmartAgentRequest) (domain.SmartAgent, error) {
	if store, ok := s.meta.(interface{ PortalEnabled() bool }); ok && !store.PortalEnabled() {
		return domain.SmartAgent{}, errUnavail("Portal extension is not installed")
	}
	ns, role, err := s.tenantRoleAtLeast(ctx, atespace, "caller")
	name := strings.TrimSpace(req.Name)
	if err = firstErr(err, invalidIf(name == "", "智能体名称不能为空")); err != nil {
		return domain.SmartAgent{}, err
	}
	id, existing, err := prepareUpsert(ctx, req.ID, "agt-", 5, s.meta.GetSmartAgent, s.canEditSmartAgent, fmt.Sprintf("无权修改智能体 %q", req.ID))
	if err != nil {
		return domain.SmartAgent{}, err
	}
	prev := ptrOr(existing, domain.SmartAgent{})
	choose := func(in, pv, def string) string { return strings.ToLower(defaultStr(in, defaultStr(pv, def))) }
	visibility, promptMode, toolPreset, isolationMode := choose(req.Visibility, prev.Visibility, "private"), choose(req.PromptMode, prev.PromptMode, "override"), choose(req.ToolPreset, prev.ToolPreset, "none"), choose(req.IsolationMode, prev.IsolationMode, "session")
	isolationMode = pick(isolationMode == "dedicated", "dedicated", "session")
	// INV-07b: Spawning a dedicated sandbox requires developer role.
	if err := firstErr(invalidIf(visibility != "private" && visibility != "tenant", "可见范围仅支持 private 或 tenant"), invalidIf(promptMode != "override" && promptMode != "append", "提示词模式仅支持 override 或 append"), invalidIf(!slices.Contains([]string{"none", "readonly", "files", "full", "custom"}, toolPreset), "不支持的工具预设 %q", toolPreset), forbidIf(isolationMode == "dedicated" && tenantRoleRank(role) < 2, "创建独占沙箱底座需要 developer 权限")); err != nil {
		return domain.SmartAgent{}, err
	}
	targetTask, baseRunner := strings.TrimSpace(req.TargetTask), strings.TrimSpace(req.BaseRunner)
	if targetTask == "" && existing != nil && prev.IsolationMode == isolationMode && baseRunner == "" {
		targetTask = prev.TargetTask
	}
	if targetTask == "" {
		if targetTask, err = s.resolveDefaultHostTask(ctx, ns, id, isolationMode, baseRunner, strings.TrimSpace(req.ModelConfigID)); err != nil {
			return domain.SmartAgent{}, err
		}
	}
	ownerID, ownerUsername := preserveOwner(ctx, prev.OwnerID, prev.OwnerUsername)
	mcpBindings := make([]domain.SmartAgentMCPBinding, 0, len(req.MCPBindings))
	for _, b := range req.MCPBindings {
		if mid := strings.TrimSpace(b.MCPID); mid != "" {
			mcpBindings = append(mcpBindings, domain.SmartAgentMCPBinding{MCPID: mid, AllowedTools: dedupeTrimStrings(b.AllowedTools)})
		}
	}
	callable, seenAID, seenTask := make([]domain.SmartAgentCallableAgent, 0, len(req.CallableAgents)), map[string]bool{}, map[string]bool{}
	for _, c := range req.CallableAgents {
		if aid := strings.TrimSpace(c.AgentID); aid != "" {
			if !strings.EqualFold(aid, id) && !seenAID[strings.ToLower(aid)] {
				seenAID[strings.ToLower(aid)], callable = true, append(callable, domain.SmartAgentCallableAgent{AgentID: aid, AgentName: strings.TrimSpace(c.AgentName), Description: strings.TrimSpace(c.Description)})
			}
		} else if tn := strings.TrimSpace(c.TaskName); tn != "" && !seenTask[strings.ToLower(tn)] {
			seenTask[strings.ToLower(tn)], callable = true, append(callable, domain.SmartAgentCallableAgent{TaskName: tn, Description: strings.TrimSpace(c.Description)})
		}
	}
	approvalTools, webSearch := dedupeTrimStrings(req.ApprovalTools), req.WebSearch
	if webSearch == nil {
		webSearch = prev.WebSearch
	}
	saved, err := wrapUp(s.meta.UpsertSmartAgent(ctx, domain.SmartAgent{ID: id, Atespace: ns, Name: name, Description: strings.TrimSpace(req.Description), Icon: defaultStr(req.Icon, "sparkles"), Visibility: visibility, WelcomeMessage: strings.TrimSpace(req.WelcomeMessage), SuggestedPrompts: dedupeTrimStrings(req.SuggestedPrompts), TargetTask: targetTask, IsolationMode: isolationMode, ModelConfigID: strings.TrimSpace(req.ModelConfigID), WebSearch: webSearch, PromptMode: promptMode, SystemPrompt: strings.TrimSpace(req.SystemPrompt), ToolPreset: toolPreset, EnabledTools: dedupeTrimStrings(req.EnabledTools), ApprovalTools: approvalTools, SkillIDs: dedupeTrimStrings(req.SkillIDs), MCPBindings: mcpBindings, CallableAgents: callable, OwnerID: ownerID, OwnerUsername: ownerUsername}))
	if err == nil {
		saved.ApprovalTools = approvalTools
		s.saveAgentApprovalTools(ctx, saved.ID, approvalTools)
		s.recordSmartAgentVersion(ctx, saved, req.ChangeNote)
		s.RecordAudit(ctx, ns, "agent.upsert", "smart_agent", saved.ID, "ok", map[string]any{"name": saved.Name, "version": saved.ConfigVersion})
		s.enrichSmartAgent(ctx, &saved, s.singleModelMap(ctx, saved.ModelConfigID), nil, role)
	}
	return saved, err
}
func (s *HubService) resolveDefaultHostTask(ctx context.Context, ns, smartAgentID, isolationMode, baseRunner, modelConfigID string) (string, error) {
	desiredRunner, autoResume := defaultStr(baseRunner, "builtin-react"), true
	provision := func(taskName, errPrefix string) (string, error) {
		if _, err := s.CreateTask(context.Background(), domain.CreateTaskRequest{Name: taskName, Atespace: ns, Overwrite: true, Runner: desiredRunner, ModelConfigID: modelConfigID, GatewayName: s.DefaultGatewayName(), AutoResume: &autoResume}); err != nil {
			return "", fmt.Errorf("%s: %w", errPrefix, err)
		}
		return taskName, nil
	}
	if isolationMode == "dedicated" {
		return provision("sa-"+sanitizeSlug(smartAgentID, 24), "自动创建独占底座 Agent 失败")
	}
	if s.ax != nil {
		if resp, err := s.ax.ListTasks(ctx, ns); err == nil {
			var firstMatch, firstOnlineMatch, firstAny string
			eachAXItem(resp, "tasks", func(tm map[string]any, tName string) {
				if tName == "" {
					return
				}
				firstAny = defaultStr(firstAny, tName)
				if online, liveRunner, _ := s.hub.IsOnline(ns, tName); strings.EqualFold(defaultStr(liveRunner, taskEnvValue(tm, "AGENT_RUNNER")), desiredRunner) {
					firstMatch = defaultStr(firstMatch, tName)
					firstOnlineMatch = pick(online, defaultStr(firstOnlineMatch, tName), firstOnlineMatch)
				}
			})
			if chosen := firstNonEmpty(firstOnlineMatch, firstMatch, pick(strings.TrimSpace(baseRunner) == "", firstAny, "")); chosen != "" {
				return chosen, nil
			}
		}
	}
	return provision("shared-"+sanitizeSlug(desiredRunner, 16)+"-runtime", fmt.Sprintf("自动初始化 %s 基座实例失败", desiredRunner))
}
func taskEnvValue(task map[string]any, key string) string {
	env, _ := mapObj(task, "spec")["env"].([]any)
	for _, item := range env {
		if m := asMap(item); strVal(m["name"]) == key {
			return strings.TrimSpace(strVal(m["value"]))
		}
	}
	return ""
}
func (s *HubService) DeleteSmartAgent(ctx context.Context, id string) error {
	if err := s.requireMeta(""); err != nil {
		return err
	}
	return deleteOwned(ctx, s, id, "智能体不存在", "无权删除该智能体", s.meta.GetSmartAgent, s.canEditSmartAgent, s.meta.DeleteSmartAgent, false, nil)
}

// --- Masked External Facade for Smart Agents (/api/v1/agents/{id}/*) ---

func callerSessionPrefix(ctx context.Context, smartAgentID string) string {
	callerType, callerID, callerName := domain.CallerIdentityFrom(ctx)
	// INV-03c: Include full smartAgentID in hash so >20-char IDs sharing a sanitized prefix never collide.
	raw := smartAgentID + "|" + callerType + ":" + callerID + ":" + callerName + pick(domain.EndUserIDFrom(ctx) != "", ":eu:"+domain.EndUserIDFrom(ctx), "")
	sum := sha256.Sum256([]byte(raw))
	return "sa_" + sanitizeSlug(smartAgentID, 20) + "_" + hex.EncodeToString(sum[:4]) + "_"
}
func MapSmartAgentSessionID(ctx context.Context, smartAgentID, userSessionID string) (string, string, error) {
	if cleanUserSID, err := NormalizeSessionID(userSessionID); err != nil {
		return "", "", err
	} else {
		return cleanUserSID, prefixSessionID(callerSessionPrefix(ctx, smartAgentID), cleanUserSID, 10), nil
	}
}
func withSmartAgentHostAccess(ctx context.Context, targetTask string) context.Context {
	if p, ok := domain.AuthPrincipalFrom(ctx); ok && p.AuthType == "api_key" && !domain.PrincipalAllowsAgent(p, targetTask) {
		p.AllowedAgents = append(slices.Clone(p.AllowedAgents), targetTask)
		return domain.WithAuthPrincipal(ctx, p)
	}
	return ctx
}
func (s *HubService) PrepareSmartAgentChat(ctx context.Context, id, userSessionID, modelOverride string) (PreparedSmartAgentChat, error) {
	if sa, err := s.GetSmartAgent(ctx, id); err != nil {
		return PreparedSmartAgentChat{}, err
	} else if sa.TargetTask == "" {
		return PreparedSmartAgentChat{}, errUnavail("智能体尚未绑定底层运行实例")
	} else if userSID, mappedSID, err := MapSmartAgentSessionID(ctx, sa.ID, userSessionID); err != nil {
		return PreparedSmartAgentChat{}, err
	} else {
		return PreparedSmartAgentChat{SmartAgent: *sa, UserSessionID: userSID, MappedSessionID: mappedSID, Model: defaultStr(modelOverride, s.lookupModelID(ctx, sa.ModelConfigID)), ExecCtx: withSmartAgentHostAccess(ctx, sa.TargetTask)}, nil
	}
}
func (s *HubService) InvokeSmartAgent(ctx context.Context, id string, req domain.InvokeRequest) (domain.SmartAgentInvokeResult, error) {
	prep, err := s.PrepareSmartAgentChat(ctx, id, req.SessionID, req.Model)
	if err != nil {
		return domain.SmartAgentInvokeResult{}, err
	}
	sa, invReq := prep.SmartAgent, req
	invReq.SessionID, invReq.Model = prep.MappedSessionID, prep.Model
	res, err := s.invokeTask(prep.ExecCtx, invokeOpts{atespace: sa.Atespace, taskName: sa.TargetTask, smartAgentID: sa.ID, smartAgentName: sa.Name, configVersion: sa.ConfigVersion, source: domain.RunSourceAPIInvoke, req: invReq})
	return domain.SmartAgentInvokeResult{AgentID: sa.ID, AgentName: sa.Name, RunID: res.RunID, TraceID: res.TraceID, SessionID: prep.UserSessionID, Status: res.Status, Content: res.Content, Steps: res.Steps, Artifacts: res.Artifacts, DurationMs: res.DurationMs, FirstTokenMs: res.FirstTokenMs, InputTokens: res.InputTokens, OutputTokens: res.OutputTokens, EstimatedCost: res.EstimatedCost, CostCurrency: res.CostCurrency, CallbackURL: res.CallbackURL, Error: res.Error}, err
}
func (s *HubService) ListSmartAgentSessions(ctx context.Context, id string) ([]domain.TaskSessionSummary, error) {
	if sa, err := s.GetSmartAgent(ctx, id); err != nil {
		return nil, err
	} else if s.meta == nil || sa.TargetTask == "" {
		return []domain.TaskSessionSummary{}, nil
	} else {
		all, err := wrapUp(s.meta.ListTaskSessions(ctx, sa.Atespace, sa.TargetTask))
		prefix, out := callerSessionPrefix(ctx, sa.ID), []domain.TaskSessionSummary{}
		for _, sess := range all {
			if trimmed, ok := strings.CutPrefix(sess.SessionID, prefix); ok {
				sess.SessionID = defaultStr(trimmed, "default")
				sess.ExtraEnv = maskSessionExtraEnv(sess.ExtraEnv)
				out = append(out, sess)
			}
		}
		return out, err
	}
}
func (s *HubService) CreateSmartAgentSession(ctx context.Context, id string, req domain.CreateSessionRequest) (domain.TaskSessionSummary, error) {
	sa, err := s.GetSmartAgent(ctx, id)
	if err != nil {
		return domain.TaskSessionSummary{}, err
	}
	if sa.TargetTask == "" {
		return domain.TaskSessionSummary{}, errUnavail("智能体「%s」尚未绑定运行底座", sa.Name)
	}
	rawSID := defaultStr(req.SessionID, "sess-"+strings.TrimPrefix(NewReqID(), "req-")[:8])
	userSID, mappedSID, err := MapSmartAgentSessionID(ctx, sa.ID, rawSID)
	if err != nil {
		return domain.TaskSessionSummary{}, err
	}
	req.SessionID = mappedSID
	// INV-04: mappedSID already encodes X-End-User-Id; strip EndUserID before persisting to avoid double-prefixing.
	execCtx := domain.WithEndUserID(withSmartAgentHostAccess(ctx, sa.TargetTask), "")
	res, err := s.CreateTaskSessionWithConfig(execCtx, sa.Atespace, sa.TargetTask, req)
	if err != nil {
		return domain.TaskSessionSummary{}, err
	}
	res.SessionID = userSID
	res.EndUserID = domain.EndUserIDFrom(ctx)
	return res, nil
}
func (s *HubService) LoadSmartAgentMessages(ctx context.Context, id, userSessionID string) ([]domain.TranscriptMessage, string, error) {
	if sa, err := s.GetSmartAgent(ctx, id); err != nil {
		return nil, "", err
	} else if userSID, mappedSID, err := MapSmartAgentSessionID(ctx, sa.ID, userSessionID); err != nil {
		return nil, "", err
	} else {
		// INV-04: mappedSID already encodes X-End-User-Id; strip EndUserID before LoadTranscript to prevent double-prefixing.
		return s.LoadTranscript(domain.WithEndUserID(withSmartAgentHostAccess(ctx, sa.TargetTask), ""), sa.Atespace, sa.TargetTask, mappedSID), userSID, nil
	}
}
