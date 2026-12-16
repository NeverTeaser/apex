package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestQuotasAndRetentionIntegration(t *testing.T) {
	ctx, h, s := context.Background(), pgT{t}, isolatedStore(t)()

	q0, err := s.GetTenantQuota(ctx, "default")
	h.noErr(err)
	h.chk(q0 == nil, "expected nil before upsert")

	h.noErr(s.UpsertTenantQuota(ctx, domain.TenantQuota{
		TenantID: "default", RPMLimit: 120, MaxConcurrentRuns: 8, MaxRunningTasks: 4,
		DailyTokenLimit: 500000, DailyCostLimit: 12.5, MonthlyCostLimit: 200.0,
	}))
	q1, err := s.GetTenantQuota(ctx, "default")
	h.noErr(err)
	h.chk(q1 != nil && q1.RPMLimit == 120 && q1.MaxConcurrentRuns == 8 && q1.DailyCostLimit == 12.5, "got %+v", q1)

	now := time.Now().UTC()
	old := now.AddDate(0, 0, -15)
	h.noErr(
		s.CreateRun(ctx, domain.AgentRun{ID: "r-old", Atespace: "default", TaskName: "t1", Status: "completed", CreatedAt: old}),
		s.CreateRun(ctx, domain.AgentRun{ID: "r-old-live", Atespace: "default", TaskName: "t1", Status: "running", CreatedAt: old}),
		s.CreateRun(ctx, domain.AgentRun{ID: "r-now", Atespace: "default", TaskName: "t1", Status: "completed", CreatedAt: now}),
	)
	_, err = s.AppendRunEvent(ctx, "r-old", protocol.BridgeEvent{Type: protocol.EventDelta, Content: "old"})
	h.noErr(err)
	h.noErr(s.UpdateRunMetrics(ctx, "r-now", domain.RunFinishMetrics{InputTokens: 300, OutputTokens: 200, EstimatedCost: 1.25}))
	h.noErr(s.CreateWebhookDelivery(ctx, domain.WebhookDelivery{ID: "wd-old", TenantID: "default", Event: domain.WebhookEventCompleted, URL: "https://ex", Status: "succeeded", CreatedAt: old}))
	h.noErr(s.CreateWebhookDelivery(ctx, domain.WebhookDelivery{ID: "wd-now", TenantID: "default", Event: domain.WebhookEventCompleted, URL: "https://ex", Status: "succeeded", CreatedAt: now}))
	// Backdate r-old & wd-old timestamps explicitly (CreateWebhookDelivery uses NOW() if zero, we passed old).
	h.exec(s, `UPDATE agent_runs SET created_at=$1, status='completed' WHERE id='r-old'`, old)
	h.exec(s, `UPDATE agent_runs SET created_at=$1, status='running' WHERE id='r-old-live'`, old)
	h.exec(s, `UPDATE webhook_deliveries SET created_at=$1 WHERE id='wd-old'`, old)

	tokens, cost, err := s.GetTenantUsageSince(ctx, "default", now.Add(-time.Hour))
	h.noErr(err)
	h.chk(tokens == 500 && cost > 1.24 && cost < 1.26, "usage: tokens=%d cost=%f", tokens, cost)

	pruned, err := s.PruneExpiredData(ctx, now.AddDate(0, 0, -7), 100)
	h.noErr(err)
	h.chk(pruned.RunsDeleted == 1 && pruned.RunEventsDeleted == 1 && pruned.WebhookDeliveriesDeleted == 1, "pruned: %+v", pruned)

	rOld, err := s.GetRun(ctx, "r-old")
	h.noErr(err)
	h.chk(rOld == nil, "r-old should be deleted")
	rLive, err := s.GetRun(ctx, "r-old-live")
	h.noErr(err)
	h.chk(rLive != nil, "r-old-live must survive prune")
	rNow, err := s.GetRun(ctx, "r-now")
	h.noErr(err)
	h.chk(rNow != nil, "r-now must survive prune")
}
