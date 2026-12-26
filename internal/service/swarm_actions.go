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

func (s *HubService) SwarmWait(ctx context.Context, swarmID, atespace, callerMember string, since *int, mentionsOnly bool, timeoutSec int) (map[string]any, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	sw, actor, members, err := s.resolveSwarmActor(ctx, swarmID, "", "", atespace, callerMember, "")
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(members, func(m domain.SwarmMember) bool { return m.Name == actor })
	if idx < 0 {
		return nil, errForbid("成员 %q 不在 Swarm 中", actor)
	}
	me := members[idx]
	after := me.LastReadSeq
	if since != nil && *since >= 0 {
		after = *since
	}
	if timeoutSec <= 0 {
		timeoutSec = 60
	}
	timeoutSec = min(max(timeoutSec, 5), 120)

	match := func() ([]domain.SwarmPost, int) {
		posts, perr := ss.ListSwarmPosts(ctx, sw.ID, after, 100)
		if perr != nil {
			return nil, after
		}
		var hit []domain.SwarmPost
		last := after
		for _, p := range posts {
			if p.Seq > last {
				last = p.Seq
			}
			if p.Agent == actor {
				continue
			}
			if mentionsOnly {
				if !slices.Contains(p.To, actor) {
					continue
				}
			} else if p.Channel != "" && !slices.Contains(me.Channels, p.Channel) && !slices.Contains(p.To, actor) {
				continue
			}
			hit = append(hit, p)
		}
		return hit, last
	}

	found, last := match()
	timedOut := false
	if len(found) == 0 {
		deadline := time.NewTimer(time.Duration(timeoutSec) * time.Second)
		defer deadline.Stop()
		for len(found) == 0 {
			ch, unsub := s.subscribeSwarmWait(sw.ID)
			found, last = match()
			if len(found) > 0 {
				unsub()
				break
			}
			select {
			case <-ch:
				unsub()
				found, last = match()
			case <-deadline.C:
				unsub()
				timedOut = true
				goto doneWait
			case <-ctx.Done():
				unsub()
				return nil, ctx.Err()
			}
		}
	}
doneWait:
	if last > me.LastReadSeq {
		_ = ss.AdvanceSwarmMemberReadSeq(ctx, sw.ID, actor, last)
	}
	var lines []string
	for _, p := range found {
		lines = append(lines, swarmcore.FormatPostLine(p, 4000))
	}
	text := fmt.Sprintf("(nothing after #%d)", after)
	if len(lines) > 0 {
		text = strings.Join(lines, "\n\n")
	}
	return map[string]any{"swarm_id": sw.ID, "text": text, "last": last, "timed_out": timedOut, "posts": found}, nil
}

func (s *HubService) SwarmTitle(ctx context.Context, swarmID, atespace, callerMember, as, title string) (*domain.Swarm, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, errInvalid("title is required")
	}
	sw, actor, _, err := s.resolveSwarmActor(ctx, swarmID, "", "", atespace, callerMember, as)
	if err != nil {
		return nil, err
	}
	if actor != domain.SwarmCoordinator && actor != domain.SwarmYou {
		return nil, errForbid("仅协调者或用户可修改 Swarm 标题")
	}
	unlock := s.swarmLocks.Lock("swarm:" + sw.ID)
	defer unlock()
	sw, err = ss.GetSwarm(ctx, sw.ID)
	if err != nil || sw == nil {
		return nil, errNotFound("Swarm %q 不存在", swarmID)
	}
	sw.Title = clipStr(title, 80)
	if err := ss.UpdateSwarm(ctx, *sw); err != nil {
		return nil, errUp(err)
	}
	s.clearSwarmRuntimeState(sw.ID, "")
	s.notifySwarmWaiters(sw.ID)
	return sw, nil
}

