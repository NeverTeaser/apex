package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (s *HubService) templatesForAtespace(ctx context.Context, ns string) []domain.AgentTemplate {
	list := s.builtinTemplates()
	for _, ct := range s.loadCustomTemplates(ctx) {
		if ct.IsShared || s.canBindTenantResource(ns, ct.TenantID, ct.IsShared) {
			ct.BaseRunner = defaultStr(ct.BaseRunner, "cli-json")
			list = append(list, ct)
		}
	}
	return list
}

func (s *HubService) isKnownTemplateForAtespace(ctx context.Context, ns, id string) bool {
	id = strings.TrimSpace(id)
	if id == "" || id == "cli-json" || id == "acp" {
		return false
	}
	for _, tpl := range s.templatesForAtespace(ctx, ns) {
		if tpl.ID == id {
			return true
		}
	}
	return false
}

func (s *HubService) ListCollabAgentsForSession(ctx context.Context, atespace, teamID, callerTask, _, callerSessionID, parentRunID string) []domain.CollabAgentCard {
	ns, cards := s.normalizeAtespace(atespace), []domain.CollabAgentCard{}
	pol := s.resolveSessionCollabPolicy(ctx, ns, teamID, callerTask, callerSessionID, parentRunID)
	if !pol.enabled || pol.denyAll {
		return cards
	}
	var team *domain.AgentTeam
	if teamID != "" {
		if cand := s.findTeam(ctx, teamID); cand != nil && (cand.Atespace == "" || strings.EqualFold(cand.Atespace, ns)) {
			team = cand
		}
	}
	callerAllow := pol.allow
	var allowedTpl []string
	if team != nil {
		allowedTpl = team.AllowedTemplates
	}
	for _, tpl := range s.templatesForAtespace(ctx, ns) {
		appendIf(&cards, tpl.ID != "cli-json" && tpl.ID != "acp" && (len(allowedTpl) == 0 || slices.Contains(allowedTpl, tpl.ID)) && allowSetContains(callerAllow, tpl.ID), domain.CollabAgentCard{Kind: "template", ID: tpl.ID, Name: tpl.Name, Description: tpl.Description, Runner: tpl.ID})
	}
	cards = append(cards, s.listHarnessCollabCards(ctx, ns, callerTask, callerAllow)...)
	if s.ax != nil {
		teamSubPrefix := ""
		if team != nil {
			teamSubPrefix = "sub-" + sanitizeSlug(team.ID, 16) + "-"
		}
		if resp, err := s.ax.ListTasks(ctx, ns); err == nil {
			eachAXItem(resp, "tasks", func(m map[string]any, tname string) {
				if tname == "" || tname == callerTask || isInternalLazySandboxTask(m) || !allowSetContains(callerAllow, tname) {
					return
				}
				if team != nil && callerAllow == nil {
					taskTeam := mapStr(m, "metadata", "labels", "team")
					if taskTeam != team.ID && !strings.HasPrefix(tname, teamSubPrefix) {
						return
					}
				}
				if online, runner, _ := s.hub.IsOnline(ns, tname); online {
					cards = append(cards, domain.CollabAgentCard{Kind: "online_task", ID: tname, Name: tname, Description: fmt.Sprintf("Running sandbox instance (%s)", runner), Runner: runner})
				} else if callerAllow != nil {
					lbl := mapStr(m, "metadata", "labels", "runner")
					cards = append(cards, domain.CollabAgentCard{Kind: "online_task", ID: tname, Name: tname, Description: fmt.Sprintf("Authorized sandbox instance (%s, auto-resumes on call)", lbl), Runner: lbl})
				}
			})
		}
	}
	return cards
}

