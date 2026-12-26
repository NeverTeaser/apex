package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/swarmcore"
)

func countMemberStates(states map[string]string) map[string]int {
	counts := map[string]int{
		domain.SwarmMemberStateWorking:  0,
		domain.SwarmMemberStateWaiting:  0,
		domain.SwarmMemberStateBlocked:  0,
		domain.SwarmMemberStateStarting: 0,
		domain.SwarmMemberStateStopped:  0,
		domain.SwarmMemberStateKilled:   0,
	}
	for _, st := range states {
		counts[st]++
	}
	return counts
}

func formatStateSummary(states map[string]string) string {
	counts := map[string]int{}
	for _, st := range states {
		counts[st]++
	}
	order := []string{
		domain.SwarmMemberStateWorking, domain.SwarmMemberStateWaiting,
		domain.SwarmMemberStateBlocked, domain.SwarmMemberStateStarting,
		domain.SwarmMemberStateStopped, domain.SwarmMemberStateKilled,
	}
	var parts []string
	for _, k := range order {
		if counts[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
		}
	}
	return strings.Join(parts, ", ")
}

func (s *HubService) loadPendingApprovalsByRun(ctx context.Context, atespace string) map[string]domain.ToolApproval {
	pendingByRun := map[string]domain.ToolApproval{}
	if as, ok := s.meta.(toolApprovalStore); ok {
		if aps, err := as.ListToolApprovals(ctx, atespace, "pending", "", 64); err == nil {
			for _, ap := range aps {
				if ap.RunID != "" {
					pendingByRun[ap.RunID] = ap
				}
			}
		}
	}
	return pendingByRun
}

func (s *HubService) computeSwarmStates(ctx context.Context, sw domain.Swarm, members []domain.SwarmMember) (map[string]string, map[string]string, []domain.SwarmBlockedMember) {
	var pendingByRun map[string]domain.ToolApproval
	for _, m := range members {
		if !m.Killed && m.ActiveRunID != "" {
			pendingByRun = s.loadPendingApprovalsByRun(ctx, sw.Atespace)
			break
		}
	}
	return s.computeSwarmStatesWithApprovals(ctx, sw, members, pendingByRun)
}

func (s *HubService) computeSwarmStatesWithApprovals(ctx context.Context, sw domain.Swarm, members []domain.SwarmMember, pendingByRun map[string]domain.ToolApproval) (map[string]string, map[string]string, []domain.SwarmBlockedMember) {
	states := make(map[string]string, len(members))
	activities := make(map[string]string, len(members))
	now := s.swarmNow()
	var blocked []domain.SwarmBlockedMember
	for _, m := range members {
		if m.Killed {
			states[m.Name] = domain.SwarmMemberStateKilled
			continue
		}
		if m.ActiveRunID != "" {
			if ap, ok := pendingByRun[m.ActiveRunID]; ok {
				states[m.Name] = domain.SwarmMemberStateBlocked
				sum := clipStr(strings.TrimSpace(ap.ToolInput), 120)
				activities[m.Name] = "等待审批: " + ap.ToolName
				blocked = append(blocked, domain.SwarmBlockedMember{
					MemberName: m.Name,
					TaskName:   m.TaskName,
					RunID:      m.ActiveRunID,
					ApprovalID: ap.ID,
					Tool:       ap.ToolName,
					Summary:    sum,
				})
				continue
			}
			if prog, ok := s.hub.GetRunProgress(m.ActiveRunID); ok {
				if prog.Status != "" && prog.Status != "running" {
					states[m.Name] = domain.SwarmMemberStateWaiting
				} else {
					states[m.Name] = domain.SwarmMemberStateWorking
					activities[m.Name] = prog.LastStep
				}
				continue
			}
			if remote, ok := s.loadRemoteRunProgress(ctx, m.ActiveRunID); ok && remote.Status == "running" {
				states[m.Name] = domain.SwarmMemberStateWorking
				activities[m.Name] = remote.Step
				continue
			}
			if !s.isHarnessAgent(ctx, sw.Atespace, m.TaskName) {
				if online, _, _ := s.hub.IsOnline(sw.Atespace, m.TaskName); !online {
					states[m.Name] = domain.SwarmMemberStateStarting
					activities[m.Name] = "正在唤醒沙箱..."
					continue
				}
			}
			states[m.Name] = domain.SwarmMemberStateWorking
			continue
		}
		if s.isHarnessAgent(ctx, sw.Atespace, m.TaskName) {
			states[m.Name] = domain.SwarmMemberStateWaiting
			continue
		}
		if online, _, _ := s.hub.IsOnline(sw.Atespace, m.TaskName); online {
			states[m.Name] = domain.SwarmMemberStateWaiting
		} else if now.Sub(m.JoinedAt) < swarmStartGrace {
			states[m.Name] = domain.SwarmMemberStateStarting
		} else {
			states[m.Name] = domain.SwarmMemberStateStopped
		}
	}
	return states, activities, blocked
}