func (s *HubService) SwarmPlan(ctx context.Context, swarmID, atespace, callerMember, as string, plan domain.SwarmPlan) (*domain.SwarmPlan, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	sw, actor, _, err := s.resolveSwarmActor(ctx, swarmID, "", "", atespace, callerMember, as)
	if err != nil {
		return nil, err
	}
	if actor != domain.SwarmCoordinator && actor != domain.SwarmYou {
		return nil, errForbid("仅协调者或用户可更新 Swarm 计划")
	}
	unlock := s.swarmLocks.Lock("swarm:" + sw.ID)
	defer unlock()
	sw, err = ss.GetSwarm(ctx, sw.ID)
	if err != nil || sw == nil {
		return nil, errNotFound("Swarm %q 不存在", swarmID)
	}
	cp := plan
	sw.Plan = &cp
	if err := ss.UpdateSwarm(ctx, *sw); err != nil {
		return nil, errUp(err)
	}
	s.notifySwarmWaiters(sw.ID)
	return sw.Plan, nil
}

func resolveSwarmTargets(members []domain.SwarmMember, actor, targetName string, allowSelf bool) ([]domain.SwarmMember, error) {
	t := strings.ToLower(strings.TrimSpace(targetName))
	if t == "" && allowSelf {
		t = actor
	}
	if t == "" {
		return nil, errInvalid("name is required")
	}
	var targets []domain.SwarmMember
	if t == domain.SwarmAll {
		for _, m := range members {
			if m.Killed || m.Role == domain.SwarmCoordinator {
				continue
			}
			if actor == domain.SwarmCoordinator || actor == domain.SwarmYou || m.Parent == actor {
				targets = append(targets, m)
			}
		}
	} else {
		for _, m := range members {
			if m.Killed {
				continue
			}
			if m.Name == t || m.GroupName == t {
				targets = append(targets, m)
			}
		}
	}
	if len(targets) == 0 {
		return nil, errNotFound("未找到活跃成员或分组 %q", t)
	}
	for _, m := range targets {
		if actor != domain.SwarmCoordinator && actor != domain.SwarmYou {
			if m.Parent != actor && (!allowSelf || m.Name != actor) {
				return nil, errForbid("无权操作成员 @%s（仅所属上级或协调者可操作）", m.Name)
			}
		}
	}
	return targets, nil
}

func (s *HubService) SwarmModel(ctx context.Context, req domain.SwarmModelRequest) (map[string]any, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	sw, actor, _, err := s.resolveSwarmActor(ctx, req.SwarmID, "", "", req.Atespace, req.CallerMember, req.As)
	if err != nil {
		return nil, err
	}
	mcID, model := strings.TrimSpace(req.ModelConfigID), strings.TrimSpace(req.Model)
	if mcID == "" && model == "" {
		return nil, errInvalid("model or model_config_id is required")
	}
	if mcID != "" {
		mc, merr := s.resolveModelConfigForTenant(ctx, sw.Atespace, mcID)
		if merr != nil {
			return nil, merr
		}
		if mc != nil && model == "" {
			model = mc.ModelID
		}
	}
	unlock := s.swarmLocks.Lock("swarm:" + sw.ID)
	defer unlock()
	members, err := ss.ListSwarmMembers(ctx, sw.ID)
	if err != nil {
		return nil, errUp(err)
	}
	targets, err := resolveSwarmTargets(members, actor, req.Name, true)
	if err != nil {
		return nil, err
	}
	switched := make([]string, 0, len(targets))
	for _, m := range targets {
		if m.ActiveRunID != "" {
			return nil, errWrap(domain.ErrConflict, "成员 @%s 正在执行中，请等待回合结束后再切换模型", m.Name)
		}
	}
	for _, m := range targets {
		m.ModelConfigID = mcID
		m.Model = model
		if err := ss.UpsertSwarmMember(ctx, m); err != nil {
			return nil, errUp(err)
		}
		if scStore, okSC := s.meta.(sessionConfigStore); okSC && mcID != "" {
			if cur, _ := scStore.GetSessionConfig(ctx, sw.Atespace, m.TaskName, m.SessionID); cur != nil {
				cur.ModelConfigID = mcID
				_ = scStore.UpsertSessionConfig(ctx, sw.Atespace, m.TaskName, m.SessionID, *cur)
			} else {
				_ = scStore.UpsertSessionConfig(ctx, sw.Atespace, m.TaskName, m.SessionID, domain.SessionConfig{
					ModelConfigID: mcID,
				})
			}
		}
		switched = append(switched, m.Name)
	}
	s.notifySwarmWaiters(sw.ID)
	return map[string]any{"swarm_id": sw.ID, "switched": switched, "model": model, "model_config_id": mcID}, nil
}