func (s *HubService) reserveCollabBudget(scopeKey, workerTask string, maxCalls, maxSub int) (func(), error) {
	s.collabMu.Lock()
	if len(s.collabCalls) > 256 {
		clear(s.collabCalls)
		clear(s.collabWorkers)
	}
	if s.collabCalls[scopeKey] >= maxCalls {
		s.collabMu.Unlock()
		return nil, errInvalid("已达到单次协作最大委派次数上限 (%d)", maxCalls)
	}
	existed := true
	if workerTask != "" {
		if s.collabWorkers[scopeKey] == nil {
			s.collabWorkers[scopeKey] = map[string]struct{}{}
		}
		if _, existed = s.collabWorkers[scopeKey][workerTask]; !existed && len(s.collabWorkers[scopeKey]) >= maxSub {
			s.collabMu.Unlock()
			return nil, errInvalid("已达到最大并发子沙箱数上限 (%d)", maxSub)
		}
		s.collabWorkers[scopeKey][workerTask] = struct{}{}
	}
	s.collabCalls[scopeKey]++
	s.collabMu.Unlock()
	return func() {
		s.collabMu.Lock()
		s.collabCalls[scopeKey] = max(0, s.collabCalls[scopeKey]-1)
		if workerTask != "" && !existed {
			delete(s.collabWorkers[scopeKey], workerTask)
		}
		s.collabMu.Unlock()
	}, nil
}

func (s *HubService) dispatchCollabExecution(ctx context.Context, req domain.CollabCallRequest, d collabDispatchSpec) (domain.CollabCallResult, error) {
	boardSID := s.resolveBoardSessionID(ctx, req.ParentRunID, "")
	_, _ = s.PostTeamBoard(ctx, d.boardTeam, domain.TeamBoardMessage{SessionID: boardSID, Kind: "delegate", From: d.callerLabel, To: d.workerTask, Template: d.template, Content: req.Prompt})
	postErr := func(msg string) {
		_, _ = s.PostTeamBoard(ctx, d.boardTeam, domain.TeamBoardMessage{SessionID: boardSID, Kind: "error", From: d.workerTask, To: d.callerLabel, Template: d.template, Content: msg})
	}
	if req.Async && s.meta != nil {
		wakeCtx, cancelWake := context.WithTimeout(ctx, 90*time.Second)
		defer cancelWake()
		runID, sid := NewReqID(), defaultStr(d.sessionID, "default")
		failAsync := func(prefix string, err error) (domain.CollabCallResult, error) {
			if d.rollbackBudget != nil {
				d.rollbackBudget()
			}
			postErr(d.errPrefix + prefix + err.Error())
			return domain.CollabCallResult{}, err
		}
		if err := s.EnsureBridgeOnline(wakeCtx, d.ns, d.workerTask, sid, true, nil); err != nil {
			return failAsync("启动失败: ", err)
		}
		traceID := s.StartRunWithOptions(ctx, StartRunOptions{RunID: runID, TraceID: req.TraceID, ParentRunID: req.ParentRunID, Atespace: d.ns, TaskName: d.workerTask, TeamID: d.rawTeamID, SessionID: sid, Prompt: req.Prompt, Source: domain.RunSourceCollab, CallerType: "agent", CallerName: d.callerLabel, Model: d.targetModel, ModelConfigID: d.targetModelConfigID})
		s.notifyParentSubAgentStarted(d.ns, req.ParentRunID, runID, d.workerTask, "", "", req.TargetTemplate)
		if err := s.DispatchAsyncRun(ctx, d.ns, d.workerTask, protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: runID, TraceID: traceID, TeamID: d.rawTeamID, CallDepth: d.nextDepth, SessionID: sid, Content: req.Prompt, Model: d.targetModel, InputArtifacts: req.InputArtifacts}); err != nil {
			s.failOrphanedRun(ctx, runID, err.Error())
			return failAsync("派发失败: ", errUp(err))
		}
		idleSec := pick(req.IdleTimeoutSeconds > 0, req.IdleTimeoutSeconds, req.TimeoutSeconds)
		idleSec = pick(idleSec > 0 && idleSec <= 600, idleSec, 180)
		unit := pick(s.idleTimeoutUnit > 0, s.idleTimeoutUnit, time.Second)
		idleTimeout := time.Duration(idleSec) * unit
		hardCap := max(30*time.Minute, idleTimeout)
		if s.idleTimeoutUnit > 0 {
			hardCap = max(30*unit, idleTimeout*3)
		}
		s.startAsyncCollabWatchdog(d.ns, d.workerTask, runID, idleSec, idleTimeout, hardCap, d.rollbackBudget)
		_, runnerName, _ := s.hub.IsOnline(d.ns, d.workerTask)
		return domain.CollabCallResult{RunID: runID, Status: "running", WorkerTask: d.workerTask, Template: req.TargetTemplate, Runner: runnerName, LastStep: "dispatched"}, nil
	}
	idleSec, autoResume := pick(req.IdleTimeoutSeconds > 0, req.IdleTimeoutSeconds, req.TimeoutSeconds), true
	invRes, err := s.invokeTask(ctx, invokeOpts{atespace: d.ns, taskName: d.workerTask, teamID: d.rawTeamID, callDepth: d.nextDepth, source: domain.RunSourceCollab, parentRunID: req.ParentRunID, traceID: req.TraceID, callerType: "agent", callerName: d.callerLabel, req: domain.InvokeRequest{Message: req.Prompt, SessionID: d.sessionID, Model: d.targetModel, AutoResume: &autoResume, TimeoutSeconds: pick(idleSec > 0 && idleSec <= 600, idleSec, 180), InputArtifacts: req.InputArtifacts}})
	if err != nil {
		if s.meta == nil || invRes.ReqID == "" {
			postErr("子 Agent 执行失败: " + err.Error())
		}
		return domain.CollabCallResult{}, err
	}
	if s.meta == nil {
		_, _ = s.PostTeamBoard(ctx, d.boardTeam, domain.TeamBoardMessage{SessionID: boardSID, Kind: "result", From: d.workerTask, To: d.callerLabel, Template: req.TargetTemplate, Content: invRes.Content, Artifacts: invRes.Artifacts, DurationMs: invRes.DurationMs})
	}
	return domain.CollabCallResult{RunID: invRes.ReqID, Status: "completed", WorkerTask: d.workerTask, Template: req.TargetTemplate, Runner: invRes.Runner, Content: invRes.Content, Artifacts: nonNil(invRes.Artifacts), DurationMs: invRes.DurationMs}, nil
}

