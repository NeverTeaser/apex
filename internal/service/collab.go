package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const maxSmartAgentCallDepth = 3

type (
	teamGetter interface {
		GetTeam(ctx context.Context, id string) (*domain.AgentTeam, error)
	}
	collabDispatchSpec struct {
		ns, boardTeam, rawTeamID, workerTask, sessionID, templateOrAgentID string
		targetAgentID, targetAgentName, targetModel, targetModelConfigID   string
		configVersion                                                      int64
		nextDepth                                                          int
		callerLabel, callerAgentID, errPrefix                              string
		rollbackBudget                                                     func()
	}
)

func isSmartTeam(t *domain.AgentTeam) bool {
	return t != nil && (t.Mode == "smart_agent" || t.LeaderAgentID != "")
}
func (s *HubService) loadTeams(ctx context.Context) (out []domain.AgentTeam) {
	if s.meta != nil {
		if list, err := s.meta.ListTeams(ctx); err == nil {
			return list
		} else {
			s.log.Warn("load teams from postgres failed", "error", err)
		}
	}
	s.loadJSON(ctx, teamsRegistryKey, &out)
	return out
}
func (s *HubService) findTeam(ctx context.Context, teamID string) *domain.AgentTeam {
	if tg, ok := s.meta.(teamGetter); ok {
		if t, err := tg.GetTeam(ctx, teamID); err == nil {
			return t
		}
	}
	list := s.loadTeams(ctx)
	if i := slices.IndexFunc(list, func(t domain.AgentTeam) bool { return t.ID == teamID }); i >= 0 {
		return &list[i]
	}
	return nil
}