func (s *HubService) SwarmKill(ctx context.Context, req domain.SwarmKillRequest) (map[string]any, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	sw, actor, _, err := s.resolveSwarmActor(ctx, req.SwarmID, "", "", req.Atespace, req.CallerMember, req.As)
	if err != nil {
		return nil, err
	}
	unlock := s.swarmLocks.Lock("swarm:" + sw.ID)
	defer unlock()
	members, err := ss.ListSwarmMembers(ctx, sw.ID)
	if err != nil {
		return nil, errUp(err)
	}
	targets, err := resolveSwarmTargets(members, actor, req.Name, false)
	if err != nil {
		return nil, err
	}
	for _, m := range targets {
		if m.Role == domain.SwarmCoordinator {
			return nil, errInvalid("不能终止协调者 @coordinator；请使用结束 Swarm")
		}
	}
	killed := make([]string, 0, len(targets))
	for _, m := range targets {
		if m.ActiveRunID != "" {
			s.cancelSwarmMemberRun(ctx, sw.Atespace, m.TaskName, m.ActiveRunID, "成员已被终止")
		}
		m.Killed = true
		m.ActiveRunID = ""
		_ = ss.UpsertSwarmMember(ctx, m)
		s.clearSwarmRuntimeState(sw.ID, m.Name)
		s.deleteSwarmWorkerRuntime(ctx, sw.Atespace, m.TaskName)
		killed = append(killed, m.Name)
	}
	s.notifySwarmWaiters(sw.ID)
	s.kickSwarmSweep(sw.ID)
	return map[string]any{"swarm_id": sw.ID, "killed": killed}, nil
}