func (s *HubService) CallSubAgent(ctx context.Context, req domain.CollabCallRequest) (domain.CollabCallResult, error) {
	req.Prompt, req.TargetAgentID, req.TargetTemplate, req.TaskName = strings.TrimSpace(req.Prompt), strings.TrimSpace(req.TargetAgentID), strings.TrimSpace(req.TargetTemplate), strings.TrimSpace(req.TaskName)
	req.CallerTask = strings.TrimSpace(req.CallerTask)
	if err := firstErr(
		invalidIf(req.Prompt == "", "prompt is required"),
		invalidIf(req.TargetAgentID == "" && req.TargetTemplate == "" && req.TaskName == "", "target_template or task_name is required"),
		invalidIf(req.CallDepth >= maxCollabCallDepth, "已达到多智能体嵌套调用深度上限 (%d)，已触发防递归护栏", maxCollabCallDepth),
	); err != nil {
		return domain.CollabCallResult{}, err
	}
	ns := s.normalizeAtespace(req.Atespace)
	if req.TeamID != "" {
		if team := s.findTeam(ctx, req.TeamID); team != nil && team.Atespace != "" && !strings.EqualFold(team.Atespace, ns) {
			return domain.CollabCallResult{}, errForbid("禁止跨租户访问协作团队 %q", req.TeamID)
		}
	}
	pol := s.resolveSessionCollabPolicy(ctx, ns, req.TeamID, req.CallerTask, req.CallerSessionID, req.ParentRunID)
	if !pol.enabled || pol.denyAll {
		return domain.CollabCallResult{}, errForbid("当前会话未启用多 Agent 协作或无可用协作目标")
	}
	if req.TargetAgentID != "" {
		if req.TargetTemplate == "" && s.isKnownTemplateForAtespace(ctx, ns, req.TargetAgentID) {
			req.TargetTemplate, req.TargetAgentID = req.TargetAgentID, ""
		} else if req.TaskName == "" {
			req.TaskName, req.TargetAgentID = req.TargetAgentID, ""
		}
	}
	if strings.HasPrefix(req.CallerTask, "sub-") {
		return domain.CollabCallResult{}, errInvalid("子 Agent 不允许再次派生下级沙箱（已触发防递归护栏）")
	}
	existingTargetTask := req.TaskName != "" && s.isHarnessAgent(ctx, ns, req.TaskName)
	if !existingTargetTask && req.TaskName != "" && s.ax != nil {
		_, err := s.ax.GetTask(ctx, ns, req.TaskName)
		existingTargetTask = err == nil
	}
	if req.TaskName != "" && req.TargetTemplate == "" && !existingTargetTask {
		if s.isKnownTemplateForAtespace(ctx, ns, req.TaskName) {
			req.TargetTemplate, req.TaskName = req.TaskName, ""
		} else if s.ax != nil {
			return domain.CollabCallResult{}, errNotFound("目标实例 %q 不存在；如需基于模板动态派生子沙箱，请通过 target_template 指定可用模板 ID（可先调用 hub_list_agents 查看）", req.TaskName)
		}
	}
	spawnFromTemplate := req.TargetTemplate != "" && !existingTargetTask

	if err := checkCollabBranchAllowed(pol, spawnFromTemplate, req.TaskName, req.TargetTemplate, req.CallerTask); err != nil {
		return domain.CollabCallResult{}, err
	}
	gwName, teamModelConfigID, teamLeaderModel, teamWSName, teamWSPath, maxSub, maxCalls, boardTeam, teamOwnerID, teamOwnerUsername := s.DefaultGatewayName(), "", "", "", "", 4, 16, defaultStr(req.TeamID, standaloneBoardID(ns)), "", ""
	if req.TeamID != "" {
		if team := s.findTeam(ctx, req.TeamID); team != nil {
			if team.Atespace != "" && !strings.EqualFold(team.Atespace, ns) {
				return domain.CollabCallResult{}, errForbid("禁止跨租户访问协作团队 %q", req.TeamID)
			}
			teamOwnerID, teamOwnerUsername, gwName, teamModelConfigID, teamLeaderModel, teamWSName, teamWSPath, maxSub, maxCalls = team.OwnerID, team.OwnerUsername, defaultStr(team.GatewayName, gwName), team.ModelConfigID, team.LeaderModel, team.WorkspaceName, team.WorkspacePath, pick(team.MaxSubagents > 0, team.MaxSubagents, maxSub), pick(team.MaxCalls > 0, team.MaxCalls, maxCalls)
			if spawnFromTemplate && len(team.AllowedTemplates) > 0 && !slices.Contains(team.AllowedTemplates, req.TargetTemplate) {
				return domain.CollabCallResult{}, errInvalid("模板 %q 不在该协作团队允许列表中", req.TargetTemplate)
			}
		}
	}
	workerTask := req.TaskName
	if spawnFromTemplate {
		suffix := sanitizeSlug(defaultStr(req.TaskName, req.TargetTemplate), 20)
		workerTask = fmt.Sprintf("sub-%s-%s", sanitizeSlug(defaultStr(req.TeamID, req.CallerTask), 16), suffix)
	}
	if workerTask == req.CallerTask {
		return domain.CollabCallResult{}, errInvalid("不能自我委派调用")
	}
	scopeKey := pick(strings.HasPrefix(boardTeam, "global:") && req.CallerTask != "", "caller:"+ns+":"+req.CallerTask, boardTeam)
	if pid := strings.TrimSpace(req.ParentRunID); pid != "" {
		scopeKey += ":" + pid
	}
	rollback, err := s.reserveCollabBudget(scopeKey, workerTask, maxCalls, maxSub)
	if err != nil {
		return domain.CollabCallResult{}, err
	}
	if spawnFromTemplate {
		if _, err := s.ax.GetTask(ctx, ns, workerTask); err != nil {
			autoResume := true
			cpuLim, memLim := "", ""
			baseR := req.TargetTemplate
			if ct := s.findCustomTemplate(ctx, req.TargetTemplate); ct != nil {
				baseR = defaultStr(ct.BaseRunner, baseR)
			}
			if baseR == "acp" || baseR == "omp" || baseR == "pi" {
				cpuLim, memLim = "1", "2Gi"
			}
			// Only inherit team.WorkspaceName when spawning builtin-react; specialized runner images (omp/pi/acp/custom)
			// rely on their own workspace image unless the caller explicitly passed req.WorkspaceName.
			workerWSName := strings.TrimSpace(req.WorkspaceName)
			if workerWSName == "" && baseR == "builtin-react" {
				workerWSName = teamWSName
			}
			workerWSPath := defaultStr(req.WorkspacePath, teamWSPath)
			if _, cerr := s.CreateTask(ctx, domain.CreateTaskRequest{Name: workerTask, Atespace: ns, GatewayName: gwName, WorkspaceName: workerWSName, WorkspacePath: workerWSPath, Runner: req.TargetTemplate, CPULimit: cpuLim, MemoryLimit: memLim, ModelConfigID: teamModelConfigID, Model: teamLeaderModel, TeamID: req.TeamID, EnableCollab: false, Goal: fmt.Sprintf("Specialist worker (%s) delegated by %s", req.TargetTemplate, req.CallerTask), AutoResume: &autoResume}); cerr != nil && !strings.Contains(strings.ToLower(cerr.Error()), "already exists") {
				rollback()
				return domain.CollabCallResult{}, fmt.Errorf("spawn worker %s: %w", workerTask, cerr)
			}
			if s.meta != nil && teamOwnerID != "" {
				_ = s.meta.UpsertTaskOwner(ctx, domain.TaskOwnerRecord{Atespace: ns, TaskName: workerTask, OwnerID: teamOwnerID, OwnerUsername: teamOwnerUsername})
			}
		}
	}
	return s.dispatchCollabExecution(ctx, req, collabDispatchSpec{ns: ns, boardTeam: boardTeam, rawTeamID: strings.TrimSpace(req.TeamID), workerTask: workerTask, sessionID: "default", template: req.TargetTemplate, nextDepth: req.CallDepth + 1, callerLabel: req.CallerTask, errPrefix: "子 Agent ", rollbackBudget: rollback})
}

