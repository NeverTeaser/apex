package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/swarmcore"
)

func (s *HubService) SwarmAdd(ctx context.Context, req domain.SwarmAddRequest) (domain.SwarmAddResult, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return domain.SwarmAddResult{}, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	name := strings.ToLower(strings.TrimSpace(req.Name))
	if bad := swarmcore.ValidMemberName(name); bad != "" {
		return domain.SwarmAddResult{}, errInvalid("%s", bad)
	}
	brief := strings.TrimSpace(req.Brief)
	if brief == "" {
		return domain.SwarmAddResult{}, errInvalid("brief is required")
	}
	sw, actor, _, err := s.resolveSwarmActor(ctx, req.SwarmID, req.TeamID, req.SessionID, req.Atespace, req.CallerMember, "")
	if err != nil {
		return domain.SwarmAddResult{}, err
	}
	unlock := s.swarmLocks.Lock("swarm:" + sw.ID)
	defer unlock()

	sw, err = ss.GetSwarm(ctx, sw.ID)
	if err != nil || sw == nil {
		return domain.SwarmAddResult{}, errNotFound("Swarm %q 不存在", req.SwarmID)
	}
	members, err := ss.ListSwarmMembers(ctx, sw.ID)
	if err != nil {
		return domain.SwarmAddResult{}, errUp(err)
	}
	adderIdx := slices.IndexFunc(members, func(m domain.SwarmMember) bool { return m.Name == actor })
	if adderIdx < 0 || members[adderIdx].Killed {
		return domain.SwarmAddResult{}, errForbid("成员 %q 不在活跃 Swarm 中", actor)
	}
	adder := members[adderIdx]
	if swarmcore.MemberDepth(members, adder.Name) >= maxCollabCallDepth {
		return domain.SwarmAddResult{}, errInvalid("已达到 Swarm 嵌套助手深度上限 (%d)", maxCollabCallDepth)
	}

	var tasks []string
	for _, t := range req.Tasks {
		if tt := strings.TrimSpace(t); tt != "" {
			tasks = append(tasks, tt)
		}
	}
	n := len(tasks)
	if n == 0 && req.N > 0 {
		n = min(req.N, 12)
	}
	if n > 12 {
		return domain.SwarmAddResult{}, errInvalid("单次分片最多添加 12 个 Worker")
	}
	names := []string{name}
	if n > 0 {
		names = make([]string, n)
		for i := range n {
			names[i] = fmt.Sprintf("%s-%d", name, i+1)
		}
	}

	var team *domain.AgentTeam
	if sw.TeamID != "" {
		team = s.findTeam(ctx, sw.TeamID)
	}
	maxSub := 8
	if team != nil && team.MaxSubagents > 0 {
		maxSub = team.MaxSubagents
	}
	liveWorkers := 0
	for _, m := range members {
		if m.Role == "worker" && !m.Killed {
			liveWorkers++
		}
		if m.Name == name || m.GroupName == name {
			return domain.SwarmAddResult{}, errInvalid("成员或分组 @%s 已存在（已终止的名称不可复用）", name)
		}
	}
	for _, x := range names {
		if slices.ContainsFunc(members, func(m domain.SwarmMember) bool { return m.Name == x }) {
			return domain.SwarmAddResult{}, errInvalid("成员 @%s 已存在（已终止的名称不可复用）", x)
		}
	}
	if len(members)+len(names) > swarmMembersMax {
		return domain.SwarmAddResult{}, errInvalid("Swarm 成员总数不能超过 %d", swarmMembersMax)
	}
	if liveWorkers+len(names) > maxSub {
		return domain.SwarmAddResult{}, errInvalid("超出团队最大并发子 Agent 限制 (%d)，当前活跃 %d 个", maxSub, liveWorkers)
	}

	expert := findRosterExpert(team, name)
	expertRunner, expertModelConfigID, expertModel := "", "", ""
	if expert != nil {
		expertRunner, expertModelConfigID, expertModel = expert.Runner, expert.ModelConfigID, expert.Model
	}
	runtimeID := cmp.Or(strings.TrimSpace(req.Template), strings.TrimSpace(req.Runtime), expertRunner, adder.Runtime, "builtin-react")
	if !s.isKnownTemplateForAtespace(ctx, sw.Atespace, runtimeID) {
		return domain.SwarmAddResult{}, errInvalid("未知的运行时模板 %q", runtimeID)
	}
	if team != nil && len(team.AllowedTemplates) > 0 && !slices.Contains(team.AllowedTemplates, runtimeID) {
		return domain.SwarmAddResult{}, errInvalid("运行时模板 %q 不在团队允许列表中", runtimeID)
	}

	modelConfigID := cmp.Or(strings.TrimSpace(req.ModelConfigID), expertModelConfigID, adder.ModelConfigID)
	modelID := cmp.Or(strings.TrimSpace(req.Model), expertModel)
	gwName := defaultStr(sw.GatewayName, s.DefaultGatewayName())
	if modelConfigID != "" {
		if mc, merr := s.resolveModelConfigForTenant(ctx, sw.Atespace, modelConfigID); merr != nil {
			return domain.SwarmAddResult{}, merr
		} else if mc != nil {
			modelID = defaultStr(modelID, mc.ModelID)
			if mc.GatewayName != "" && sw.GatewayName == "" {
				gwName = mc.GatewayName
			}
		}
	}
	if modelID == "" {
		modelID = adder.Model
	}

	var channels []string
	if len(req.Channels) > 0 {
		channels = []string{domain.SwarmMainChannel}
		for _, rawCh := range req.Channels {
			ch := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(rawCh)), "#")
			if ch == "" || ch == domain.SwarmMainChannel {
				continue
			}
			if !slices.ContainsFunc(sw.Channels, func(c domain.SwarmChannel) bool { return c.Name == ch && !c.Archived }) {
				return domain.SwarmAddResult{}, errNotFound("频道 #%s 不存在或已归档", ch)
			}
			if !slices.Contains(channels, ch) {
				channels = append(channels, ch)
			}
		}
	} else {
		channels = swarmcore.LiveChannels(sw.Channels, adder.Channels)
	}
	homeCh := ""
	for _, ch := range channels {
		if ch != domain.SwarmMainChannel {
			homeCh = ch
			break
		}
	}

	if title := strings.TrimSpace(req.Title); title != "" && actor == domain.SwarmCoordinator {
		sw.Title = clipStr(title, 80)
		_ = ss.UpdateSwarm(ctx, *sw)
	}

	briefPost, err := ss.AppendSwarmPost(ctx, domain.SwarmPost{
		SwarmID: sw.ID,
		Agent:   adder.Name,
		Text:    fmt.Sprintf("@%s %s", name, brief),
		Channel: homeCh,
		To:      names,
		Kind:    "brief",
		Time:    s.swarmNow(),
	})
	if err != nil {
		return domain.SwarmAddResult{}, errUp(err)
	}
	if briefPost.Seq > adder.LastReadSeq {
		adder.LastReadSeq = briefPost.Seq
		_ = ss.AdvanceSwarmMemberReadSeq(ctx, sw.ID, adder.Name, briefPost.Seq)
	}

	now := s.swarmNow()
	swShort := strings.TrimPrefix(sw.ID, "sw_")
	teamSlug := sanitizeSlug(defaultStr(sw.TeamID, "swarm"), 12)
	groupName := ""
	if n > 0 {
		groupName = name
	}

	newMembers := make([]domain.SwarmMember, 0, len(names))
	for _, mName := range names {
		workerTask := clipStr(fmt.Sprintf("sub-%s-%s-%s", teamSlug, clipStr(swShort, 6), sanitizeSlug(mName, 18)), 60)
		workerSess := clipStr(fmt.Sprintf("sw-%s-%s", swShort, sanitizeSlug(mName, 20)), 60)
		mem := domain.SwarmMember{
			SwarmID:       sw.ID,
			Name:          mName,
			Role:          "worker",
			TaskName:      workerTask,
			SessionID:     workerSess,
			Runtime:       runtimeID,
			ModelConfigID: modelConfigID,
			Model:         modelID,
			Parent:        adder.Name,
			GroupName:     groupName,
			Channels:      slices.Clone(channels),
			BriefSeq:      briefPost.Seq,
			LastReadSeq:   briefPost.Seq,
			WokeAtSeq:     briefPost.Seq,
			WorkspaceMode: defaultStr(strings.TrimSpace(req.WorkspaceMode), "inherit"),
			JoinedAt:      now,
			UpdatedAt:     now,
		}
		if err := ss.UpsertSwarmMember(ctx, mem); err != nil {
			return domain.SwarmAddResult{}, errUp(err)
		}
		newMembers = append(newMembers, mem)
		members = append(members, mem)
	}
	if len(tasks) > 0 {
		if sw.Plan == nil {
			sw.Plan = &domain.SwarmPlan{}
		}
		if sw.Plan.Tasks == nil {
			sw.Plan.Tasks = map[string]string{}
		}
		for i, mName := range names {
			sw.Plan.Tasks[mName] = tasks[i]
		}
		_ = ss.UpdateSwarm(ctx, *sw)
	}

	createCtx := ctx
	if sw.OwnerID != "" {
		if _, hasP := domain.AuthPrincipalFrom(ctx); !hasP {
			createCtx = domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
				User: domain.User{ID: sw.OwnerID, Username: sw.OwnerUsername, Role: "admin"}, AuthType: "session", TenantID: sw.Atespace,
			})
		}
	}
	res := domain.SwarmAddResult{SwarmID: sw.ID, Title: sw.Title, Added: make([]domain.SwarmAddedMember, 0, len(newMembers))}
	autoResume := true
	baseR := runtimeID
	if ct := s.findCustomTemplate(ctx, runtimeID); ct != nil {
		baseR = defaultStr(ct.BaseRunner, runtimeID)
	}
	cpuLim, memLim := "", ""
	if baseR == "acp" || baseR == "omp" || baseR == "pi" {
		cpuLim, memLim = "1", "2Gi"
	}

	expertPrompt := buildExpertSystemPrompt(expert)
	var expertSkills []string
	var expertMCP []domain.MCPBinding
	if expert != nil {
		expertSkills = slices.Clone(expert.SkillIDs)
		expertMCP = slices.Clone(expert.MCPBindings)
	}

	for i, mem := range newMembers {
		ownBrief := brief
		if len(tasks) > i {
			ownBrief = fmt.Sprintf("%s\n\nYour own slice (you are %s of %d): %s", brief, mem.Name, len(names), tasks[i])
		} else if n > 0 {
			ownBrief = fmt.Sprintf("%s\n\n(You are %s, one of %d workers sharing this brief.)", brief, mem.Name, len(names))
		}
		_, cerr := s.CreateTask(createCtx, domain.CreateTaskRequest{
			Name:          mem.TaskName,
			Atespace:      sw.Atespace,
			GatewayName:   gwName,
			WorkspaceName: sw.WorkspaceName,
			WorkspacePath: sw.WorkspacePath,
			Runner:        runtimeID,
			CPULimit:      cpuLim,
			MemoryLimit:   memLim,
			ModelConfigID: modelConfigID,
			Model:         modelID,
			SystemPrompt:  expertPrompt,
			SkillIDs:      expertSkills,
			MCPBindings:   expertMCP,
			TeamID:        sw.TeamID,
			EnableCollab:  true,
			Goal:          fmt.Sprintf("Swarm worker @%s (%s) in %s", mem.Name, runtimeID, sw.Title),
			AutoResume:    &autoResume,
		})
		if cerr != nil && !strings.Contains(strings.ToLower(cerr.Error()), "already exists") && !strings.Contains(strings.ToLower(cerr.Error()), "已存在") {
			mem.Killed = true
			_ = ss.UpsertSwarmMember(ctx, mem)
			if idx := slices.IndexFunc(members, func(x domain.SwarmMember) bool { return x.Name == mem.Name }); idx >= 0 {
				members[idx].Killed = true
			}
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", mem.Name, cerr))
			continue
		}
		if s.meta != nil && sw.OwnerID != "" {
			_ = s.meta.UpsertTaskOwner(ctx, domain.TaskOwnerRecord{
				Atespace: sw.Atespace, TaskName: mem.TaskName, OwnerID: sw.OwnerID, OwnerUsername: sw.OwnerUsername,
			})
		}
		if s.meta != nil {
			_ = s.meta.UpsertTaskSession(ctx, sw.Atespace, mem.TaskName, mem.SessionID, clipStr("@"+mem.Name+" · "+sw.Title, 60))
		}
		runID := NewReqID()
		claimed, _ := ss.ClaimSwarmMemberTurn(ctx, sw.ID, mem.Name, runID, briefPost.Seq, briefPost.Seq)
		if claimed {
			prompt := swarmcore.BuildWorkerPrompt(sw.Title, members, mem, briefPost.Seq, ownBrief, adder.Name)
			s.launchSwarmMemberTurn(*sw, mem, runID, prompt, false, nil)
		}
		res.Added = append(res.Added, domain.SwarmAddedMember{
			Name: mem.Name, TaskName: mem.TaskName, SessionID: mem.SessionID, Runtime: mem.Runtime, Model: mem.Model,
		})
	}
	s.notifySwarmWaiters(sw.ID)
	s.kickSwarmSweep(sw.ID)
	return res, nil
}

