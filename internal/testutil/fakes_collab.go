package testutil

import (
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (m *MemMeta) UpsertTeam(_ cx, t domain.AgentTeam) error { return gPut(&m.Mu, m.Teams, t.ID, t) }
func (m *MemMeta) DeleteTeam(_ cx, id string) (bool, error)  { return gDel(&m.Mu, m.Teams, id) }
func (m *MemMeta) ListTeams(cx) ([]domain.AgentTeam, error) {
	return gListSort(&m.Mu, m.Teams, nil, func(t domain.AgentTeam) string { return t.ID })
}
func (m *MemMeta) ListBoardMessages(_ cx, teamID string, limit int) ([]domain.TeamBoardMessage, error) {
	return gSliceGet(&m.Mu, m.Board, teamID, limit)
}
func (m *MemMeta) ListBoardMessagesBySession(_ cx, teamID, sessionID string, limit int) ([]domain.TeamBoardMessage, error) {
	all, _ := gSliceGet(&m.Mu, m.Board, teamID, 0)
	want := strings.TrimSpace(sessionID)
	if want == "" {
		want = "default"
	}
	var out []domain.TeamBoardMessage
	for _, msg := range all {
		if msg.Kind == "note" && msg.From == "system" {
			continue
		}
		got := strings.TrimSpace(msg.SessionID)
		if got == "" {
			got = "default"
		}
		if got == want {
			out = append(out, msg)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}
func (m *MemMeta) ListTeamSessions(_ cx, teamID string) ([]domain.TeamSessionSummary, error) {
	all, _ := gSliceGet(&m.Mu, m.Board, teamID, 0)
	type acc struct {
		s        domain.TeamSessionSummary
		lastKind string
	}
	bySID := map[string]*acc{}
	for _, msg := range all {
		if msg.Kind == "note" && msg.From == "system" {
			continue
		}
		sid := strings.TrimSpace(msg.SessionID)
		if sid == "" {
			sid = "default"
		}
		a, ok := bySID[sid]
		if !ok {
			a = &acc{s: domain.TeamSessionSummary{SessionID: sid, CreatedAt: msg.Timestamp, LastActivityAt: msg.Timestamp}}
			bySID[sid] = a
		}
		a.s.MessageCount++
		if msg.Kind == "goal" {
			a.s.RoundCount++
			if a.s.Title == "" {
				a.s.Title = msg.Content
			}
		}
		if msg.Timestamp.After(a.s.LastActivityAt) {
			a.s.LastActivityAt = msg.Timestamp
		}
		switch msg.Kind {
		case "goal", "delegate", "result", "summary", "error":
			a.lastKind = msg.Kind
		}
	}
	out := make([]domain.TeamSessionSummary, 0, len(bySID))
	for _, a := range bySID {
		switch a.lastKind {
		case "summary":
			a.s.Status = "completed"
		case "error":
			a.s.Status = "error"
		case "goal", "delegate", "result":
			if time.Since(a.s.LastActivityAt) <= 12*time.Minute {
				a.s.Status = "running"
			} else {
				a.s.Status = "completed"
			}
		default:
			a.s.Status = "completed"
		}
		out = append(out, a.s)
	}
	slices.SortFunc(out, func(a, b domain.TeamSessionSummary) int { return b.LastActivityAt.Compare(a.LastActivityAt) })
	return out, nil
}
func (m *MemMeta) AppendBoardMessage(_ cx, msg domain.TeamBoardMessage) error {
	return gSliceAdd(&m.Mu, m.Board, msg.TeamID, msg)
}
func (m *MemMeta) GetWebhook(_ cx, id string) (*domain.Webhook, error) {
	return gGet(&m.Mu, m.Webhooks, id)
}
func (m *MemMeta) UpsertWebhook(_ cx, w domain.Webhook) error {
	return gPut(&m.Mu, m.Webhooks, w.ID, w)
}
func (m *MemMeta) DeleteWebhook(_ cx, id string) (bool, error) { return gDel(&m.Mu, m.Webhooks, id) }
func (m *MemMeta) ListWebhooks(_ cx, tid string) ([]domain.Webhook, error) {
	return gList(&m.Mu, m.Webhooks, func(w domain.Webhook) bool { return tid == "" || w.TenantID == tid })
}
func (m *MemMeta) CreateWebhookDelivery(_ cx, d domain.WebhookDelivery) error {
	m.Mu.Lock()
	m.Deliveries = append(m.Deliveries, d)
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) ListWebhookDeliveries(_ cx, tid, runID string, limit int) ([]domain.WebhookDelivery, error) {
	return gFilter(&m.Mu, &m.Deliveries, func(d domain.WebhookDelivery) bool {
		return (tid == "" || d.TenantID == tid) && (runID == "" || d.RunID == runID)
	}, limit), nil
}
func (m *MemMeta) GetWebhookDelivery(_ cx, id string) (*domain.WebhookDelivery, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	for i := range m.Deliveries {
		if m.Deliveries[i].ID == id {
			d := m.Deliveries[i]
			return &d, nil
		}
	}
	return nil, nil
}
func (m *MemMeta) EnqueueWebhookOutbox(_ cx, item domain.WebhookOutboxItem) error {
	m.Mu.Lock()
	if m.Outbox == nil {
		m.Outbox = map[string]domain.WebhookOutboxItem{}
	}
	if item.Status == "" {
		item.Status = "pending"
	}
	if item.MaxAttempts <= 0 {
		item.MaxAttempts = 5
	}
	if item.NextAttemptAt.IsZero() {
		item.NextAttemptAt = time.Now().UTC()
	}
	item.CreatedAt = time.Now().UTC()
	item.UpdatedAt = item.CreatedAt
	m.Outbox[item.ID] = item
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) RecoverStaleWebhookOutbox(_ cx, staleBefore time.Time) (int64, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	var n int64
	for k, it := range m.Outbox {
		if it.Status == "processing" && it.UpdatedAt.Before(staleBefore) {
			it.Status = "pending"
			it.NextAttemptAt = time.Now().UTC()
			it.UpdatedAt = time.Now().UTC()
			m.Outbox[k] = it
			n++
		}
	}
	return n, nil
}
func (m *MemMeta) ClaimDueWebhookOutbox(_ cx, limit int) ([]domain.WebhookOutboxItem, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if limit <= 0 {
		limit = 20
	}
	now := time.Now().UTC()
	var claimed []domain.WebhookOutboxItem
	for k, it := range m.Outbox {
		if len(claimed) >= limit {
			break
		}
		if it.Status == "pending" && !it.NextAttemptAt.After(now) {
			it.Status = "processing"
			it.Attempts++
			it.UpdatedAt = now
			m.Outbox[k] = it
			claimed = append(claimed, it)
		}
	}
	return claimed, nil
}
func (m *MemMeta) CompleteWebhookOutbox(_ cx, id, status, lastErr string) error {
	m.Mu.Lock()
	if it, ok := m.Outbox[id]; ok {
		it.Status, it.LastError, it.UpdatedAt = status, lastErr, time.Now().UTC()
		m.Outbox[id] = it
	}
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) RescheduleWebhookOutbox(_ cx, id, lastErr string, nextAttempt time.Time) error {
	m.Mu.Lock()
	if it, ok := m.Outbox[id]; ok {
		it.Status, it.LastError, it.NextAttemptAt, it.UpdatedAt = "pending", lastErr, nextAttempt.UTC(), time.Now().UTC()
		m.Outbox[id] = it
	}
	m.Mu.Unlock()
	return nil
}