func (s *HubService) startAsyncCollabWatchdog(ns, workerTask, runID string, idleSec int, idleTimeout, hardCap time.Duration, rollbackBudget func()) {
	if s.meta == nil || s.hub == nil || runID == "" || idleTimeout <= 0 {
		return
	}
	s.goBackground(func() {
		watchCtx, cancelWatch := s.shutdownContext()
		defer cancelWatch()
		started := time.Now()
		for {
			if prog, ok := s.hub.GetRunProgress(runID); ok && prog.Status != "" && prog.Status != "running" {
				return
			}
			lastAct := started
			if prog, ok := s.hub.GetRunProgress(runID); ok && !prog.LastActivity.IsZero() && prog.LastActivity.After(lastAct) {
				lastAct = prog.LastActivity
			}
			now := time.Now()
			idleRem, hardRem := idleTimeout-now.Sub(lastAct), hardCap-now.Sub(started)
			if idleRem > 0 && hardRem > 0 {
				s.hub.WaitRunDone(watchCtx, runID, min(idleRem, hardRem))
				if watchCtx.Err() != nil {
					return
				}
				continue
			}
			opCtx, cancelOp := context.WithTimeout(watchCtx, 5*time.Second)
			run, err := s.meta.GetRun(opCtx, runID)
			if err != nil || run == nil || run.Status != "running" {
				cancelOp()
				return
			}
			events, _ := s.meta.ListRunEvents(opCtx, runID, 0)
			if len(events) > 0 {
				lastEvAt := events[len(events)-1].CreatedAt
				if !lastEvAt.IsZero() && time.Since(lastEvAt) < idleTimeout && time.Since(started) < hardCap {
					cancelOp()
					s.hub.WaitRunDone(watchCtx, runID, min(idleTimeout-time.Since(lastEvAt), hardCap-time.Since(started)))
					if watchCtx.Err() != nil {
						return
					}
					continue
				}
			}
			reason := fmt.Sprintf("子 Agent 超过 %ds 无输出响应，已自动超时中止", idleSec)
			if hardRem <= 0 {
				reason = "子 Agent 异步执行超过总时长上限，已自动超时中止"
			}
			_ = s.hub.DispatchAsync(ns, workerTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: runID})
			ev := protocol.BridgeEvent{Task: workerTask, Atespace: ns, ReqID: runID, Type: protocol.EventError, Error: reason}
			onFin := func() {
				if len(events) == 0 && rollbackBudget != nil {
					rollbackBudget()
				}
			}
			_, _, _ = s.completeRun(opCtx, run, events, finishRunSpec{status: "failed", errMsg: reason, fallbackContent: "**执行超时**：" + reason, syntheticEv: &ev, appendTranscript: true, onFinished: onFin})
			cancelOp()
			return
		}
	})
}

