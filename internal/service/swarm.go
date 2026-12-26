package service

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/swarmcore"
)

const (
	swarmMembersMax    = 40
	swarmTextMax       = 16000
	swarmSnapshotPosts = 600
	swarmStartGrace    = 90 * time.Second
)

type swarmStore interface {
	CreateSwarm(ctx context.Context, sw domain.Swarm, initialMembers []domain.SwarmMember) error
	GetSwarm(ctx context.Context, id string) (*domain.Swarm, error)
	GetSwarmByTeamSession(ctx context.Context, teamID, sessionID string) (*domain.Swarm, error)
	ListSwarms(ctx context.Context, atespace, teamID string, limit int) ([]domain.Swarm, error)
	ListActiveSwarms(ctx context.Context, limit int) ([]domain.Swarm, error)
	UpdateSwarm(ctx context.Context, sw domain.Swarm) error
	DeleteSwarm(ctx context.Context, id string) (bool, error)
	DeleteSwarmsByTeam(ctx context.Context, teamID string) error
	UpsertSwarmMember(ctx context.Context, m domain.SwarmMember) error
	ListSwarmMembers(ctx context.Context, swarmID string) ([]domain.SwarmMember, error)
	FindSwarmMemberByRun(ctx context.Context, runID string) (*domain.SwarmMember, error)
	ClaimSwarmMemberTurn(ctx context.Context, swarmID, name, runID string, lastReadSeq, wokeAtSeq int) (bool, error)
	ReleaseSwarmMemberTurn(ctx context.Context, swarmID, name, expectedRunID string) error
	AdvanceSwarmMemberReadSeq(ctx context.Context, swarmID, name string, lastReadSeq int) error
	AppendSwarmPost(ctx context.Context, post domain.SwarmPost) (domain.SwarmPost, error)
	UpdateSwarmPostRecipients(ctx context.Context, swarmID string, seq int, to []string) error
	ListSwarmPosts(ctx context.Context, swarmID string, afterSeq, limit int) ([]domain.SwarmPost, error)
	CountSwarmPosts(ctx context.Context, swarmID string) (int, error)
}

func (s *HubService) swarmStore() (swarmStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	ss, ok := s.meta.(swarmStore)
	return ss, ok
}

func (s *HubService) swarmNow() time.Time {
	if s.swarmClock != nil {
		return s.swarmClock().UTC()
	}
	return time.Now().UTC()
}

func newSwarmID() string {
	h, _ := randomHexBytes(5)
	return "sw_" + h
}

func (s *HubService) notifySwarmWaiters(swarmID string) {
	s.swarmMu.Lock()
	ws := s.swarmWaiters[swarmID]
	delete(s.swarmWaiters, swarmID)
	s.swarmMu.Unlock()
	for _, ch := range ws {
		close(ch)
	}
}

func (s *HubService) clearSwarmRuntimeState(swarmID, memberName string) {
	if swarmID == "" {
		return
	}
	s.swarmMu.Lock()
	defer s.swarmMu.Unlock()
	if memberName != "" {
		key := swarmID + ":" + memberName
		delete(s.swarmEndedTurn, key)
		delete(s.swarmRetryAfter, key)
		return
	}
	prefix := swarmID + ":"
	for k := range s.swarmEndedTurn {
		if strings.HasPrefix(k, prefix) {
			delete(s.swarmEndedTurn, k)
		}
	}
	for k := range s.swarmRetryAfter {
		if strings.HasPrefix(k, prefix) {
			delete(s.swarmRetryAfter, k)
		}
	}
}

func (s *HubService) subscribeSwarmWait(swarmID string) (chan struct{}, func()) {
	ch := make(chan struct{})
	s.swarmMu.Lock()
	s.swarmNextWaiter++
	id := s.swarmNextWaiter
	if s.swarmWaiters[swarmID] == nil {
		s.swarmWaiters[swarmID] = map[int]chan struct{}{}
	}
	s.swarmWaiters[swarmID][id] = ch
	s.swarmMu.Unlock()
	return ch, func() {
		s.swarmMu.Lock()
		if m := s.swarmWaiters[swarmID]; m != nil {
			delete(m, id)
			if len(m) == 0 {
				delete(s.swarmWaiters, swarmID)
			}
		}
		s.swarmMu.Unlock()
	}
}