func (s *HubService) SwarmPost(ctx context.Context, req domain.SwarmPostRequest) (domain.SwarmPost, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return domain.SwarmPost{}, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return domain.SwarmPost{}, errInvalid("text is required")
	}
	if r := []rune(text); len(r) > swarmTextMax {
		text = string(r[:swarmTextMax-1]) + "…"
	}
	sw, from, _, err := s.resolveSwarmActor(ctx, req.SwarmID, req.TeamID, req.SessionID, req.Atespace, req.CallerMember, req.As)
	if err != nil {
		return domain.SwarmPost{}, err
	}
	unlock := s.swarmLocks.Lock("swarm:" + sw.ID)
	defer unlock()

	sw, err = ss.GetSwarm(ctx, sw.ID)
	if err != nil || sw == nil {
		return domain.SwarmPost{}, errNotFound("Swarm %q 不存在", req.SwarmID)
	}
	members, err := ss.ListSwarmMembers(ctx, sw.ID)
	if err != nil {
		return domain.SwarmPost{}, errUp(err)
	}
	ch := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.Channel)), "#")
	if ch == domain.SwarmMainChannel {
		ch = ""
	}
	if ch != "" && !slices.ContainsFunc(sw.Channels, func(c domain.SwarmChannel) bool { return c.Name == ch && !c.Archived }) {
		return domain.SwarmPost{}, errNotFound("频道 #%s 不存在或已归档", ch)
	}

	mentions := swarmcore.ParseMentions(text)
	to := swarmcore.Recipients(members, from, mentions)
	kind := strings.TrimSpace(req.Kind)
	if kind == "" && swarmcore.IsDonePost(text) {
		kind = "done"
	}
	post, err := ss.AppendSwarmPost(ctx, domain.SwarmPost{
		SwarmID:   sw.ID,
		Agent:     from,
		Text:      text,
		Channel:   ch,
		To:        to,
		All:       mentions.All,
		Kind:      kind,
		Artifacts: req.Artifacts,
		Time:      s.swarmNow(),
	})
	if err != nil {
		return domain.SwarmPost{}, errUp(err)
	}
	post.Refs = swarmcore.ParseRefs(post.Text)

	swarmDirty := false
	for i := range members {
		m := members[i]
		changed := false
		if m.Name == from {
			if post.Seq > m.LastReadSeq {
				m.LastReadSeq = post.Seq
				changed = true
			}
			if m.Role == "worker" && post.Kind == "done" && !m.Done {
				m.Done = true
				changed = true
			}
		} else if from != domain.SwarmMonitor && m.Done && slices.Contains(post.To, m.Name) {
			m.Done = false
			changed = true
		}
		if changed {
			_ = ss.UpsertSwarmMember(ctx, m)
		}
	}
	if from == domain.SwarmCoordinator && swarmcore.IsSwarmDone(text) && sw.Done == nil {
		sw.Done = &domain.SwarmDone{Seq: post.Seq, At: post.Time, Summary: clipStr(swarmcore.DoneSummary(text), 2000)}
		sw.Monitor.QuietSince = nil
		swarmDirty = true
		s.clearSwarmRuntimeState(sw.ID, "")
		for _, m := range members {
			if m.Role != "worker" || m.Killed {
				continue
			}
			if m.ActiveRunID != "" && !m.Done {
				s.cancelSwarmMemberRun(ctx, sw.Atespace, m.TaskName, m.ActiveRunID, "Swarm 已完成汇总")
				_ = ss.ReleaseSwarmMemberTurn(ctx, sw.ID, m.Name, m.ActiveRunID)
				m.ActiveRunID = ""
			}
			if m.LastReadSeq < post.Seq {
				m.LastReadSeq = post.Seq
				_ = ss.UpsertSwarmMember(ctx, m)
			}
		}
	}
	if sw.Done != nil && post.Seq > sw.Done.Seq && len(post.To) > 0 &&
		(from == domain.SwarmYou || (from == domain.SwarmCoordinator && !swarmcore.IsSwarmDone(text))) {
		sw.Done = nil
		swarmDirty = true
	}
	if from != domain.SwarmMonitor && (sw.Monitor.Alerts != 0 || sw.Monitor.QuietSince != nil) {
		sw.Monitor.Alerts = 0
		sw.Monitor.QuietSince = nil
		swarmDirty = true
	}
	if swarmDirty {
		_ = ss.UpdateSwarm(ctx, *sw)
	}
	s.notifySwarmWaiters(sw.ID)
	s.kickSwarmSweep(sw.ID)
	return post, nil
}