func (s *HubService) ProbeCollabRun(ctx context.Context, runID string) (domain.CollabCallResult, error) {
	if err := s.requireMeta("PostgreSQL run store not enabled"); err != nil {
		return domain.CollabCallResult{}, err
	}
	run, err := mustGet(ctx, runID, s.meta.GetRun, "run not found")
	if err != nil {
		return domain.CollabCallResult{}, err
	}
	if expectedNS := domain.ActiveTenantFrom(ctx); expectedNS != "" && !strings.EqualFold(run.Atespace, expectedNS) {
		return domain.CollabCallResult{}, errForbid("禁止跨租户查询执行记录")
	}
	if run.Status == "running" && s.CheckStaleRun(ctx, run.ID) {
		if refreshed, rerr := s.meta.GetRun(ctx, run.ID); rerr == nil && refreshed != nil {
			run = refreshed
		}
	}
	lastActivity, lastStep, eventCount := run.CreatedAt, "starting", 0
	if run.FinishedAt != nil {
		lastActivity = maxTime(lastActivity, *run.FinishedAt)
	}
	if prog, ok := s.hub.GetRunProgress(run.ID); ok && prog.EventCount > 0 {
		eventCount, lastStep, lastActivity = prog.EventCount, defaultStr(prog.LastStep, lastStep), maxTime(lastActivity, prog.LastActivity)
	} else if run.Status != "running" {
		lastStep = defaultStr(map[string]string{"completed": "completed", "failed": "error", "canceled": "canceled"}[run.Status], run.Status)
	} else if events, _ := s.meta.ListRunEvents(ctx, run.ID, 0); len(events) > 0 {
		last := events[len(events)-1]
		eventCount, lastActivity, lastStep = len(events), maxTime(lastActivity, last.CreatedAt), stepLabelForEvent(last.Event)
	}
	now := time.Now().UTC()
	return domain.CollabCallResult{RunID: run.ID, Status: run.Status, WorkerTask: run.TaskName, Runner: run.Runner, Content: run.Content, Artifacts: nonNil(run.Artifacts), DurationMs: pick(run.Status == "running", max(int64(0), now.Sub(run.CreatedAt).Milliseconds()), run.DurationMs), IdleSeconds: max(int64(0), int64(now.Sub(lastActivity).Seconds())), ElapsedSeconds: max(int64(0), int64(now.Sub(run.CreatedAt).Seconds())), EventCount: eventCount, LastStep: lastStep, Error: run.ErrorMessage}, nil
}

func (s *HubService) WaitProbeCollabRun(ctx context.Context, runID string, waitTimeout time.Duration) (domain.CollabCallResult, error) {
	res, err := s.ProbeCollabRun(ctx, runID)
	if err != nil || res.Status != "running" || waitTimeout <= 0 {
		return res, err
	}
	s.hub.WaitRunDone(ctx, strings.TrimSpace(runID), waitTimeout)
	return s.ProbeCollabRun(ctx, runID)
}