func (s *HubService) GetSwarmSnapshot(ctx context.Context, swarmID, teamID, sessionID, etag string) (domain.SwarmSnapshot, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return domain.SwarmSnapshot{}, nil
	}
	var sw *domain.Swarm
	var err error
	if strings.TrimSpace(swarmID) != "" {
		sw, err = s.requireSwarmAccess(ctx, swarmID)
		if err != nil {
			return domain.SwarmSnapshot{}, err
		}
	} else if strings.TrimSpace(teamID) != "" {
		if _, err := s.requireTeamAccess(ctx, teamID); err != nil {
			return domain.SwarmSnapshot{}, err
		}
		sid := defaultStr(strings.TrimSpace(sessionID), "default")
		sw, err = ss.GetSwarmByTeamSession(ctx, teamID, sid)
		if err != nil {
			return domain.SwarmSnapshot{}, errUp(err)
		}
		if sw == nil {
			return domain.SwarmSnapshot{}, nil
		}
	} else {
		return domain.SwarmSnapshot{}, errInvalid("swarm_id or team_id is required")
	}

	var (
		members []domain.SwarmMember
		posts   []domain.SwarmPost
		memErr  error
		postErr error
		wg      sync.WaitGroup
	)
	wg.Go(func() { members, memErr = ss.ListSwarmMembers(ctx, sw.ID) })
	wg.Go(func() { posts, postErr = ss.ListSwarmPosts(ctx, sw.ID, 0, swarmSnapshotPosts) })
	wg.Wait()
	if memErr != nil {
		return domain.SwarmSnapshot{}, errUp(memErr)
	}
	if postErr != nil {
		return domain.SwarmSnapshot{}, errUp(postErr)
	}
	totalPosts := len(posts)
	if len(posts) >= swarmSnapshotPosts {
		if cnt, cerr := ss.CountSwarmPosts(ctx, sw.ID); cerr == nil && cnt > totalPosts {
			totalPosts = cnt
		}
	}
	states, activities, blocked := s.computeSwarmStates(ctx, *sw, members)
	asks := swarmcore.OpenAsks(sw.Done != nil, members, posts, states)

	blockedByMember := make(map[string]string, len(blocked))
	for _, b := range blocked {
		blockedByMember[b.MemberName] = b.ApprovalID
	}

	lastSeq := 0
	if len(posts) > 0 {
		lastSeq = posts[len(posts)-1].Seq
	}
	var tagB strings.Builder
	fmt.Fprintf(&tagB, "%d|%d|%d|%t|%d|%d|", sw.UpdatedAt.UnixNano(), lastSeq, len(posts), sw.Done != nil, len(asks), len(sw.Channels))
	for i, m := range members {
		if i > 0 {
			tagB.WriteByte(',')
		}
		fmt.Fprintf(&tagB, "%s:%s:%t:%s:%s:%d", m.Name, states[m.Name], m.Done, activities[m.Name], blockedByMember[m.Name], m.LastReadSeq)
	}
	curTag := tagB.String()
	if etag != "" && etag == curTag {
		return domain.SwarmSnapshot{ETag: curTag, Unchanged: true}, nil
	}

	briefBySeq := make(map[int]string, len(members))
	postCount := make(map[string]int, len(members))
	lastPostAt := make(map[string]time.Time, len(members))
	for i := range posts {
		posts[i].Refs = swarmcore.ParseRefs(posts[i].Text)
		postCount[posts[i].Agent]++
		lastPostAt[posts[i].Agent] = posts[i].Time
		if posts[i].Kind == "brief" {
			briefBySeq[posts[i].Seq] = swarmcore.BriefBody(posts[i].Text)
		}
	}

	memberViews := make([]domain.SwarmMemberView, 0, len(members))
	for _, m := range members {
		unread := len(swarmcore.PendingFor(m, posts))
		var lpa *time.Time
		if t, ok := lastPostAt[m.Name]; ok && !t.IsZero() {
			tc := t
			lpa = &tc
		}
		memberViews = append(memberViews, domain.SwarmMemberView{
			Name:              m.Name,
			Role:              m.Role,
			TaskName:          m.TaskName,
			SessionID:         m.SessionID,
			Runtime:           m.Runtime,
			ModelConfigID:     m.ModelConfigID,
			Model:             m.Model,
			Parent:            m.Parent,
			Group:             m.GroupName,
			State:             states[m.Name],
			Done:              m.Done,
			Posts:             postCount[m.Name],
			LastPostAt:        lpa,
			Activity:          activities[m.Name],
			ActiveRunID:       m.ActiveRunID,
			PendingApprovalID: blockedByMember[m.Name],
			Unread:            unread,
			Brief:             briefBySeq[m.BriefSeq],
			Channels:          swarmcore.LiveChannels(sw.Channels, m.Channels),
			Workdir:           m.Workdir,
			JoinedAt:          m.JoinedAt,
		})
	}

	info := &domain.SwarmInfo{
		ID:              sw.ID,
		Atespace:        sw.Atespace,
		TeamID:          sw.TeamID,
		SessionID:       sw.SessionID,
		Title:           sw.Title,
		CoordinatorTask: sw.CoordinatorTask,
		CreatedAt:       sw.CreatedAt,
		UpdatedAt:       sw.UpdatedAt,
		Done:            sw.Done,
		Counts:          countMemberStates(states),
		Stalls:          sw.Monitor.Alerts,
		Asks:            asks,
		Blocked:         blocked,
	}
	return domain.SwarmSnapshot{
		ETag:     curTag,
		Swarm:    info,
		Members:  memberViews,
		Posts:    posts,
		Total:    max(totalPosts, len(posts)),
		Edges:    swarmcore.ComputeEdges(posts),
		Channels: sw.Channels,
		Plan:     sw.Plan,
	}, nil
}