func (s *HubService) requireSwarmAccess(ctx context.Context, swarmID string) (*domain.Swarm, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	sw, err := ss.GetSwarm(ctx, strings.TrimSpace(swarmID))
	if err != nil {
		return nil, errUp(err)
	}
	if sw == nil {
		return nil, errNotFound("Swarm %q 不存在", swarmID)
	}
	activeNS := domain.ActiveTenantFrom(ctx)
	if activeNS != "" && !strings.EqualFold(sw.Atespace, activeNS) {
		return nil, errForbid("禁止跨租户访问 Swarm %q", swarmID)
	}
	if err := s.RequireTenantAccess(ctx, sw.Atespace, "caller"); err != nil {
		return nil, err
	}
	if sw.TeamID != "" {
		if _, err := s.requireTeamAccess(ctx, sw.TeamID); err != nil {
			return nil, err
		}
	}
	return sw, nil
}

// EnsureTeamSwarm returns the Swarm for (teamID, sessionID), creating one if needed.
func (s *HubService) EnsureTeamSwarm(ctx context.Context, teamID, sessionID, titleHint string) (*domain.Swarm, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	team, err := s.requireTeamAccess(ctx, teamID)
	if err != nil {
		return nil, err
	}
	sid := defaultStr(strings.TrimSpace(sessionID), "default")
	unlock := s.swarmLocks.Lock("team:" + team.ID + ":" + sid)
	defer unlock()
	if existing, gerr := ss.GetSwarmByTeamSession(ctx, team.ID, sid); gerr != nil {
		return nil, errUp(gerr)
	} else if existing != nil {
		return existing, nil
	}
	now := s.swarmNow()
	title := clipStr(strings.TrimSpace(titleHint), 80)
	if title == "" {
		title = defaultStr(team.Name, "Swarm")
	}
	ownerID, ownerUsername := domain.OwnerFromContext(ctx)
	if ownerID == "" {
		ownerID, ownerUsername = team.OwnerID, team.OwnerUsername
	}
	sw := domain.Swarm{
		ID:              newSwarmID(),
		Atespace:        team.Atespace,
		TeamID:          team.ID,
		SessionID:       sid,
		Title:           title,
		CoordinatorTask: team.LeaderTask,
		GatewayName:     team.GatewayName,
		WorkspaceName:   team.WorkspaceName,
		WorkspacePath:   team.WorkspacePath,
		Channels:        []domain.SwarmChannel{{Name: domain.SwarmMainChannel}},
		NextSeq:         1,
		OwnerID:         ownerID,
		OwnerUsername:   ownerUsername,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	coord := domain.SwarmMember{
		SwarmID:       sw.ID,
		Name:          domain.SwarmCoordinator,
		Role:          domain.SwarmCoordinator,
		TaskName:      team.LeaderTask,
		SessionID:     sid,
		Runtime:       defaultStr(team.LeaderRunner, "builtin-react"),
		ModelConfigID: team.ModelConfigID,
		Model:         team.LeaderModel,
		Channels:      []string{domain.SwarmMainChannel},
		JoinedAt:      now,
		UpdatedAt:     now,
	}
	if err := ss.CreateSwarm(ctx, sw, []domain.SwarmMember{coord}); err != nil {
		return nil, errUp(err)
	}
	if s.meta != nil {
		_ = s.meta.UpsertTaskSession(ctx, team.Atespace, team.LeaderTask, sid, clipStr(title, 60))
	}
	return &sw, nil
}

// StartSwarm ensures a team session Swarm exists, posts the user goal to @coordinator, and triggers immediate execution.
func (s *HubService) StartSwarm(ctx context.Context, req domain.SwarmStartRequest) (map[string]any, error) {
	goal := strings.TrimSpace(req.Goal)
	if goal == "" {
		return nil, errInvalid("goal is required")
	}
	if strings.TrimSpace(req.TeamID) == "" {
		return nil, errInvalid("team_id is required")
	}
	sid := defaultStr(strings.TrimSpace(req.SessionID), "default")
	sw, err := s.EnsureTeamSwarm(ctx, req.TeamID, sid, cmp.Or(strings.TrimSpace(req.Title), goal))
	if err != nil {
		return nil, err
	}
	text := goal
	if !strings.Contains(strings.ToLower(text), "@coordinator") && !strings.Contains(strings.ToLower(text), "@all") {
		text = "@coordinator " + text
	}
	post, err := s.SwarmPost(ctx, domain.SwarmPostRequest{
		SwarmID: sw.ID,
		As:      domain.SwarmYou,
		Text:    text,
		Kind:    "goal",
	})
	if err != nil {
		return nil, err
	}
	snap, _ := s.GetSwarmSnapshot(ctx, sw.ID, "", "", "")
	return map[string]any{
		"swarm_id":   sw.ID,
		"team_id":    sw.TeamID,
		"session_id": sw.SessionID,
		"post":       post,
		"snapshot":   snap,
	}, nil
}

func (s *HubService) ListSwarms(ctx context.Context, teamID string, limit int) ([]domain.SwarmInfo, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return []domain.SwarmInfo{}, nil
	}
	ns := s.activeTenantOf(ctx, "")
	if err := s.RequireTenantAccess(ctx, ns, "caller"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(teamID) != "" {
		if _, err := s.requireTeamAccess(ctx, teamID); err != nil {
			return nil, err
		}
	}
	list, err := ss.ListSwarms(ctx, ns, teamID, limit)
	if err != nil {
		return nil, errUp(err)
	}
	out := make([]domain.SwarmInfo, 0, len(list))
	pendingByRun := s.loadPendingApprovalsByRun(ctx, ns)
	for _, sw := range list {
		members, _ := ss.ListSwarmMembers(ctx, sw.ID)
		states, _, blocked := s.computeSwarmStatesWithApprovals(ctx, sw, members, pendingByRun)
		counts := countMemberStates(states)
		var asks []int
		if sw.Done == nil {
			posts, _ := ss.ListSwarmPosts(ctx, sw.ID, 0, swarmSnapshotPosts)
			asks = swarmcore.OpenAsks(false, members, posts, states)
		} else {
			asks = []int{}
		}
		out = append(out, domain.SwarmInfo{
			ID:              sw.ID,
			Atespace:        sw.Atespace,
			TeamID:          sw.TeamID,
			SessionID:       sw.SessionID,
			Title:           sw.Title,
			CoordinatorTask: sw.CoordinatorTask,
			CreatedAt:       sw.CreatedAt,
			UpdatedAt:       sw.UpdatedAt,
			Done:            sw.Done,
			Counts:          counts,
			Stalls:          sw.Monitor.Alerts,
			Asks:            asks,
			Blocked:         blocked,
		})
	}
	return out, nil
}

func (s *HubService) resolveSwarmActor(ctx context.Context, swarmID, teamID, sessionID, atespace, callerMember, as string) (*domain.Swarm, string, []domain.SwarmMember, error) {
	ss, ok := s.swarmStore()
	if !ok {
		return nil, "", nil, errUnavail("当前存储不支持 Swarm 协作引擎")
	}
	var sw *domain.Swarm
	var err error
	if strings.TrimSpace(swarmID) != "" {
		sw, err = ss.GetSwarm(ctx, swarmID)
		if err != nil {
			return nil, "", nil, errUp(err)
		}
		if sw == nil {
			return nil, "", nil, errNotFound("Swarm %q 不存在", swarmID)
		}
	} else if strings.TrimSpace(teamID) != "" {
		sw, err = s.EnsureTeamSwarm(ctx, teamID, sessionID, "")
		if err != nil {
			return nil, "", nil, err
		}
	} else {
		return nil, "", nil, errInvalid("swarm_id is required")
	}

	if as == domain.SwarmYou {
		if _, err := s.requireSwarmAccess(ctx, sw.ID); err != nil {
			return nil, "", nil, err
		}
		members, err := ss.ListSwarmMembers(ctx, sw.ID)
		if err != nil {
			return nil, "", nil, errUp(err)
		}
		return sw, domain.SwarmYou, members, nil
	}
	if ns := strings.TrimSpace(atespace); ns != "" && !strings.EqualFold(sw.Atespace, ns) {
		return nil, "", nil, errForbid("禁止跨租户操作 Swarm %q", sw.ID)
	}
	members, err := ss.ListSwarmMembers(ctx, sw.ID)
	if err != nil {
		return nil, "", nil, errUp(err)
	}
	actor := strings.ToLower(strings.TrimSpace(callerMember))
	if actor == "" {
		actor = domain.SwarmCoordinator
	}
	if actor != domain.SwarmMonitor && actor != "system" {
		idx := slices.IndexFunc(members, func(m domain.SwarmMember) bool { return m.Name == actor })
		if idx < 0 || members[idx].Killed {
			return nil, "", nil, errForbid("成员 %q 不在活跃 Swarm 中", actor)
		}
	}
	return sw, actor, members, nil
}
