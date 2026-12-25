package testutil

import (
	"sort"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (m *MemMeta) ListTriggers(_ cx, ns string) ([]domain.AgentTrigger, error) {
	if ns == "" {
		ns = "default"
	}
	return gList(&m.Mu, m.Triggers, func(t domain.AgentTrigger) bool { return t.Atespace == ns })
}
func (m *MemMeta) GetTrigger(_ cx, id string) (*domain.AgentTrigger, error) {
	return gGet(&m.Mu, m.Triggers, id)
}
func (m *MemMeta) UpsertTrigger(_ cx, t domain.AgentTrigger) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.Triggers == nil {
		m.Triggers = map[string]domain.AgentTrigger{}
	}
	if prev, ok := m.Triggers[t.ID]; ok {
		if t.Secret == "" {
			t.Secret = prev.Secret
		}
		if t.CreatedAt.IsZero() {
			t.CreatedAt = prev.CreatedAt
		}
	} else if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}
	t.HasSecret = t.Secret != ""
	t.UpdatedAt = time.Now().UTC()
	m.Triggers[t.ID] = t
	return nil
}
func (m *MemMeta) DeleteTrigger(_ cx, id string) (bool, error) {
	return gDel(&m.Mu, m.Triggers, id)
}
func (m *MemMeta) ClaimDueCronTriggers(_ cx, now, holdUntil time.Time, limit int) ([]domain.AgentTrigger, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	var out []domain.AgentTrigger
	for id, t := range m.Triggers {
		if !t.Enabled || t.Kind != domain.TriggerKindCron || t.NextRunAt == nil || t.NextRunAt.After(now) {
			continue
		}
		hold := holdUntil.UTC()
		t.NextRunAt = &hold
		m.Triggers[id] = t
		out = append(out, t)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}
func (m *MemMeta) UpdateTriggerRunState(_ cx, id, runID, status, errMsg string, nextRun *time.Time, failed bool) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	t, ok := m.Triggers[id]
	if !ok {
		return nil
	}
	now := time.Now().UTC()
	t.LastRunAt = &now
	if runID != "" {
		t.LastRunID = runID
	}
	t.LastStatus, t.LastError = status, errMsg
	if nextRun != nil {
		nr := nextRun.UTC()
		t.NextRunAt = &nr
	}
	if failed {
		t.ConsecutiveFailures++
	} else {
		t.ConsecutiveFailures = 0
	}
	m.Triggers[id] = t
	return nil
}
func (m *MemMeta) CreateTriggerDelivery(_ cx, d domain.TriggerDelivery) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now().UTC()
	}
	m.TriggerDeliveries = append(m.TriggerDeliveries, d)
	return nil
}
func (m *MemMeta) ListTriggerDeliveries(_ cx, ns, triggerID string, limit int) ([]domain.TriggerDelivery, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	out := make([]domain.TriggerDelivery, 0)
	for _, d := range m.TriggerDeliveries {
		if d.Atespace != ns {
			continue
		}
		if triggerID != "" && d.TriggerID != triggerID {
			continue
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
