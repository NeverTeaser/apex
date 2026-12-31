package testutil

import (
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (m *MemMeta) ListHarnessAgents(_ cx, ns string) ([]domain.HarnessAgent, error) {
	return gListSort(&m.Mu, m.HarnessAgents, func(a domain.HarnessAgent) bool { return ns == "" || a.Atespace == ns }, func(a domain.HarnessAgent) string { return a.Name })
}
func (m *MemMeta) GetHarnessAgent(_ cx, ns, name string) (*domain.HarnessAgent, error) {
	if ns == "" {
		ns = "default"
	}
	return gGet(&m.Mu, m.HarnessAgents, ns+"/"+name)
}
func (m *MemMeta) GetHarnessAgentByID(_ cx, id string) (*domain.HarnessAgent, error) {
	return gFind(&m.Mu, m.HarnessAgents, func(a domain.HarnessAgent) bool { return a.ID == id })
}
func (m *MemMeta) UpsertHarnessAgent(_ cx, a domain.HarnessAgent) (domain.HarnessAgent, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.HarnessAgents == nil {
		m.HarnessAgents = map[string]domain.HarnessAgent{}
	}
	if a.Atespace == "" {
		a.Atespace = "default"
	}
	k := a.Atespace + "/" + a.Name
	now := time.Now().UTC()
	if prev, ok := m.HarnessAgents[k]; ok {
		a.ID = prev.ID
		a.ConfigVersion = prev.ConfigVersion + 1
		a.CreatedAt = prev.CreatedAt
		if a.SandboxTaskName == "" && a.WorkspaceName == prev.WorkspaceName {
			a.SandboxTaskName = prev.SandboxTaskName
			a.SandboxState = prev.SandboxState
			a.SandboxLastUsedAt = prev.SandboxLastUsedAt
		}
	} else {
		if a.ConfigVersion == 0 {
			a.ConfigVersion = 1
		}
		if a.CreatedAt.IsZero() {
			a.CreatedAt = now
		}
		if a.SandboxState == "" {
			a.SandboxState = "none"
		}
	}
	a.UpdatedAt = now
	m.HarnessAgents[k] = a
	return a, nil
}
func (m *MemMeta) DeleteHarnessAgent(_ cx, ns, name string) (bool, error) {
	if ns == "" {
		ns = "default"
	}
	return gDel(&m.Mu, m.HarnessAgents, ns+"/"+name)
}
func (m *MemMeta) UpdateHarnessSandboxState(_ cx, ns, name, sandboxTask, state string, lastUsed *time.Time) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	k := ns + "/" + name
	if a, ok := m.HarnessAgents[k]; ok {
		if a.SandboxTaskName != sandboxTask {
			a.SandboxLeaseGen++
			a.SandboxStartupDone = false
			a.SandboxActiveRefs = 0
			a.SandboxActiveJobs = 0
		}
		a.SandboxTaskName, a.SandboxState, a.SandboxLastUsedAt, a.UpdatedAt = sandboxTask, state, lastUsed, time.Now().UTC()
		m.HarnessAgents[k] = a
	}
	return nil
}
func (m *MemMeta) ListIdleHarnessSandboxes(_ cx, idleBefore time.Time, limit int) ([]domain.HarnessAgent, error) {
	now := time.Now().UTC()
	list, _ := gList(&m.Mu, m.HarnessAgents, func(a domain.HarnessAgent) bool {
		stateOK := a.SandboxState == "starting" || a.SandboxState == "running" || (a.SandboxState == "suspending" && memSuspendingStale(a.SandboxState, a.UpdatedAt, now))
		return a.SandboxTaskName != "" && stateOK && memRefExpired(a.SandboxActiveRefs, a.SandboxRefUpdatedAt, a.SandboxLastUsedAt, a.UpdatedAt, now) && a.SandboxActiveJobs == 0 && a.SandboxLastUsedAt != nil && a.SandboxLastUsedAt.Before(idleBefore)
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}
func (m *MemMeta) GetSessionSandbox(_ cx, ns, task, sid string) (string, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	if l, ok := m.SessionSandboxes[ns+"/"+task+"/"+sid]; ok {
		return l.SandboxTaskName, nil
	}
	return "", nil
}
func (m *MemMeta) UpdateSessionSandbox(_ cx, ns, task, sid, sandboxTask string, lastUsed *time.Time) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.SessionSandboxes == nil {
		m.SessionSandboxes = map[string]domain.SessionSandboxLease{}
	}
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	k := ns + "/" + task + "/" + sid
	if sandboxTask == "" {
		delete(m.SessionSandboxes, k)
		return nil
	}
	ts := time.Now().UTC()
	if lastUsed != nil {
		ts = *lastUsed
	}
	prev := m.SessionSandboxes[k]
	if prev.SandboxTaskName != sandboxTask {
		prev.SandboxLeaseGen++
		prev.SandboxStartupDone = false
		prev.SandboxActiveRefs = 0
		prev.SandboxRefUpdatedAt = nil
		prev.SandboxActiveJobs = 0
	}
	prev.Atespace, prev.TaskName, prev.SessionID, prev.SandboxTaskName, prev.SandboxState, prev.SandboxLastUsedAt, prev.UpdatedAt = ns, task, sid, sandboxTask, "running", ts, time.Now().UTC()
	m.SessionSandboxes[k] = prev
	return nil
}
func (m *MemMeta) ListIdleSessionSandboxes(_ cx, idleBefore time.Time, limit int) ([]domain.SessionSandboxLease, error) {
	now := time.Now().UTC()
	m.Mu.Lock()
	var list []domain.SessionSandboxLease
	for k, l := range m.SessionSandboxes {
		lastUsed := l.SandboxLastUsedAt
		if l.SandboxTaskName != "" && memSuspendingStale(l.SandboxState, l.UpdatedAt, now) && memRefExpired(l.SandboxActiveRefs, l.SandboxRefUpdatedAt, &lastUsed, l.UpdatedAt, now) && l.SandboxActiveJobs == 0 && l.SandboxLastUsedAt.Before(idleBefore) {
			if cfg, ok := m.SessionConfigs[k]; ok {
				if cfg.SandboxIsolation != "" {
					l.SandboxIsolation = cfg.SandboxIsolation
				}
				if cfg.WorkspaceName != "" && l.WorkspaceName == "" {
					l.WorkspaceName = cfg.WorkspaceName
				}
				if cfg.SnapshotDirty {
					l.SnapshotDirty = true
				}
				if cfg.SandboxRecoveryState != "" {
					l.SandboxRecoveryState = cfg.SandboxRecoveryState
					l.SandboxRecoveryError = cfg.SandboxRecoveryError
				}
			}
			list = append(list, l)
		}
	}
	m.Mu.Unlock()
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}
func (m *MemMeta) ClaimIdleHarnessSandbox(_ cx, ns, name, sandboxTask string, idleBefore time.Time) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	now := time.Now().UTC()
	k := ns + "/" + name
	a, ok := m.HarnessAgents[k]
	stateOK := a.SandboxState == "starting" || a.SandboxState == "running" || (a.SandboxState == "suspending" && memSuspendingStale(a.SandboxState, a.UpdatedAt, now))
	if !ok || a.SandboxTaskName != sandboxTask || !stateOK || !memRefExpired(a.SandboxActiveRefs, a.SandboxRefUpdatedAt, a.SandboxLastUsedAt, a.UpdatedAt, now) || a.SandboxActiveJobs > 0 || a.SandboxLastUsedAt == nil || !a.SandboxLastUsedAt.Before(idleBefore) {
		return false, nil
	}
	a.SandboxState, a.SandboxActiveRefs, a.SandboxRefUpdatedAt = "suspending", 0, nil
	a.SandboxLeaseGen++
	a.UpdatedAt = now
	m.HarnessAgents[k] = a
	return true, nil
}
func (m *MemMeta) claimSessionSandboxSuspending(ns, task, sid, sandboxTask string, idleBefore time.Time) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	now := time.Now().UTC()
	k := ns + "/" + task + "/" + sid
	l, ok := m.SessionSandboxes[k]
	lastUsed := l.SandboxLastUsedAt
	if !ok || l.SandboxTaskName != sandboxTask || !memSuspendingStale(l.SandboxState, l.UpdatedAt, now) || !memRefExpired(l.SandboxActiveRefs, l.SandboxRefUpdatedAt, &lastUsed, l.UpdatedAt, now) || l.SandboxActiveJobs > 0 || !l.SandboxLastUsedAt.Before(idleBefore) {
		return false, nil
	}
	l.SandboxState, l.SandboxActiveRefs, l.SandboxRefUpdatedAt, l.UpdatedAt = "suspending", 0, nil, now
	l.SandboxLeaseGen++
	m.SessionSandboxes[k] = l
	return true, nil
}
func (m *MemMeta) ClaimIdleSessionSandbox(_ cx, ns, task, sid, sandboxTask string, idleBefore time.Time) (bool, error) {
	return m.claimSessionSandboxSuspending(ns, task, sid, sandboxTask, idleBefore)
}
func (m *MemMeta) ClaimPersistentSessionSandbox(_ cx, ns, task, sid, sandboxTask string, idleBefore time.Time) (bool, error) {
	return m.claimSessionSandboxSuspending(ns, task, sid, sandboxTask, idleBefore)
}
func (m *MemMeta) AcquireSandboxLeaseRef(_ cx, ns, task, sid, sandboxTask string, sharedAgent bool) (int64, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	now := time.Now().UTC()
	if sharedAgent {
		k := ns + "/" + task
		if a, ok := m.HarnessAgents[k]; ok && a.SandboxTaskName == sandboxTask && a.SandboxState != "suspending" && a.SandboxRecoveryState == "" {
			a.SandboxActiveRefs++
			if a.SandboxLeaseGen <= 0 {
				a.SandboxLeaseGen = 1
			}
			a.SandboxLastUsedAt, a.SandboxRefUpdatedAt = &now, &now
			m.HarnessAgents[k] = a
			return a.SandboxLeaseGen, nil
		}
		return 0, nil
	}
	k := ns + "/" + task + "/" + sid
	if l, ok := m.SessionSandboxes[k]; ok && l.SandboxTaskName == sandboxTask && l.SandboxState != "suspending" && l.SandboxRecoveryState == "" {
		l.SandboxActiveRefs++
		if l.SandboxLeaseGen <= 0 {
			l.SandboxLeaseGen = 1
		}
		l.SandboxLastUsedAt, l.SandboxRefUpdatedAt = now, &now
		m.SessionSandboxes[k] = l
		return l.SandboxLeaseGen, nil
	}
	return 0, nil
}
func (m *MemMeta) ReleaseSandboxLeaseRef(_ cx, ns, task, sid, sandboxTask string, sharedAgent bool) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	now := time.Now().UTC()
	if sharedAgent {
		k := ns + "/" + task
		if a, ok := m.HarnessAgents[k]; ok && a.SandboxTaskName == sandboxTask {
			a.SandboxActiveRefs = max(0, a.SandboxActiveRefs-1)
			if a.SandboxActiveRefs == 0 {
				a.SandboxRefUpdatedAt = nil
			} else {
				a.SandboxRefUpdatedAt = &now
			}
			a.SandboxLastUsedAt = &now
			m.HarnessAgents[k] = a
		}
		return nil
	}
	k := ns + "/" + task + "/" + sid
	if l, ok := m.SessionSandboxes[k]; ok && l.SandboxTaskName == sandboxTask {
		l.SandboxActiveRefs = max(0, l.SandboxActiveRefs-1)
		if l.SandboxActiveRefs == 0 {
			l.SandboxRefUpdatedAt = nil
		} else {
			l.SandboxRefUpdatedAt = &now
		}
		l.SandboxLastUsedAt = now
		m.SessionSandboxes[k] = l
	}
	return nil
}
func (m *MemMeta) UpdateSandboxActiveJobs(_ cx, ns, sandboxTask string, activeJobs int) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	n := max(activeJobs, 0)
	now := time.Now().UTC()
	for k, a := range m.HarnessAgents {
		if a.Atespace == ns && a.SandboxTaskName == sandboxTask {
			a.SandboxActiveJobs = n
			if n > 0 {
				a.SandboxLastUsedAt = &now
			}
			m.HarnessAgents[k] = a
		}
	}
	for k, l := range m.SessionSandboxes {
		if l.Atespace == ns && l.SandboxTaskName == sandboxTask {
			l.SandboxActiveJobs = n
			if n > 0 {
				l.SandboxLastUsedAt = now
			}
			m.SessionSandboxes[k] = l
		}
	}
	return nil
}
func (m *MemMeta) MarkSandboxStartupDone(_ cx, ns, task, sid, sandboxTask string, sharedAgent, done bool) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	if sharedAgent {
		k := ns + "/" + task
		if a, ok := m.HarnessAgents[k]; ok && a.SandboxTaskName == sandboxTask {
			a.SandboxStartupDone = done
			m.HarnessAgents[k] = a
		}
		return nil
	}
	k := ns + "/" + task + "/" + sid
	if l, ok := m.SessionSandboxes[k]; ok && l.SandboxTaskName == sandboxTask {
		l.SandboxStartupDone = done
		m.SessionSandboxes[k] = l
	}
	if m.SessionConfigs != nil {
		if cfg, ok := m.SessionConfigs[k]; ok {
			cfg.SandboxStartupDone = done
			m.SessionConfigs[k] = cfg
		}
	}
	return nil
}
func (m *MemMeta) SetSandboxRecoveryState(_ cx, ns, task, sid, state, errMsg string, sharedAgent bool) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	if sharedAgent {
		k := ns + "/" + task
		if a, ok := m.HarnessAgents[k]; ok {
			a.SandboxRecoveryState, a.SandboxRecoveryError = state, errMsg
			m.HarnessAgents[k] = a
		}
		return nil
	}
	k := ns + "/" + task + "/" + sid
	if l, ok := m.SessionSandboxes[k]; ok {
		l.SandboxRecoveryState, l.SandboxRecoveryError = state, errMsg
		m.SessionSandboxes[k] = l
	}
	if m.SessionConfigs == nil {
		m.SessionConfigs = map[string]domain.SessionConfig{}
	}
	cfg := m.SessionConfigs[k]
	cfg.SandboxRecoveryState, cfg.SandboxRecoveryError = state, errMsg
	m.SessionConfigs[k] = cfg
	return nil
}
func (m *MemMeta) RenewSessionSandbox(_ cx, ns, task, sid, sandboxTask string, lastUsed time.Time) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	k := ns + "/" + task + "/" + sid
	l, ok := m.SessionSandboxes[k]
	if !ok || l.SandboxTaskName != sandboxTask || l.SandboxState == "suspending" {
		return false, nil
	}
	l.SandboxState = "running"
	l.SandboxLastUsedAt = lastUsed.UTC()
	l.UpdatedAt = time.Now().UTC()
	m.SessionSandboxes[k] = l
	return true, nil
}
func (m *MemMeta) ListSessionSandboxesForTask(_ cx, ns, task string) ([]domain.SessionSandboxLease, error) {
	if ns == "" {
		ns = "default"
	}
	return gList(&m.Mu, m.SessionSandboxes, func(l domain.SessionSandboxLease) bool {
		return l.Atespace == ns && l.TaskName == task && l.SandboxTaskName != ""
	})
}
func (m *MemMeta) MarkSessionSnapshotDirty(_ cx, ns, task, sid string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	k := ns + "/" + task + "/" + sid
	if l, ok := m.SessionSandboxes[k]; ok {
		l.SnapshotDirty = true
		m.SessionSandboxes[k] = l
	}
	if m.SessionConfigs == nil {
		m.SessionConfigs = map[string]domain.SessionConfig{}
	}
	cfg := m.SessionConfigs[k]
	cfg.SnapshotDirty = true
	m.SessionConfigs[k] = cfg
	return nil
}
func (m *MemMeta) SaveSessionSnapshotMeta(_ cx, ns, task, sid, key string, size int64, sha string, updatedAt time.Time) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if sid == "" {
		sid = "default"
	}
	k := ns + "/" + task + "/" + sid
	activeRefs := 0
	if l, ok := m.SessionSandboxes[k]; ok {
		activeRefs = l.SandboxActiveRefs
		l.SnapshotKey, l.SnapshotDirty = key, activeRefs > 0
		m.SessionSandboxes[k] = l
	}
	if m.SessionConfigs == nil {
		m.SessionConfigs = map[string]domain.SessionConfig{}
	}
	cfg := m.SessionConfigs[k]
	ts := updatedAt.UTC()
	cfg.SnapshotKey, cfg.SnapshotSize, cfg.SnapshotSHA256, cfg.SnapshotDirty, cfg.SnapshotUpdatedAt = key, size, sha, activeRefs > 0, &ts
	m.SessionConfigs[k] = cfg
	return nil
}
func (m *MemMeta) MarkHarnessSnapshotDirty(_ cx, ns, name string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	k := ns + "/" + name
	if a, ok := m.HarnessAgents[k]; ok {
		a.SnapshotDirty = true
		m.HarnessAgents[k] = a
	}
	return nil
}
func (m *MemMeta) SaveHarnessSnapshotMeta(_ cx, ns, name, key string, updatedAt time.Time) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	k := ns + "/" + name
	if a, ok := m.HarnessAgents[k]; ok {
		ts := updatedAt.UTC()
		a.SnapshotKey = key
		a.SnapshotDirty = a.SandboxActiveRefs > 0
		a.SnapshotUpdatedAt = &ts
		m.HarnessAgents[k] = a
	}
	return nil
}