func (s *HubService) SwarmRead(ctx context.Context, swarmID, atespace, callerMember string, since *int, limit int, mentionsOnly bool, channel string) (map[string]any, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	sw, actor, members, err := s.resolveSwarmActor(ctx, swarmID, "", "", atespace, callerMember, "")
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(members, func(m domain.SwarmMember) bool { return m.Name == actor })
	var me domain.SwarmMember
	if idx >= 0 {
		me = members[idx]
	}
	afterSeq := 0
	if since != nil && *since > 0 {
		afterSeq = *since
	}
	if limit <= 0 || limit > 200 {
		limit = 40
	}
	posts, err := ss.ListSwarmPosts(ctx, sw.ID, afterSeq, limit*2)
	if err != nil {
		return nil, errUp(err)
	}
	wantCh := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(channel)), "#")
	filtered := make([]domain.SwarmPost, 0, len(posts))
	lastSeq := 0
	for _, p := range posts {
		if p.Seq > lastSeq {
			lastSeq = p.Seq
		}
		if wantCh != "" {
			if defaultStr(p.Channel, domain.SwarmMainChannel) != wantCh {
				continue
			}
		} else if p.Channel != "" && !slices.Contains(me.Channels, p.Channel) && !slices.Contains(p.To, actor) {
			continue
		}
		if mentionsOnly && !slices.Contains(p.To, actor) {
			continue
		}
		p.Refs = swarmcore.ParseRefs(p.Text)
		filtered = append(filtered, p)
	}
	if since == nil && len(filtered) > limit {
		filtered = filtered[len(filtered)-limit:]
	}
	if idx >= 0 && lastSeq > me.LastReadSeq {
		_ = ss.AdvanceSwarmMemberReadSeq(ctx, sw.ID, actor, lastSeq)
	}
	states, _, _ := s.computeSwarmStates(ctx, *sw, members)
	lines := make([]string, 0, len(filtered)+2)
	lines = append(lines, fmt.Sprintf("Swarm %q — you are @%s (%s)", sw.Title, actor, formatStateSummary(states)), "")
	if len(filtered) == 0 {
		lines = append(lines, "(nothing new)")
	} else {
		for _, p := range filtered {
			lines = append(lines, swarmcore.FormatPostLine(p, 4000))
		}
	}
	return map[string]any{"swarm_id": sw.ID, "text": strings.Join(lines, "\n"), "last": lastSeq, "posts": filtered}, nil
}

func (s *HubService) SwarmStatus(ctx context.Context, swarmID, atespace, callerMember string) (map[string]any, error) {
	sw, _, _, err := s.resolveSwarmActor(ctx, swarmID, "", "", atespace, callerMember, "")
	if err != nil {
		return nil, err
	}
	snap, err := s.GetSwarmSnapshot(domain.WithActiveTenant(ctx, sw.Atespace), sw.ID, "", "", "")
	if err != nil {
		return nil, err
	}
	stateMap := make(map[string]string, len(snap.Members))
	for _, mv := range snap.Members {
		stateMap[mv.Name] = mv.State
	}
	lines := []string{fmt.Sprintf("Swarm %q (%s) — %s", sw.Title, sw.ID, formatStateSummary(stateMap))}
	for _, m := range snap.Members {
		doneTag := ""
		if m.Done {
			doneTag = " [done]"
		}
		act := ""
		if m.Activity != "" {
			act = " · " + m.Activity
		}
		lines = append(lines, fmt.Sprintf("- @%s (%s, %s/%s): %s%s · %d posts · %d unread%s",
			m.Name, m.Role, defaultStr(m.Runtime, "builtin-react"), defaultStr(m.Model, "default"),
			m.State, doneTag, m.Posts, m.Unread, act))
	}
	if sw.TeamID != "" {
		if tm := s.findTeam(ctx, sw.TeamID); tm != nil && len(tm.Roster) > 0 {
			joined := make(map[string]bool, len(snap.Members))
			for _, mv := range snap.Members {
				joined[strings.ToLower(mv.Name)] = true
			}
			if sec := swarmcore.FormatRosterSection(tm.Roster, joined); sec != "" {
				lines = append(lines, "", sec)
			}
		}
	}
	return map[string]any{"swarm_id": sw.ID, "text": strings.Join(lines, "\n"), "snapshot": snap}, nil
}