func (s *HubService) SwarmChannel(ctx context.Context, req domain.SwarmChannelRequest) (map[string]any, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	sw, actor, _, err := s.resolveSwarmActor(ctx, req.SwarmID, "", "", req.Atespace, req.CallerMember, req.As)
	if err != nil {
		return nil, err
	}
	unlock := s.swarmLocks.Lock("swarm:" + sw.ID)
	defer unlock()
	sw, err = ss.GetSwarm(ctx, sw.ID)
	if err != nil || sw == nil {
		return nil, errNotFound("Swarm %q 不存在", req.SwarmID)
	}
	members, err := ss.ListSwarmMembers(ctx, sw.ID)
	if err != nil {
		return nil, errUp(err)
	}
	act := strings.ToLower(strings.TrimSpace(req.Action))
	chName := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.Name)), "#")
	switch act {
	case "list", "":
		return map[string]any{"swarm_id": sw.ID, "channels": sw.Channels}, nil
	case "create":
		if bad := swarmcore.ValidChannelName(chName); bad != "" {
			return nil, errInvalid("%s", bad)
		}
		if chName == domain.SwarmMainChannel || slices.ContainsFunc(sw.Channels, func(c domain.SwarmChannel) bool { return c.Name == chName }) {
			return map[string]any{"swarm_id": sw.ID, "channels": sw.Channels}, nil
		}
		sw.Channels = append(sw.Channels, domain.SwarmChannel{Name: chName, CreatedBy: actor})
		if err := ss.UpdateSwarm(ctx, *sw); err != nil {
			return nil, errUp(err)
		}
		if idx := slices.IndexFunc(members, func(m domain.SwarmMember) bool { return m.Name == actor }); idx >= 0 {
			if !slices.Contains(members[idx].Channels, chName) {
				members[idx].Channels = append(members[idx].Channels, chName)
				_ = ss.UpsertSwarmMember(ctx, members[idx])
			}
		}
	case "subscribe":
		if chName == "" || !slices.ContainsFunc(sw.Channels, func(c domain.SwarmChannel) bool { return c.Name == chName && !c.Archived }) {
			return nil, errNotFound("频道 #%s 不存在或已归档", chName)
		}
		if idx := slices.IndexFunc(members, func(m domain.SwarmMember) bool { return m.Name == actor }); idx >= 0 {
			if !slices.Contains(members[idx].Channels, chName) {
				members[idx].Channels = append(members[idx].Channels, chName)
				_ = ss.UpsertSwarmMember(ctx, members[idx])
			}
		}
	case "unsubscribe":
		if chName == domain.SwarmMainChannel {
			return nil, errInvalid("不能取消订阅 #main 频道")
		}
		if idx := slices.IndexFunc(members, func(m domain.SwarmMember) bool { return m.Name == actor }); idx >= 0 {
			members[idx].Channels = slices.DeleteFunc(members[idx].Channels, func(c string) bool { return c == chName })
			_ = ss.UpsertSwarmMember(ctx, members[idx])
		}
	case "archive":
		if chName == domain.SwarmMainChannel {
			return nil, errInvalid("不能归档 #main 频道")
		}
		idx := slices.IndexFunc(sw.Channels, func(c domain.SwarmChannel) bool { return c.Name == chName })
		if idx < 0 {
			return nil, errNotFound("频道 #%s 不存在", chName)
		}
		sw.Channels[idx].Archived = true
		if err := ss.UpdateSwarm(ctx, *sw); err != nil {
			return nil, errUp(err)
		}
	default:
		return nil, errInvalid("不支持的频道操作 %q", req.Action)
	}
	s.notifySwarmWaiters(sw.ID)
	return map[string]any{"swarm_id": sw.ID, "channels": sw.Channels}, nil
}

func (s *HubService) SwarmEnd(ctx context.Context, swarmID, summary string) (*domain.Swarm, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	sw, err := s.requireSwarmAccess(ctx, swarmID)
	if err != nil {
		return nil, err
	}
	unlock := s.swarmLocks.Lock("swarm:" + sw.ID)
	defer unlock()
	sw, err = ss.GetSwarm(ctx, sw.ID)
	if err != nil || sw == nil {
		return nil, errNotFound("Swarm %q 不存在", swarmID)
	}
	members, _ := ss.ListSwarmMembers(ctx, sw.ID)
	for _, m := range members {
		if m.ActiveRunID != "" {
			s.cancelSwarmMemberRun(ctx, sw.Atespace, m.TaskName, m.ActiveRunID, "Swarm 已由用户结束")
			_ = ss.ReleaseSwarmMemberTurn(ctx, sw.ID, m.Name, m.ActiveRunID)
		}
	}
	sum := defaultStr(strings.TrimSpace(summary), "Swarm 已由用户手动结束")
	post, _ := ss.AppendSwarmPost(ctx, domain.SwarmPost{
		SwarmID: sw.ID,
		Agent:   domain.SwarmYou,
		Text:    "[done] " + sum,
		To:      []string{},
		Kind:    "system",
		Time:    s.swarmNow(),
	})
	sw.Done = &domain.SwarmDone{Seq: post.Seq, At: s.swarmNow(), Summary: sum}
	sw.Monitor.QuietSince = nil
	if err := ss.UpdateSwarm(ctx, *sw); err != nil {
		return nil, errUp(err)
	}
	s.clearSwarmRuntimeState(sw.ID, "")
	s.notifySwarmWaiters(sw.ID)
	return sw, nil
}
