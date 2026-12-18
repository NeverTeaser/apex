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
		a.SandboxTaskName, a.SandboxState, a.SandboxLastUsedAt, a.UpdatedAt = sandboxTask, state, lastUsed, time.Now().UTC()
		m.HarnessAgents[k] = a
	}
	return nil
}
func (m *MemMeta) ListIdleHarnessSandboxes(_ cx, idleBefore time.Time, limit int) ([]domain.HarnessAgent, error) {
	list, _ := gList(&m.Mu, m.HarnessAgents, func(a domain.HarnessAgent) bool {
		return a.SandboxTaskName != "" && (a.SandboxState == "starting" || a.SandboxState == "running") && a.SandboxLastUsedAt != nil && a.SandboxLastUsedAt.Before(idleBefore)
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
	m.SessionSandboxes[k] = domain.SessionSandboxLease{
		Atespace: ns, TaskName: task, SessionID: sid, SandboxTaskName: sandboxTask, SandboxLastUsedAt: ts,
	}
	return nil
}
func (m *MemMeta) ListIdleSessionSandboxes(_ cx, idleBefore time.Time, limit int) ([]domain.SessionSandboxLease, error) {
	list, _ := gList(&m.Mu, m.SessionSandboxes, func(l domain.SessionSandboxLease) bool {
		return l.SandboxTaskName != "" && l.SandboxLastUsedAt.Before(idleBefore)
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}
