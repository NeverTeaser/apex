package testutil

import (
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (m *MemMeta) initSwarmMapsLocked() {
	if m.Swarms == nil {
		m.Swarms = map[string]domain.Swarm{}
	}
	if m.SwarmMembers == nil {
		m.SwarmMembers = map[string]map[string]domain.SwarmMember{}
	}
	if m.SwarmPosts == nil {
		m.SwarmPosts = map[string][]domain.SwarmPost{}
	}
}

func cloneSwarm(sw domain.Swarm) domain.Swarm {
	sw.Channels = slices.Clone(sw.Channels)
	if sw.Plan != nil {
		p := *sw.Plan
		if p.Goal != nil {
			g := *p.Goal
			p.Goal = &g
		}
		if p.Tasks != nil {
			t := make(map[string]string, len(p.Tasks))
			for k, v := range p.Tasks {
				t[k] = v
			}
			p.Tasks = t
		}
		if p.Threads != nil {
			th := make([]domain.SwarmPlanThread, len(p.Threads))
			for i, x := range p.Threads {
				x.Tasks = slices.Clone(x.Tasks)
				th[i] = x
			}
			p.Threads = th
		}
		sw.Plan = &p
	}
	if sw.Done != nil {
		d := *sw.Done
		sw.Done = &d
	}
	return sw
}

func cloneSwarmMember(mem domain.SwarmMember) domain.SwarmMember {
	mem.Channels = slices.Clone(mem.Channels)
	return mem
}

func cloneSwarmPost(p domain.SwarmPost) domain.SwarmPost {
	p.To = slices.Clone(p.To)
	p.Refs = slices.Clone(p.Refs)
	p.Artifacts = slices.Clone(p.Artifacts)
	return p
}

func (m *MemMeta) CreateSwarm(_ cx, sw domain.Swarm, initialMembers []domain.SwarmMember) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.initSwarmMapsLocked()
	now := time.Now().UTC()
	if sw.CreatedAt.IsZero() {
		sw.CreatedAt = now
	}
	if sw.UpdatedAt.IsZero() {
		sw.UpdatedAt = now
	}
	if sw.NextSeq <= 0 {
		sw.NextSeq = 1
	}
	if len(sw.Channels) == 0 {
		sw.Channels = []domain.SwarmChannel{{Name: domain.SwarmMainChannel}}
	}
	m.Swarms[sw.ID] = cloneSwarm(sw)
	if m.SwarmMembers[sw.ID] == nil {
		m.SwarmMembers[sw.ID] = map[string]domain.SwarmMember{}
	}
	for _, mem := range initialMembers {
		mem.SwarmID = sw.ID
		if mem.JoinedAt.IsZero() {
			mem.JoinedAt = now
		}
		mem.UpdatedAt = now
		if len(mem.Channels) == 0 {
			mem.Channels = []string{domain.SwarmMainChannel}
		}
		m.SwarmMembers[sw.ID][mem.Name] = cloneSwarmMember(mem)
	}
	return nil
}

func (m *MemMeta) GetSwarm(_ cx, id string) (*domain.Swarm, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	sw, ok := m.Swarms[strings.TrimSpace(id)]
	if !ok {
		return nil, nil
	}
	cp := cloneSwarm(sw)
	return &cp, nil
}