// FindTeamByLeaderTask resolves the instance-mode collaboration team owned by taskName, if any.
func (s *HubService) FindTeamByLeaderTask(ctx context.Context, atespace, taskName string) *domain.AgentTeam {
	ns, tn := s.normalizeAtespace(atespace), strings.TrimSpace(taskName)
	if tn == "" {
		return nil
	}
	list := s.loadTeams(ctx)
	for i := range list {
		t := &list[i]
		if !isSmartTeam(t) && strings.EqualFold(s.normalizeAtespace(t.Atespace), ns) && t.LeaderTask == tn {
			return t
		}
	}
	return nil
}
func (s *HubService) lookupModelID(ctx context.Context, modelConfigID string) string {
	if modelConfigID != "" && s.meta != nil {
		if mc, err := s.meta.GetModelConfig(ctx, modelConfigID); err == nil && mc != nil {
			return mc.ModelID
		}
	}
	return ""
}
func (s *HubService) ListTeams(ctx context.Context) []domain.AgentTeam {
	teams, activeTenant := s.loadTeams(ctx), s.activeTenantOf(ctx, "")
	if len(teams) == 0 || s.RequireTenantAccess(ctx, activeTenant, "caller") != nil {
		return []domain.AgentTeam{}
	}
	saMap := map[string]domain.SmartAgent{}
	if s.meta != nil {
		if allSA, err := s.meta.ListSmartAgents(ctx, activeTenant); err == nil {
			for _, a := range allSA {
				saMap[a.ID] = a
			}
		}
	}
	p, hasP := domain.AuthPrincipalFrom(ctx)
	visible := make([]domain.AgentTeam, 0, len(teams))
	for _, t := range teams {
		tns := defaultStr(t.Atespace, s.cfg.DefaultAtespace)
		t.Mode = defaultStr(t.Mode, pick(t.LeaderAgentID != "", "smart_agent", "instance"))
		if !strings.EqualFold(tns, activeTenant) || (hasP && !domain.PrincipalAllowsAllAgents(p) && !domain.PrincipalAllowsAgent(p, t.LeaderTask) && !domain.PrincipalAllowsAgent(p, t.LeaderAgentID) && !domain.PrincipalAllowsAgent(p, t.ID)) {
			continue
		}
		if t.Mode == "smart_agent" && t.LeaderAgentID != "" {
			if lsa, ok := saMap[t.LeaderAgentID]; ok {
				t.LeaderAgentName, t.LeaderTask = lsa.Name, defaultStr(lsa.TargetTask, t.LeaderTask)
			}
			for _, mid := range t.MemberAgentIDs {
				if msa, ok := saMap[mid]; ok {
					mOnline, _, _ := s.hub.IsOnline(tns, msa.TargetTask)
					t.MemberAgents = append(t.MemberAgents, domain.TeamMemberAgent{ID: msa.ID, Name: msa.Name, Description: msa.Description, Icon: msa.Icon, Online: msa.TargetTask != "" && mOnline})
				}
			}
		}
		if t.LeaderTask != "" {
			t.LeaderOnline, _, _ = s.hub.IsOnline(tns, t.LeaderTask)
		}
		if s.meta == nil {
			t.BoardCount = len(s.GetTeamBoard(ctx, t.ID, 0))
		}
		visible = append(visible, t)
	}
	return visible
}
func (s *HubService) CreateTeam(ctx context.Context, req domain.CreateTeamRequest) (domain.AgentTeam, error) {
	id := strings.TrimSpace(req.ID)
	if !templateIDRegexp.MatchString(id) {
		return domain.AgentTeam{}, errInvalid("团队 ID 仅允许小写字母、数字和连字符（长度 2-41）")
	}
	return withTenant(ctx, s, req.Atespace, "developer", false, func(ns string) (domain.AgentTeam, error) {
		if s.findTeam(ctx, id) != nil {
			return domain.AgentTeam{}, errInvalid("团队 %q 已存在", id)
		}
		name, leaderAgentID := defaultStr(req.Name, id), strings.TrimSpace(req.LeaderAgentID)
		maxSub, maxCalls := pick(req.MaxSubagents > 0 && req.MaxSubagents <= 20, req.MaxSubagents, 4), pick(req.MaxCalls > 0 && req.MaxCalls <= 50, req.MaxCalls, 16)
		mode, gwName := strings.ToLower(defaultStr(req.Mode, pick(leaderAgentID != "", "smart_agent", "instance"))), defaultStr(req.GatewayName, s.DefaultGatewayName())
		ownerID, ownerUsername := domain.OwnerFromContext(ctx)
		team := domain.AgentTeam{ID: id, Name: name, Description: strings.TrimSpace(req.Description), Mode: mode, Atespace: ns, GatewayName: gwName, MaxSubagents: maxSub, MaxCalls: maxCalls, OwnerID: ownerID, OwnerUsername: ownerUsername, CreatedAt: time.Now().UTC()}
		var readyMsg string
		if mode == "smart_agent" {
			if err := firstErr(s.requireMeta("智能体协作组需要 PostgreSQL 存储支持"), invalidIf(leaderAgentID == "", "请选择一个统筹智能体（Leader）")); err != nil {
				return domain.AgentTeam{}, err
			} else if leaderSA, err := s.GetSmartAgent(ctx, leaderAgentID); err != nil {
				return domain.AgentTeam{}, fmt.Errorf("校验统筹智能体失败: %w", err)
			} else if leaderSA.TargetTask == "" {
				return domain.AgentTeam{}, errUnavail("统筹智能体「%s」尚未绑定运行底座", leaderSA.Name)
			} else {
				var memberNames []string
				for _, mid := range dedupeTrimStrings(req.MemberAgentIDs) {
					if strings.EqualFold(mid, leaderSA.ID) {
						continue
					}
					msa, merr := s.GetSmartAgent(ctx, mid)
					if merr != nil {
						return domain.AgentTeam{}, fmt.Errorf("校验成员智能体 %q 失败: %w", mid, merr)
					}
					team.MemberAgentIDs, memberNames = append(team.MemberAgentIDs, msa.ID), append(memberNames, msa.Name)
					team.MemberAgents = append(team.MemberAgents, domain.TeamMemberAgent{ID: msa.ID, Name: msa.Name, Description: msa.Description, Icon: msa.Icon, Online: msa.Online})
				}
				if len(team.MemberAgentIDs) == 0 && len(leaderSA.CallableAgents) == 0 {
					return domain.AgentTeam{}, errInvalid("请至少选择 1 个成员智能体加入协作组")
				}
				team.LeaderAgentID, team.LeaderAgentName, team.LeaderRunner, team.LeaderTask, team.ModelConfigID, team.LeaderOnline = leaderSA.ID, leaderSA.Name, "smart-agent", leaderSA.TargetTask, leaderSA.ModelConfigID, leaderSA.Online
				readyMsg = fmt.Sprintf("智能体协作组「%s」已就绪（统筹智能体：%s；成员智能体：%s；护栏：单轮最多 %d 次协作调用）。", name, leaderSA.Name, defaultStr(strings.Join(memberNames, "、"), "（使用统筹智能体自带协作列表）"), maxCalls)
			}
		} else {
			if gwName == s.DefaultGatewayName() {
				s.ensureTenantDefaultGateway(ctx, ns)
			}
			leaderRunner, leaderTask, autoResume, modelConfigID, leaderModel := defaultStr(req.LeaderRunner, "builtin-react"), clipStr("team-"+id+"-leader", 60), true, strings.TrimSpace(req.ModelConfigID), strings.TrimSpace(req.LeaderModel)
			if modelConfigID != "" {
				if mc, merr := s.resolveModelConfig(ctx, modelConfigID); merr != nil {
					return domain.AgentTeam{}, merr
				} else if mc != nil {
					leaderModel, gwName = defaultStr(leaderModel, mc.ModelID), pick(strings.TrimSpace(req.GatewayName) == "" && mc.GatewayName != "", mc.GatewayName, gwName)
				}
			}
			leaderPrompt := fmt.Sprintf("你是协作团队「%s」(team_id=%s) 的协调者（Leader）。\n不要预设固定工作流，根据用户目标自主决策：\n1. 简单任务可直接自己完成；\n2. 需要专职能力或可并行拆分时，先调用 hub_list_agents 查看可用专职模板/智能体，再用 hub_call_agent 委派执行：\n   - 委派模板（kind=template）时必须传 target_template（如 opencode/omp/pi），task_name 可省略或仅作短别名，平台会自动派生子沙箱；\n   - 委派智能体（kind=smart_agent）时传 target_agent_id；\n   - 委派已存在的在线实例（kind=online_task）时才传 task_name；\n3. 关键进展和交接信息可用 hub_board_post 发到共享消息板；\n4. 汇总所有子 Agent 结论与 MinIO 产物路径后，给用户清晰、结构化的最终汇报。", name, id)
			wsName, wsPath := strings.TrimSpace(req.WorkspaceName), strings.TrimSpace(req.WorkspacePath)
			if _, err := s.CreateTask(ctx, domain.CreateTaskRequest{Name: leaderTask, Atespace: ns, GatewayName: gwName, WorkspaceName: wsName, WorkspacePath: wsPath, Runner: leaderRunner, ModelConfigID: modelConfigID, Model: leaderModel, SystemPrompt: leaderPrompt, EnableCollab: true, TeamID: id, Goal: fmt.Sprintf("Dynamic Multi-Agent Team Leader for %s", name), AutoResume: &autoResume}); err != nil {
				return domain.AgentTeam{}, fmt.Errorf("deploy leader task %s: %w", leaderTask, err)
			}
			team.Mode, team.GatewayName, team.WorkspaceName, team.WorkspacePath, team.LeaderRunner, team.LeaderTask, team.LeaderModel, team.ModelConfigID, team.AllowedTemplates = "instance", gwName, wsName, wsPath, leaderRunner, leaderTask, leaderModel, modelConfigID, req.AllowedTemplates
			readyMsg = fmt.Sprintf("动态协作团队「%s」已就绪（Leader: %s / %s，护栏：最多 %d 个子沙箱，单轮最多 %d 次委派）。", name, leaderTask, leaderRunner, maxSub, maxCalls)
		}
		var err error
		if s.meta != nil {
			err = errUp(s.meta.UpsertTeam(ctx, team))
		} else {
			err = s.saveJSON(ctx, teamsRegistryKey, append(s.loadTeams(ctx), team))
		}
		if err != nil {
			if mode != "smart_agent" {
				_ = s.ax.DeleteTask(ctx, ns, team.LeaderTask)
			}
			return domain.AgentTeam{}, err
		}
		_, _ = s.PostTeamBoard(ctx, id, domain.TeamBoardMessage{Kind: "note", From: "system", To: "all", Content: readyMsg})
		return team, nil
	})
}
func (s *HubService) UpdateTeam(ctx context.Context, teamID string, req domain.UpdateTeamRequest) (domain.AgentTeam, error) {
	target := s.findTeam(ctx, teamID)
	if target == nil {
		return domain.AgentTeam{}, errNotFound("团队 %q 不存在", teamID)
	} else if err := s.RequireTenantAccess(ctx, target.Atespace, "developer"); err != nil {
		return domain.AgentTeam{}, err
	}
	team := *target
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return domain.AgentTeam{}, errInvalid("团队名称不能为空")
		}
		team.Name = name
	}
	if req.Description != nil {
		team.Description = strings.TrimSpace(*req.Description)
	}
	if req.MaxSubagents != nil {
		if *req.MaxSubagents < 1 || *req.MaxSubagents > 20 {
			return domain.AgentTeam{}, errInvalid("最大子实例数须在 1 到 20 之间")
		}
		team.MaxSubagents = *req.MaxSubagents
	}
	if req.MaxCalls != nil {
		if *req.MaxCalls < 1 || *req.MaxCalls > 50 {
			return domain.AgentTeam{}, errInvalid("单轮最大委派数须在 1 到 50 之间")
		}
		team.MaxCalls = *req.MaxCalls
	}
	if isSmartTeam(&team) {
		if req.MemberAgentIDs != nil {
			if err := s.requireMeta("智能体协作组需要 PostgreSQL 存储支持"); err != nil {
				return domain.AgentTeam{}, err
			}
			var ids []string
			var members []domain.TeamMemberAgent
			for _, mid := range dedupeTrimStrings(*req.MemberAgentIDs) {
				if strings.EqualFold(mid, team.LeaderAgentID) {
					continue
				}
				msa, merr := s.GetSmartAgent(ctx, mid)
				if merr != nil {
					return domain.AgentTeam{}, fmt.Errorf("校验成员智能体 %q 失败: %w", mid, merr)
				}
				ids = append(ids, msa.ID)
				members = append(members, domain.TeamMemberAgent{ID: msa.ID, Name: msa.Name, Description: msa.Description, Icon: msa.Icon, Online: msa.Online})
			}
			team.MemberAgentIDs, team.MemberAgents = ids, members
		}
	} else {
		if req.GatewayName != nil {
			team.GatewayName = defaultStr(strings.TrimSpace(*req.GatewayName), s.DefaultGatewayName())
		}
		if req.WorkspaceName != nil {
			team.WorkspaceName = strings.TrimSpace(*req.WorkspaceName)
		}
		if req.WorkspacePath != nil {
			team.WorkspacePath = defaultStr(strings.TrimSpace(*req.WorkspacePath), "/workspace")
		}
		if req.AllowedTemplates != nil {
			var allowed []string
			for _, tpl := range dedupeTrimStrings(*req.AllowedTemplates) {
				if !s.isKnownTemplateForAtespace(ctx, team.Atespace, tpl) {
					return domain.AgentTeam{}, errInvalid("未知的运行时模板 %q", tpl)
				}
				allowed = append(allowed, tpl)
			}
			team.AllowedTemplates = allowed
		}
		if req.ModelConfigID != nil {
			mcID := strings.TrimSpace(*req.ModelConfigID)
			team.ModelConfigID = mcID
			if mcID != "" {
				mc, merr := s.resolveModelConfig(ctx, mcID)
				if merr != nil {
					return domain.AgentTeam{}, merr
				}
				if mc != nil {
					team.LeaderModel = mc.ModelID
					if req.GatewayName == nil && mc.GatewayName != "" {
						team.GatewayName = mc.GatewayName
					}
				}
			}
		}
		if req.LeaderModel != nil {
			team.LeaderModel = strings.TrimSpace(*req.LeaderModel)
		}
	}
	if s.meta != nil {
		if err := s.meta.UpsertTeam(ctx, team); err != nil {
			return domain.AgentTeam{}, errUp(err)
		}
	} else {
		teams := s.loadTeams(ctx)
		for i := range teams {
			if teams[i].ID == team.ID {
				teams[i] = team
				break
			}
		}
		if err := s.saveJSON(ctx, teamsRegistryKey, teams); err != nil {
			return domain.AgentTeam{}, err
		}
	}
	team.LeaderOnline, _, _ = s.hub.IsOnline(team.Atespace, team.LeaderTask)
	return team, nil
}
func (s *HubService) DeleteTeam(ctx context.Context, teamID string) error {
	target := s.findTeam(ctx, teamID)
	if target == nil {
		return errNotFound("团队 %q 不存在", teamID)
	} else if err := s.RequireTenantAccess(ctx, target.Atespace, "developer"); err != nil {
		return err
	}
	smart := isSmartTeam(target)
	if !smart && target.LeaderTask != "" {
		if s.ax != nil {
			_ = s.ax.DeleteTask(ctx, target.Atespace, target.LeaderTask)
		}
		if s.meta != nil {
			_ = s.meta.DeleteTaskOwner(ctx, target.Atespace, target.LeaderTask)
		}
	}
	if s.ax != nil {
		if resp, err := s.ax.ListTasks(ctx, target.Atespace); err == nil {
			workerPrefix := "sub-" + sanitizeSlug(teamID, 16) + "-"
			eachAXItem(resp, "tasks", func(m map[string]any, tname string) {
				if (mapStr(m, "metadata", "labels", "team") == teamID || strings.HasPrefix(tname, workerPrefix)) && (!smart || tname != target.LeaderTask) {
					_ = s.ax.DeleteTask(ctx, target.Atespace, tname)
				}
			})
		}
	}
	if s.store != nil {
		_ = s.store.DeleteObject(ctx, teamBoardKey(teamID))
	}
	s.collabMu.Lock()
	delete(s.collabCalls, teamID)
	delete(s.collabWorkers, teamID)
	prefix := teamID + ":"
	for k := range s.collabCalls {
		if strings.HasPrefix(k, prefix) {
			delete(s.collabCalls, k)
		}
	}
	for k := range s.collabWorkers {
		if strings.HasPrefix(k, prefix) {
			delete(s.collabWorkers, k)
		}
	}
	s.collabMu.Unlock()
	if s.meta != nil {
		_, err := s.meta.DeleteTeam(ctx, teamID)
		return errUp(err)
	}
	return s.saveJSON(ctx, teamsRegistryKey, slices.DeleteFunc(s.loadTeams(ctx), func(t domain.AgentTeam) bool { return t.ID == teamID }))
}
func (s *HubService) RunTeam(ctx context.Context, teamID string, req domain.RunTeamRequest) (map[string]any, error) {
	goal := strings.TrimSpace(req.Goal)
	if goal == "" {
		return nil, errInvalid("goal is required")
	}
	team, err := s.requireTeamAccess(ctx, teamID)
	if err != nil {
		return nil, err
	}
	s.collabMu.Lock()
	s.collabCalls[teamID] = 0
	delete(s.collabWorkers, teamID)
	s.collabMu.Unlock()
	autoResume, leaderLabel := true, team.LeaderTask
	sessID := strings.TrimSpace(req.SessionID)
	invReq := domain.InvokeRequest{Message: goal, AutoResume: &autoResume, TimeoutSeconds: min(pick(req.TimeoutSeconds > 0, req.TimeoutSeconds, 600), 900), Async: req.Async, CallbackURL: req.CallbackURL, CallbackSecret: req.CallbackSecret, CallbackHeaders: req.CallbackHeaders}
	var res domain.InvokeResult
	if isSmartTeam(team) {
		if leaderSA, lerr := s.GetSmartAgent(ctx, team.LeaderAgentID); lerr != nil {
			return nil, fmt.Errorf("加载统筹智能体失败: %w", lerr)
		} else if leaderSA.TargetTask == "" {
			return nil, errUnavail("统筹智能体「%s」尚未绑定运行底座", leaderSA.Name)
		} else {
			leaderLabel = leaderSA.Name
			sessID = defaultStr(sessID, "team_"+sanitizeSlug(teamID, 24))
			_, _ = s.PostTeamBoard(ctx, teamID, domain.TeamBoardMessage{SessionID: sessID, Kind: "goal", From: "user", To: leaderLabel, Content: goal})
			invReq.Model, invReq.SessionID = s.lookupModelID(ctx, leaderSA.ModelConfigID), sessID
			res, err = s.invokeTask(withSmartAgentHostAccess(ctx, leaderSA.TargetTask), invokeOpts{atespace: leaderSA.Atespace, taskName: leaderSA.TargetTask, smartAgentID: leaderSA.ID, smartAgentName: leaderSA.Name, configVersion: leaderSA.ConfigVersion, teamID: teamID, source: domain.RunSourceTeam, req: invReq})
		}
	} else {
		sessID = defaultStr(sessID, "default")
		invReq.SessionID = sessID
		if s.meta != nil {
			_ = s.meta.UpsertTaskSession(ctx, team.Atespace, team.LeaderTask, sessID, clipStr(goal, 60))
		}
		_, _ = s.PostTeamBoard(ctx, teamID, domain.TeamBoardMessage{SessionID: sessID, Kind: "goal", From: "user", To: leaderLabel, Content: goal})
		res, err = s.invokeTaskWithTeam(ctx, team.Atespace, team.LeaderTask, teamID, invReq)
	}
	if err != nil {
		if s.meta == nil || res.ReqID == "" {
			_, _ = s.PostTeamBoard(ctx, teamID, domain.TeamBoardMessage{SessionID: sessID, Kind: "error", From: leaderLabel, To: "user", Content: "协作执行失败: " + err.Error()})
		}
		return nil, err
	}
	if req.Async && res.Status == "running" {
		return map[string]any{"status": "running", "run_id": res.ReqID, "session_id": sessID, "team": team, "result": res, "callback_url": res.CallbackURL}, nil
	}
	if s.meta == nil && !isSmartTeam(team) {
		_, _ = s.PostTeamBoard(ctx, teamID, domain.TeamBoardMessage{SessionID: sessID, Kind: "summary", From: leaderLabel, To: "user", Content: res.Content, Artifacts: res.Artifacts, DurationMs: res.DurationMs})
	}
	return map[string]any{"team": team, "session_id": sessID, "result": res, "board": s.GetTeamBoardForSession(ctx, teamID, sessID, 80)}, nil
}
func sanitizeSlugOptional(s string, maxLen int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if r == '_' || r == ' ' {
			b.WriteByte('-')
		}
	}
	return strings.TrimRight(clipStr(strings.Trim(b.String(), "-"), maxLen), "-")
}
func sanitizeSlug(s string, maxLen int) string {
	return defaultStr(sanitizeSlugOptional(s, maxLen), "agent")
}
