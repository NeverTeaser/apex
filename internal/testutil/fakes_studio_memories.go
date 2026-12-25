package testutil

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (m *MemMeta) GetSkill(_ cx, id string) (*domain.Skill, error) { return gGet(&m.Mu, m.Skills, id) }
func (m *MemMeta) GetSkillsByIDs(_ cx, ids []string) (map[string]domain.Skill, error) {
	return gGetMany(&m.Mu, m.Skills, ids)
}
func (m *MemMeta) UpsertSkill(_ cx, s domain.Skill) error    { return gPut(&m.Mu, m.Skills, s.ID, s) }
func (m *MemMeta) DeleteSkill(_ cx, id string) (bool, error) { return gDel(&m.Mu, m.Skills, id) }
func (m *MemMeta) ListSkills(_ cx, tid string) ([]domain.Skill, error) {
	return gListSort(&m.Mu, m.Skills, func(s domain.Skill) bool { return tid == "" || s.IsShared || s.TenantID == "" || s.TenantID == tid }, func(s domain.Skill) string { return s.ID })
}
func (m *MemMeta) GetMCPServer(_ cx, id string) (*domain.MCPServer, error) {
	return gGet(&m.Mu, m.MCPs, id)
}
func (m *MemMeta) GetMCPServersByIDs(_ cx, ids []string) (map[string]domain.MCPServer, error) {
	return gGetMany(&m.Mu, m.MCPs, ids)
}
func (m *MemMeta) UpsertMCPServer(_ cx, s domain.MCPServer) error {
	return gPut(&m.Mu, m.MCPs, s.ID, s)
}
func (m *MemMeta) DeleteMCPServer(_ cx, id string) (bool, error) { return gDel(&m.Mu, m.MCPs, id) }
func (m *MemMeta) ListMCPServers(_ cx, tid string) ([]domain.MCPServer, error) {
	return gList(&m.Mu, m.MCPs, func(s domain.MCPServer) bool { return tid == "" || s.IsShared || s.TenantID == "" || s.TenantID == tid })
}
func (m *MemMeta) UpdateMCPServerTools(_ cx, id string, tools []domain.MCPToolDescriptor) error {
	m.Mu.Lock()
	if s, ok := m.MCPs[id]; ok {
		s.CachedTools = tools
		m.MCPs[id] = s
	}
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) GetEnvProfile(_ cx, id string) (*domain.EnvProfile, error) {
	return gGet(&m.Mu, m.EnvProfiles, id)
}
func (m *MemMeta) UpsertEnvProfile(_ cx, p domain.EnvProfile) error {
	return gPut(&m.Mu, m.EnvProfiles, p.ID, p)
}
func (m *MemMeta) DeleteEnvProfile(_ cx, id string) (bool, error) {
	return gDel(&m.Mu, m.EnvProfiles, id)
}
func (m *MemMeta) ListEnvProfiles(_ cx, tid string) ([]domain.EnvProfile, error) {
	return gList(&m.Mu, m.EnvProfiles, func(p domain.EnvProfile) bool {
		return tid == "" || p.IsShared || p.TenantID == "" || p.TenantID == tid
	})
}
func (m *MemMeta) CreateToolApproval(_ cx, a domain.ToolApproval) error {
	m.Mu.Lock()
	if m.Approvals == nil {
		m.Approvals = map[string]domain.ToolApproval{}
	}
	if _, exists := m.Approvals[a.ID]; !exists {
		if a.CreatedAt.IsZero() {
			a.CreatedAt = time.Now().UTC()
		}
		if a.ExpiresAt.IsZero() {
			a.ExpiresAt = a.CreatedAt.Add(10 * time.Minute)
		}
		if a.Status == "" {
			a.Status = "pending"
		}
		m.Approvals[a.ID] = a
	}
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) GetToolApproval(_ cx, id string) (*domain.ToolApproval, error) {
	return gGet(&m.Mu, m.Approvals, id)
}
func (m *MemMeta) ListToolApprovals(_ cx, atespace, status, runID string, limit int) ([]domain.ToolApproval, error) {
	list, _ := gList(&m.Mu, m.Approvals, func(a domain.ToolApproval) bool {
		return (atespace == "" || a.Atespace == atespace) && (status == "" || a.Status == status) && (runID == "" || a.RunID == runID)
	})
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}
func (m *MemMeta) DecideToolApproval(_ cx, id, status, decisionBy, reason string) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	a, ok := m.Approvals[id]
	if !ok || a.Status != "pending" {
		return false, nil
	}
	now := time.Now().UTC()
	a.Status, a.DecisionBy, a.DecisionReason, a.DecidedAt = status, decisionBy, reason, &now
	m.Approvals[id] = a
	return true, nil
}
func (m *MemMeta) CancelPendingApprovalsForRun(_ cx, runID, reason string) (int64, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	now := time.Now().UTC()
	var n int64
	for id, a := range m.Approvals {
		if a.RunID == runID && a.Status == "pending" {
			a.Status, a.DecisionBy, a.DecisionReason, a.DecidedAt = "canceled", "system", reason, &now
			m.Approvals[id] = a
			n++
		}
	}
	return n, nil
}
func (m *MemMeta) ListMemories(_ cx, tid, eu string) ([]domain.Memory, error) {
	return gListSort(&m.Mu, m.Memories, func(it domain.Memory) bool {
		return (it.TenantID == tid || it.IsShared) && (it.EndUserID == "" || it.EndUserID == eu)
	}, func(it domain.Memory) string { return it.ID })
}
func (m *MemMeta) GetMemory(_ cx, id string) (*domain.Memory, error) {
	return gGet(&m.Mu, m.Memories, id)
}
func (m *MemMeta) ListMemorySlugs(_ cx, tid, exclude string) ([]string, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	var out []string
	for _, v := range m.Memories {
		if v.TenantID == tid && v.ID != exclude {
			out = append(out, v.Slug)
		}
	}
	return out, nil
}
func fakeReadKey(v domain.Memory) string {
	h := sha256.Sum256(fmt.Appendf(nil, "%s:%d", v.ID, v.Version))
	return hex.EncodeToString(h[:16])
}
func (m *MemMeta) GetMemoryMounts(_ cx, ids []string) (map[string]domain.MemoryMount, error) {
	items, _ := gGetMany(&m.Mu, m.Memories, ids)
	out := make(map[string]domain.MemoryMount, len(items))
	for id, v := range items {
		content := v.Content
		if v.InjectMode == "on_demand" || len(content) > 65536 || v.InjectMode == "auto" && len(content) > 6144 {
			content = ""
		}
		out[id] = domain.MemoryMount{ID: id, TenantID: v.TenantID, EndUserID: v.EndUserID, IsShared: v.IsShared, Slug: v.Slug, Name: v.Name, Summary: v.Summary, Description: v.Description, InjectMode: v.InjectMode, Content: content, ReadKey: fakeReadKey(v)}
	}
	return out, nil
}
func (m *MemMeta) ReadMemoryBodies(_ cx, keys []string) (map[string]string, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	out := map[string]string{}
	for _, v := range m.Memories {
		key := fakeReadKey(v)
		if slices.Contains(keys, key) {
			out[key] = v.Content
		}
	}
	return out, nil
}
func (m *MemMeta) UpsertMemoryCAS(ctx cx, it domain.Memory, expectedVersion int64, changeNote, updatedBy string) (domain.Memory, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	prev, ok := m.Memories[it.ID]
	if m.Memories == nil {
		m.Memories = map[string]domain.Memory{}
	}
	if m.MemoryVersions == nil {
		m.MemoryVersions = map[string][]domain.MemoryVersion{}
	}
	if ok != (expectedVersion > 0) || prev.Version != expectedVersion || ok && prev.EndUserID != it.EndUserID {
		return domain.Memory{}, domain.ErrConflict
	}
	for id, other := range m.Memories {
		if id != it.ID && other.TenantID == it.TenantID && other.Slug == it.Slug {
			return domain.Memory{}, fmt.Errorf("duplicate memory slug %q in tenant %q", it.Slug, it.TenantID)
		}
	}
	now := time.Now().UTC()
	it.Version = prev.Version + 1
	it.CreatedAt = prev.CreatedAt
	if !ok {
		it.CreatedAt = now
	}
	it.UpdatedAt = now
	m.Memories[it.ID] = it
	m.MemoryVersions[it.ID] = append(m.MemoryVersions[it.ID], domain.MemoryVersion{
		MemoryID: it.ID, Version: it.Version, Name: it.Name, Description: it.Description,
		Summary: it.Summary, Content: it.Content, ChangeNote: changeNote, UpdatedBy: updatedBy, CreatedAt: now,
	})
	return it, nil
}
func (m *MemMeta) DeleteMemory(_ cx, id string) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	_, ok := m.Memories[id]
	delete(m.Memories, id)
	delete(m.MemoryVersions, id)
	return ok, nil
}
func (m *MemMeta) ListMemoryVersions(_ cx, memoryID string, limit int) ([]domain.MemoryVersion, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	list := append([]domain.MemoryVersion(nil), m.MemoryVersions[memoryID]...)
	sort.Slice(list, func(i, j int) bool { return list[i].Version > list[j].Version })
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}
func (m *MemMeta) GetMemoryVersion(_ cx, memoryID string, version int64) (*domain.MemoryVersion, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	for _, v := range m.MemoryVersions[memoryID] {
		if v.Version == version {
			cp := v
			return &cp, nil
		}
	}
	return nil, nil
}
func (m *MemMeta) CreateDreamJob(_ cx, j domain.MemoryDreamJob) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.DreamJobs == nil {
		m.DreamJobs = map[string]domain.MemoryDreamJob{}
	}
	now := time.Now().UTC()
	if j.CreatedAt.IsZero() {
		j.CreatedAt = now
	}
	j.UpdatedAt = now
	if j.Status == "" {
		j.Status = "pending"
	}
	m.DreamJobs[j.ID] = j
	return nil
}
func (m *MemMeta) GetDreamJob(_ cx, id string) (*domain.MemoryDreamJob, error) {
	return gGet(&m.Mu, m.DreamJobs, id)
}
func (m *MemMeta) ListDreamJobs(_ cx, tenantID, endUserID string, limit int) ([]domain.MemoryDreamJob, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	var out []domain.MemoryDreamJob
	for _, j := range m.DreamJobs {
		if j.TenantID == tenantID && j.EndUserID == endUserID {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (m *MemMeta) ClaimDueDreamJobs(_ cx, limit int) ([]domain.MemoryDreamJob, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	now := time.Now().UTC()
	var claimed []domain.MemoryDreamJob
	for k, j := range m.DreamJobs {
		if limit > 0 && len(claimed) >= limit {
			break
		}
		if j.Status == "pending" {
			j.Status, j.UpdatedAt = "running", now
			m.DreamJobs[k] = j
			claimed = append(claimed, j)
		}
	}
	return claimed, nil
}
func (m *MemMeta) RecoverStaleDreamJobs(_ cx, staleBefore time.Time) (int64, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	var n int64
	now := time.Now().UTC()
	for k, j := range m.DreamJobs {
		if j.Status == "running" && j.UpdatedAt.Before(staleBefore) {
			j.Status, j.UpdatedAt = "pending", now
			m.DreamJobs[k] = j
			n++
		}
	}
	return n, nil
}
func (m *MemMeta) FinishDreamJob(_ cx, j domain.MemoryDreamJob) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if cur, ok := m.DreamJobs[j.ID]; ok {
		now := time.Now().UTC()
		cur.Status, cur.ResultName, cur.ResultDescription, cur.ResultSummary, cur.ResultContent, cur.SavedMemoryID, cur.ErrorMessage, cur.InputTokens, cur.OutputTokens, cur.UpdatedAt, cur.FinishedAt = j.Status, j.ResultName, j.ResultDescription, j.ResultSummary, j.ResultContent, j.SavedMemoryID, j.ErrorMessage, j.InputTokens, j.OutputTokens, now, &now
		m.DreamJobs[j.ID] = cur
	}
	return nil
}
func cloneSessionConfig(c domain.SessionConfig) domain.SessionConfig {
	cp := c
	cp.MemoryIDs = append([]string(nil), c.MemoryIDs...)
	cp.EnvProfileIDs = append([]string(nil), c.EnvProfileIDs...)
	cp.SkillIDs = append([]string(nil), c.SkillIDs...)
	cp.MCPBindings = append([]domain.MCPBinding(nil), c.MCPBindings...)
	cp.CollabAllowedAgents = append([]string(nil), c.CollabAllowedAgents...)
	if c.CollabEnabled != nil {
		b := *c.CollabEnabled
		cp.CollabEnabled = &b
	}
	if c.ExtraEnv != nil {
		cp.ExtraEnv = make(map[string]string, len(c.ExtraEnv))
		for k, v := range c.ExtraEnv {
			cp.ExtraEnv[k] = v
		}
	}
	return cp
}
func (m *MemMeta) GetSessionConfig(_ cx, ns, task, sid string) (*domain.SessionConfig, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if c, ok := m.SessionConfigs[ns+"/"+task+"/"+sid]; ok {
		cp := cloneSessionConfig(c)
		return &cp, nil
	}
	return nil, nil
}
func (m *MemMeta) UpsertSessionConfig(_ cx, ns, task, sid string, cfg domain.SessionConfig) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.SessionConfigs == nil {
		m.SessionConfigs = map[string]domain.SessionConfig{}
	}
	cp := cloneSessionConfig(cfg)
	if prev, ok := m.SessionConfigs[ns+"/"+task+"/"+sid]; ok {
		if cp.CompactionSummary == "" {
			cp.CompactionSummary = prev.CompactionSummary
		}
		if cp.CompactedBefore == nil {
			cp.CompactedBefore = prev.CompactedBefore
		}
		if cp.CompactionCount == 0 {
			cp.CompactionCount = prev.CompactionCount
		}
	}
	m.SessionConfigs[ns+"/"+task+"/"+sid] = cp
	k, now := ns+"/"+task, time.Now().UTC()
	for i := range m.Sessions[k] {
		if m.Sessions[k][i].SessionID == sid {
			if cfg.Title != "" {
				m.Sessions[k][i].Title = cfg.Title
			}
			m.Sessions[k][i].MemoryIDs = cp.MemoryIDs
			m.Sessions[k][i].EnvProfileIDs = cp.EnvProfileIDs
			m.Sessions[k][i].ExtraEnv = cp.ExtraEnv
			m.Sessions[k][i].SkillIDs = cp.SkillIDs
			m.Sessions[k][i].MCPBindings = cp.MCPBindings
			m.Sessions[k][i].SystemPrompt = cp.SystemPrompt
			m.Sessions[k][i].SystemPromptMode = cp.SystemPromptMode
			m.Sessions[k][i].CollabEnabled = cp.CollabEnabled
			m.Sessions[k][i].CollabAllowedAgents = cp.CollabAllowedAgents
			m.Sessions[k][i].ModelConfigID = cp.ModelConfigID
			m.Sessions[k][i].ReasoningEffort = cp.ReasoningEffort
			m.Sessions[k][i].MaxSteps = cfg.MaxSteps
			m.Sessions[k][i].LastUpdatedAt = now
			return nil
		}
	}
	m.Sessions[k] = append(m.Sessions[k], tSess{
		SessionID: sid, Title: cfg.Title, MemoryIDs: cp.MemoryIDs, EnvProfileIDs: cp.EnvProfileIDs,
		ExtraEnv: cp.ExtraEnv, SkillIDs: cp.SkillIDs, MCPBindings: cp.MCPBindings,
		SystemPrompt: cp.SystemPrompt, SystemPromptMode: cp.SystemPromptMode,
		CollabEnabled: cp.CollabEnabled, CollabAllowedAgents: cp.CollabAllowedAgents,
		ModelConfigID: cp.ModelConfigID, ReasoningEffort: cp.ReasoningEffort,
		MaxSteps: cfg.MaxSteps, LastUpdatedAt: now,
	})
	return nil
}
func (m *MemMeta) SaveSessionCompaction(_ cx, ns, task, sid, summary string, compactedBefore time.Time) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.SessionConfigs == nil {
		m.SessionConfigs = map[string]domain.SessionConfig{}
	}
	k := ns + "/" + task + "/" + sid
	c := m.SessionConfigs[k]
	ts := compactedBefore.UTC()
	c.CompactionSummary = summary
	c.CompactedBefore = &ts
	c.CompactionCount++
	m.SessionConfigs[k] = c
	return nil
}
func (m *MemMeta) ClearSessionCompaction(_ cx, ns, task, sid string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	k := ns + "/" + task + "/" + sid
	if c, ok := m.SessionConfigs[k]; ok {
		c.CompactionSummary = ""
		c.CompactedBefore = nil
		c.CompactionCount = 0
		m.SessionConfigs[k] = c
	}
	return nil
}