func (m *MemMeta) GetSwarmByTeamSession(_ cx, teamID, sessionID string) (*domain.Swarm, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	tid, sid := strings.TrimSpace(teamID), strings.TrimSpace(sessionID)
	for _, sw := range m.Swarms {
		if sw.TeamID == tid && sw.SessionID == sid {
			cp := cloneSwarm(sw)
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *MemMeta) ListSwarms(_ cx, atespace, teamID string, limit int) ([]domain.Swarm, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	ns, tid := strings.TrimSpace(atespace), strings.TrimSpace(teamID)
	var out []domain.Swarm
	for _, sw := range m.Swarms {
		if (ns != "" && !strings.EqualFold(sw.Atespace, ns)) || (tid != "" && sw.TeamID != tid) {
			continue
		}
		out = append(out, cloneSwarm(sw))
	}
	slices.SortFunc(out, func(a, b domain.Swarm) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemMeta) ListActiveSwarms(_ cx, limit int) ([]domain.Swarm, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	cutoff := time.Now().UTC().Add(-60 * time.Minute)
	var out []domain.Swarm
	for _, sw := range m.Swarms {
		if sw.Done == nil || !sw.UpdatedAt.Before(cutoff) {
			out = append(out, cloneSwarm(sw))
		}
	}
	slices.SortFunc(out, func(a, b domain.Swarm) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemMeta) UpdateSwarm(_ cx, sw domain.Swarm) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.initSwarmMapsLocked()
	cur, ok := m.Swarms[sw.ID]
	if !ok {
		return nil
	}
	sw.NextSeq = max(cur.NextSeq, sw.NextSeq)
	sw.UpdatedAt = time.Now().UTC()
	m.Swarms[sw.ID] = cloneSwarm(sw)
	return nil
}

func (m *MemMeta) DeleteSwarm(_ cx, id string) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	id = strings.TrimSpace(id)
	_, ok := m.Swarms[id]
	delete(m.Swarms, id)
	delete(m.SwarmMembers, id)
	delete(m.SwarmPosts, id)
	return ok, nil
}

func (m *MemMeta) DeleteSwarmsByTeam(_ cx, teamID string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	tid := strings.TrimSpace(teamID)
	for id, sw := range m.Swarms {
		if sw.TeamID == tid {
			delete(m.Swarms, id)
			delete(m.SwarmMembers, id)
			delete(m.SwarmPosts, id)
		}
	}
	return nil
}

func (m *MemMeta) UpsertSwarmMember(_ cx, mem domain.SwarmMember) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.initSwarmMapsLocked()
	if m.SwarmMembers[mem.SwarmID] == nil {
		m.SwarmMembers[mem.SwarmID] = map[string]domain.SwarmMember{}
	}
	if mem.JoinedAt.IsZero() {
		mem.JoinedAt = time.Now().UTC()
	}
	mem.UpdatedAt = time.Now().UTC()
	if len(mem.Channels) == 0 {
		mem.Channels = []string{domain.SwarmMainChannel}
	}
	m.SwarmMembers[mem.SwarmID][mem.Name] = cloneSwarmMember(mem)
	return nil
}

func (m *MemMeta) ListSwarmMembers(_ cx, swarmID string) ([]domain.SwarmMember, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	mm := m.SwarmMembers[strings.TrimSpace(swarmID)]
	out := make([]domain.SwarmMember, 0, len(mm))
	for _, mem := range mm {
		out = append(out, cloneSwarmMember(mem))
	}
	slices.SortFunc(out, func(a, b domain.SwarmMember) int {
		if (a.Role == domain.SwarmCoordinator) != (b.Role == domain.SwarmCoordinator) {
			if a.Role == domain.SwarmCoordinator {
				return -1
			}
			return 1
		}
		if c := a.JoinedAt.Compare(b.JoinedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

func (m *MemMeta) FindSwarmMemberByRun(_ cx, runID string) (*domain.SwarmMember, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	rid := strings.TrimSpace(runID)
	if rid == "" {
		return nil, nil
	}
	for _, mm := range m.SwarmMembers {
		for _, mem := range mm {
			if mem.ActiveRunID == rid {
				cp := cloneSwarmMember(mem)
				return &cp, nil
			}
		}
	}
	return nil, nil
}

func (m *MemMeta) ClaimSwarmMemberTurn(_ cx, swarmID, name, runID string, lastReadSeq, wokeAtSeq int) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	mm := m.SwarmMembers[swarmID]
	if mm == nil {
		return false, nil
	}
	mem, ok := mm[name]
	if !ok || mem.Killed || mem.ActiveRunID != "" {
		return false, nil
	}
	mem.ActiveRunID = runID
	if lastReadSeq > mem.LastReadSeq {
		mem.LastReadSeq = lastReadSeq
	}
	if wokeAtSeq > 0 {
		mem.WokeAtSeq = wokeAtSeq
	}
	mem.UpdatedAt = time.Now().UTC()
	mm[name] = mem
	return true, nil
}

func (m *MemMeta) ReleaseSwarmMemberTurn(_ cx, swarmID, name, expectedRunID string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	mm := m.SwarmMembers[swarmID]
	if mm == nil {
		return nil
	}
	mem, ok := mm[name]
	if !ok {
		return nil
	}
	if expectedRunID == "" || mem.ActiveRunID == expectedRunID {
		mem.ActiveRunID = ""
		mem.UpdatedAt = time.Now().UTC()
		mm[name] = mem
	}
	return nil
}

func (m *MemMeta) AdvanceSwarmMemberReadSeq(_ cx, swarmID, name string, lastReadSeq int) error {
	if lastReadSeq <= 0 {
		return nil
	}
	m.Mu.Lock()
	defer m.Mu.Unlock()
	mm := m.SwarmMembers[swarmID]
	if mm == nil {
		return nil
	}
	mem, ok := mm[name]
	if !ok || lastReadSeq <= mem.LastReadSeq {
		return nil
	}
	mem.LastReadSeq = lastReadSeq
	mem.UpdatedAt = time.Now().UTC()
	mm[name] = mem
	return nil
}

func (m *MemMeta) AppendSwarmPost(_ cx, post domain.SwarmPost) (domain.SwarmPost, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.initSwarmMapsLocked()
	sw, ok := m.Swarms[post.SwarmID]
	if !ok {
		return domain.SwarmPost{}, domain.ErrNotFound
	}
	if sw.NextSeq <= 0 {
		sw.NextSeq = 1
	}
	post.Seq = sw.NextSeq
	sw.NextSeq++
	if post.Time.IsZero() {
		post.Time = time.Now().UTC()
	}
	if post.To == nil {
		post.To = []string{}
	}
	sw.UpdatedAt = post.Time
	m.Swarms[post.SwarmID] = sw
	m.SwarmPosts[post.SwarmID] = append(m.SwarmPosts[post.SwarmID], cloneSwarmPost(post))
	return cloneSwarmPost(post), nil
}

func (m *MemMeta) UpdateSwarmPostRecipients(_ cx, swarmID string, seq int, to []string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	posts := m.SwarmPosts[swarmID]
	for i := range posts {
		if posts[i].Seq == seq {
			posts[i].To = slices.Clone(to)
			break
		}
	}
	return nil
}

func (m *MemMeta) ListSwarmPosts(_ cx, swarmID string, afterSeq, limit int) ([]domain.SwarmPost, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	all := m.SwarmPosts[swarmID]
	var out []domain.SwarmPost
	if afterSeq > 0 {
		for _, p := range all {
			if p.Seq > afterSeq {
				out = append(out, cloneSwarmPost(p))
			}
		}
		if limit > 0 && len(out) > limit {
			out = out[:limit]
		}
		return out, nil
	}
	start := 0
	if limit > 0 && len(all) > limit {
		start = len(all) - limit
	}
	out = make([]domain.SwarmPost, 0, len(all)-start)
	for _, p := range all[start:] {
		out = append(out, cloneSwarmPost(p))
	}
	return out, nil
}

func (m *MemMeta) CountSwarmPosts(_ cx, swarmID string) (int, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	return len(m.SwarmPosts[swarmID]), nil
}
