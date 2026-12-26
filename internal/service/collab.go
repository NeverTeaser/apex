package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/swarmcore"
)

const maxCollabCallDepth = 3

type (
	teamGetter interface {
		GetTeam(ctx context.Context, id string) (*domain.AgentTeam, error)
	}
	collabDispatchSpec struct {
		ns, boardTeam, rawTeamID, workerTask, sessionID, template string
		targetModel, targetModelConfigID                          string
		nextDepth                                                 int
		callerLabel, errPrefix                                    string
		rollbackBudget                                            func()
	}
)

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
		if strings.EqualFold(s.normalizeAtespace(t.Atespace), ns) && t.LeaderTask == tn {
			return t
		}
	}
	return nil
}
func (s *HubService) ListTeams(ctx context.Context) []domain.AgentTeam {
	teams, activeTenant := s.loadTeams(ctx), s.activeTenantOf(ctx, "")
	if len(teams) == 0 || s.RequireTenantAccess(ctx, activeTenant, "caller") != nil {
		return []domain.AgentTeam{}
	}
	p, hasP := domain.AuthPrincipalFrom(ctx)
	visible := make([]domain.AgentTeam, 0, len(teams))
	for _, t := range teams {
		tns := defaultStr(t.Atespace, s.cfg.DefaultAtespace)
		if !strings.EqualFold(tns, activeTenant) || (hasP && !domain.PrincipalAllowsAllAgents(p) && !domain.PrincipalAllowsAgent(p, t.LeaderTask) && !domain.PrincipalAllowsAgent(p, t.ID)) {
			continue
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
		name := defaultStr(req.Name, id)
		maxSub, maxCalls := pick(req.MaxSubagents > 0 && req.MaxSubagents <= 20, req.MaxSubagents, 4), pick(req.MaxCalls > 0 && req.MaxCalls <= 50, req.MaxCalls, 16)
		gwName := defaultStr(req.GatewayName, s.DefaultGatewayName())
		ownerID, ownerUsername := domain.OwnerFromContext(ctx)
		if gwName == s.DefaultGatewayName() {
			s.ensureTenantDefaultGateway(ctx, ns)
		}
		leaderRunner, leaderTask, autoResume, modelConfigID, leaderModel := defaultStr(req.LeaderRunner, "builtin-react"), clipStr("team-"+id+"-leader", 60), true, strings.TrimSpace(req.ModelConfigID), strings.TrimSpace(req.LeaderModel)
		if modelConfigID != "" {
			if mc, merr := s.resolveModelConfigForTenant(ctx, ns, modelConfigID); merr != nil {
				return domain.AgentTeam{}, merr
			} else if mc != nil {
				leaderModel, gwName = defaultStr(leaderModel, mc.ModelID), pick(strings.TrimSpace(req.GatewayName) == "" && mc.GatewayName != "", mc.GatewayName, gwName)
			}
		}
		roster, rerr := s.sanitizeTeamRoster(ctx, ns, req.AllowedTemplates, req.Roster)
		if rerr != nil {
			return domain.AgentTeam{}, rerr
		}
		leaderPrompt := swarmcore.BuildCoordinatorSystemPrompt(name, id, roster)
		wsName, wsPath := strings.TrimSpace(req.WorkspaceName), strings.TrimSpace(req.WorkspacePath)
		if _, err := s.CreateTask(ctx, domain.CreateTaskRequest{Name: leaderTask, Atespace: ns, GatewayName: gwName, WorkspaceName: wsName, WorkspacePath: wsPath, Runner: leaderRunner, ModelConfigID: modelConfigID, Model: leaderModel, SystemPrompt: leaderPrompt, EnableCollab: true, TeamID: id, Goal: fmt.Sprintf("Dynamic Multi-Agent Team Leader for %s", name), AutoResume: &autoResume}); err != nil {
			return domain.AgentTeam{}, fmt.Errorf("deploy leader task %s: %w", leaderTask, err)
		}
		team := domain.AgentTeam{ID: id, Name: name, Description: strings.TrimSpace(req.Description), Atespace: ns, GatewayName: gwName, WorkspaceName: wsName, WorkspacePath: wsPath, LeaderRunner: leaderRunner, LeaderTask: leaderTask, LeaderModel: leaderModel, ModelConfigID: modelConfigID, AllowedTemplates: req.AllowedTemplates, Roster: roster, MaxSubagents: maxSub, MaxCalls: maxCalls, OwnerID: ownerID, OwnerUsername: ownerUsername, CreatedAt: time.Now().UTC()}
		readyMsg := fmt.Sprintf("动态协作团队「%s」已就绪（Leader: %s / %s，护栏：最多 %d 个子沙箱，单轮最多 %d 次委派）。", name, leaderTask, leaderRunner, maxSub, maxCalls)
		var err error
		if s.meta != nil {
			err = errUp(s.meta.UpsertTeam(ctx, team))
		} else {
			err = s.saveJSON(ctx, teamsRegistryKey, append(s.loadTeams(ctx), team))
		}
		if err != nil {
			_ = s.ax.DeleteTask(ctx, ns, team.LeaderTask)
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
	if req.Roster != nil {
		roster, rerr := s.sanitizeTeamRoster(ctx, team.Atespace, team.AllowedTemplates, *req.Roster)
		if rerr != nil {
			return domain.AgentTeam{}, rerr
		}
		team.Roster = roster
	}
	if req.ModelConfigID != nil {
		mcID := strings.TrimSpace(*req.ModelConfigID)
		team.ModelConfigID = mcID
		if mcID != "" {
			mc, merr := s.resolveModelConfigForTenant(ctx, team.Atespace, mcID)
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
	if (req.Roster != nil || req.Name != nil) && team.LeaderTask != "" {
		if ha, _ := s.getHarnessAgent(ctx, team.Atespace, team.LeaderTask); ha != nil {
			ha.SystemPrompt = swarmcore.BuildCoordinatorSystemPrompt(team.Name, team.ID, team.Roster)
			if hs, ok := s.harnessStore(); ok {
				_, _ = hs.UpsertHarnessAgent(ctx, *ha)
				s.invalidateHarnessAgentCache(ctx, team.Atespace, team.LeaderTask)
			}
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
	s.cleanupTeamSwarms(ctx, teamID)
	if target.LeaderTask != "" {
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
				if mapStr(m, "metadata", "labels", "team") == teamID || strings.HasPrefix(tname, workerPrefix) {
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
	if _, ok := s.swarmStore(); ok {
		return s.runTeamSwarm(ctx, *team, req)
	}
	s.collabMu.Lock()
	s.collabCalls[teamID] = 0
	delete(s.collabWorkers, teamID)
	s.collabMu.Unlock()
	autoResume, leaderLabel := true, team.LeaderTask
	sessID := defaultStr(strings.TrimSpace(req.SessionID), "default")
	invReq := domain.InvokeRequest{Message: goal, SessionID: sessID, AutoResume: &autoResume, TimeoutSeconds: min(pick(req.TimeoutSeconds > 0, req.TimeoutSeconds, 600), 900), Async: req.Async, CallbackURL: req.CallbackURL, CallbackSecret: req.CallbackSecret, CallbackHeaders: req.CallbackHeaders}
	if s.meta != nil {
		_ = s.meta.UpsertTaskSession(ctx, team.Atespace, team.LeaderTask, sessID, clipStr(goal, 60))
	}
	_, _ = s.PostTeamBoard(ctx, teamID, domain.TeamBoardMessage{SessionID: sessID, Kind: "goal", From: "user", To: leaderLabel, Content: goal})
	res, err := s.invokeTaskWithTeam(ctx, team.Atespace, team.LeaderTask, teamID, invReq)
	if err != nil {
		if s.meta == nil || res.ReqID == "" {
			_, _ = s.PostTeamBoard(ctx, teamID, domain.TeamBoardMessage{SessionID: sessID, Kind: "error", From: leaderLabel, To: "user", Content: "协作执行失败: " + err.Error()})
		}
		return nil, err
	}
	if req.Async && res.Status == "running" {
		return map[string]any{"status": "running", "run_id": res.ReqID, "session_id": sessID, "team": team, "result": res, "callback_url": res.CallbackURL}, nil
	}
	if s.meta == nil {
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
