package postgres

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestAuditLogsAndWebhookOutboxIntegration(t *testing.T) {
	ctx, h, s := context.Background(), pgT{t}, isolatedStore(t)()

	// Audit log persistence & filtering.
	h.noErr(
		s.CreateAuditLog(ctx, domain.AuditLog{ID: "aud-1", TenantID: "default", ActorUserID: "u1", ActorUsername: "alice", AuthType: "session", Action: "api_key.create", ResourceType: "api_key", ResourceID: "key-1", Status: "ok", Detail: map[string]any{"scopes": []string{"*"}}, ClientIP: "10.0.0.1"}),
		s.CreateAuditLog(ctx, domain.AuditLog{ID: "aud-2", TenantID: "team-b", ActorUserID: "u2", ActorUsername: "bob", AuthType: "api_key", Action: "webhook.delete", ResourceType: "webhook", ResourceID: "wh-1", Status: "ok", ClientIP: "10.0.0.2"}),
	)
	allLogs, err := s.ListAuditLogs(ctx, domain.AuditLogFilter{Limit: 10})
	h.noErr(err)
	h.chk(len(allLogs) == 2, "expected 2 audit logs, got %d", len(allLogs))

	filtered, err := s.ListAuditLogs(ctx, domain.AuditLogFilter{TenantID: "default", Action: "api_key.create", Actor: "alice"})
	h.noErr(err)
	h.chk(len(filtered) == 1 && filtered[0].ID == "aud-1" && filtered[0].ClientIP == "10.0.0.1", "unexpected filtered: %+v", filtered)

	// Webhook delivery payload roundtrip + GetWebhookDelivery.
	rawPayload := json.RawMessage(`{"event":"run.completed","run_id":"r1"}`)
	h.noErr(s.CreateWebhookDelivery(ctx, domain.WebhookDelivery{
		ID: "dlv-pg-1", TenantID: "default", WebhookID: "wh-1", RunID: "r1", TaskName: "t1",
		Event: domain.WebhookEventCompleted, URL: "https://example.com/hook", Status: "failed",
		HTTPStatus: 500, Attempts: 3, Payload: rawPayload,
	}))
	gotDlv, err := s.GetWebhookDelivery(ctx, "dlv-pg-1")
	h.noErr(err)
	h.chk(gotDlv != nil && len(gotDlv.Payload) > 0 && gotDlv.HTTPStatus == 500, "gotDlv: %+v", gotDlv)

	// Outbox enqueue + concurrent SKIP LOCKED claiming.
	for _, id := range []string{"obx-1", "obx-2", "obx-3"} {
		h.noErr(s.EnqueueWebhookOutbox(ctx, domain.WebhookOutboxItem{
			ID: id, TenantID: "default", Event: domain.WebhookEventCompleted, URL: "https://example.com",
			Payload: rawPayload, MaxAttempts: 3, NextAttemptAt: time.Now().UTC().Add(-time.Second),
		}))
	}
	var mu sync.Mutex
	claimedIDs := map[string]int{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			items, cerr := s.ClaimDueWebhookOutbox(ctx, 2)
			h.noErr(cerr)
			mu.Lock()
			for _, it := range items {
				claimedIDs[it.ID]++
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	h.chk(len(claimedIDs) == 3, "expected all 3 outbox jobs claimed, got %v", claimedIDs)
	for id, cnt := range claimedIDs {
		h.chk(cnt == 1, "outbox job %s claimed %d times (SKIP LOCKED violated)", id, cnt)
	}

	// Reschedule & recover stale processing job.
	h.noErr(s.CompleteWebhookOutbox(ctx, "obx-1", "succeeded", ""))
	h.noErr(s.RescheduleWebhookOutbox(ctx, "obx-2", "HTTP 503", time.Now().UTC().Add(-time.Second)))
	h.exec(s, `UPDATE webhook_outbox SET updated_at=NOW()-interval '5 minutes' WHERE id='obx-3'`)
	recN, err := s.RecoverStaleWebhookOutbox(ctx, time.Now().UTC().Add(-time.Minute))
	h.noErr(err)
	h.chk(recN == 1, "expected 1 stale outbox recovered, got %d", recN)

	reclaimed, err := s.ClaimDueWebhookOutbox(ctx, 10)
	h.noErr(err)
	h.chk(len(reclaimed) == 2, "expected obx-2 & obx-3 reclaimed, got %d", len(reclaimed))
}
