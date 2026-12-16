package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestDurableWebhookOutboxRetryAndReplay(t *testing.T) {
	meta := testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	svc.webhookBackoffs = []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			http.Error(w, "upstream busy", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("accepted"))
	}))
	defer srv.Close()

	sec := "hook-secret"
	wh, err := svc.UpsertWebhook(adminCtx, "default", domain.UpsertWebhookRequest{
		Name: "Outbox Hook", TaskName: "*", URL: srv.URL, Secret: &sec, Events: []string{domain.WebhookEventCompleted},
	})
	if err != nil {
		t.Fatalf("UpsertWebhook: %v", err)
	}

	workerCtx, cancelWorker := context.WithCancel(context.Background())
	defer cancelWorker()
	go svc.StartWebhookWorker(workerCtx)
	for dl := time.Now().Add(time.Second); !svc.outboxWorkerRunning.Load() && time.Now().Before(dl); time.Sleep(2 * time.Millisecond) {
	}

	now := time.Now().UTC()
	svc.DispatchRunCallbacks(&domain.AgentRun{
		ID: "run-obx-1", Atespace: "default", TaskName: "agent-a", Status: "completed",
		Content: "hello outbox", CreatedAt: now, FinishedAt: &now,
	})

	// Wait for retry to succeed.
	var delivered []domain.WebhookDelivery
	for dl := time.Now().Add(5 * time.Second); time.Now().Before(dl); time.Sleep(10 * time.Millisecond) {
		delivered, _ = meta.ListWebhookDeliveries(adminCtx, "default", "run-obx-1", 10)
		if len(delivered) > 0 {
			break
		}
		// Trigger worker poll promptly for rescheduled item.
		svc.wakeWebhookOutbox()
	}
	if len(delivered) != 1 || delivered[0].Status != "succeeded" || delivered[0].Attempts < 2 || hits.Load() < 2 {
		t.Fatalf("expected outbox retry delivery to succeed on attempt 2, got dlvs=%+v hits=%d", delivered, hits.Load())
	}
	if len(delivered[0].Payload) == 0 {
		t.Fatalf("expected persisted delivery payload for replay")
	}

	// Replay the delivery and verify audit log recorded.
	replayed, err := svc.ReplayWebhookDelivery(adminCtx, delivered[0].ID)
	if err != nil || replayed.Status != "succeeded" || replayed.WebhookID != wh.ID {
		t.Fatalf("ReplayWebhookDelivery failed: %+v err=%v", replayed, err)
	}

	logs, err := svc.ListAuditLogs(adminCtx, domain.AuditLogFilter{Action: "webhook.replay"})
	if err != nil || len(logs) != 1 || logs[0].ResourceID != delivered[0].ID {
		t.Fatalf("expected webhook.replay audit log, got %+v err=%v", logs, err)
	}
}

func TestAuditLogRecordingAndRBAC(t *testing.T) {
	meta := testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithClientIP(domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		User: domain.User{ID: "u1", Username: "admin", Role: "admin"}, AuthType: "session",
	}), "203.0.113.10")
	devCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		User: domain.User{ID: "u2", Username: "dev", Role: "member"}, AuthType: "session",
	})
	_ = meta.UpsertTenantMember(adminCtx, "default", "u2", "developer")

	if _, err := svc.UpsertTenantQuota(adminCtx, "default", domain.TenantQuota{RPMLimit: 60}); err != nil {
		t.Fatalf("UpsertTenantQuota: %v", err)
	}

	// Developer cannot read audit logs.
	if _, err := svc.ListAuditLogs(devCtx, domain.AuditLogFilter{TenantID: "default"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for developer listing audit logs, got %v", err)
	}

	// Admin reads recorded audit entry with client IP.
	logs, err := svc.ListAuditLogs(adminCtx, domain.AuditLogFilter{TenantID: "default", Action: "tenant.quota.upsert"})
	if err != nil || len(logs) != 1 {
		t.Fatalf("expected 1 quota audit log, got %+v err=%v", logs, err)
	}
	if logs[0].ActorUsername != "admin" || logs[0].ClientIP != "203.0.113.10" {
		t.Fatalf("unexpected audit metadata: %+v", logs[0])
	}
}
