package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestSlidingWindowLimiterAndRateLimit(t *testing.T) {
	now := time.Unix(1_700_000_040, 0) // exact minute boundary (% 60 == 0)
	lim := newSlidingWindowLimiter()
	lim.nowFn = func() time.Time { return now }

	for i := range 3 {
		ok, rem, retry := lim.Allow("tenant:default", 3)
		if !ok || retry != 0 {
			t.Fatalf("req %d expected allowed, got ok=%v rem=%d retry=%d", i, ok, rem, retry)
		}
	}
	if ok, _, retry := lim.Allow("tenant:default", 3); ok || retry <= 0 {
		t.Fatalf("4th req should be rate-limited, got ok=%v retry=%d", ok, retry)
	}

	// Advance 60s -> previous window has 3, at t=0 of new minute weighted=3 -> still blocked until time advances
	now = now.Add(60 * time.Second)
	if ok, _, _ := lim.Allow("tenant:default", 3); ok {
		t.Fatalf("at exact minute boundary sliding window should still throttle burst")
	}
	// Advance another 30s -> previous weight = 3*0.5 = 1.5 < 3 -> allowed!
	now = now.Add(30 * time.Second)
	if ok, _, _ := lim.Allow("tenant:default", 3); !ok {
		t.Fatalf("halfway through next minute should allow request")
	}
}

func TestTenantQuotasAndCircuitBreakers(t *testing.T) {
	ax := testutil.NewMemAX()
	meta := testutil.NewMemMeta()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, hub, nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})
	devCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u2", Username: "dev", Role: "member"}})
	_ = meta.UpsertTenantMember(adminCtx, "default", "u2", "developer")
	if _, err := svc.UpsertTenantQuota(devCtx, "default", domain.TenantQuota{RPMLimit: 10}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("developer must be forbidden from updating tenant quota, got %v", err)
	}

	_, err := svc.UpsertTenantQuota(adminCtx, "default", domain.TenantQuota{
		RPMLimit:          2,
		MaxConcurrentRuns: 1,
		MaxRunningTasks:   1,
		DailyTokenLimit:   1000,
		DailyCostLimit:    1.0,
		MonthlyCostLimit:  5.0,
	})
	if err != nil {
		t.Fatalf("UpsertTenantQuota: %v", err)
	}

	// Rate limit check (2 RPM).
	if _, _, _, err := svc.CheckRateLimit(adminCtx, "default"); err != nil {
		t.Fatalf("rl 1: %v", err)
	}
	if _, _, _, err := svc.CheckRateLimit(adminCtx, "default"); err != nil {
		t.Fatalf("rl 2: %v", err)
	}
	if _, _, retry, err := svc.CheckRateLimit(adminCtx, "default"); !errors.Is(err, domain.ErrRateLimited) || retry <= 0 {
		t.Fatalf("rl 3 expected ErrRateLimited, got err=%v retry=%d", err, retry)
	}

	// MaxRunningTasks check.
	sess, unreg := hub.RegisterBridge("default", "task-1", "builtin-react")
	defer unreg()
	go func() {
		for range sess.Downlink {
		}
	}()
	if err := svc.CheckTaskQuota(adminCtx, "default"); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded for MaxRunningTasks, got %v", err)
	}

	// MaxConcurrentRuns check.
	if err := hub.DispatchAsync("default", "task-1", protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: "r-live"}); err != nil {
		t.Fatalf("DispatchAsync: %v", err)
	}
	if err := svc.CheckRunQuota(adminCtx, "default"); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded for MaxConcurrentRuns, got %v", err)
	}
	hub.MarkRunTerminal("r-live", "completed")

	// DailyTokenLimit circuit breaker.
	_ = meta.CreateRun(adminCtx, domain.AgentRun{
		ID: "r-tok", Atespace: "default", TaskName: "task-1", Status: "completed",
		InputTokens: 600, OutputTokens: 500, EstimatedCost: 0.2, CreatedAt: time.Now().UTC(),
	})
	if err := svc.CheckRunQuota(adminCtx, "default"); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded for DailyTokenLimit, got %v", err)
	}

	// Raise token limit, trip DailyCostLimit.
	_, _ = svc.UpsertTenantQuota(adminCtx, "default", domain.TenantQuota{DailyTokenLimit: 100000, DailyCostLimit: 0.5, MonthlyCostLimit: 5.0})
	_ = meta.CreateRun(adminCtx, domain.AgentRun{
		ID: "r-cost", Atespace: "default", TaskName: "task-1", Status: "completed",
		EstimatedCost: 0.4, CreatedAt: time.Now().UTC(),
	})
	if err := svc.CheckRunQuota(adminCtx, "default"); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded for DailyCostLimit, got %v", err)
	}

	status, err := svc.GetTenantQuota(adminCtx, "default")
	if err != nil {
		t.Fatalf("GetTenantQuota: %v", err)
	}
	if status.Usage.DailyTokens != 1100 || status.Usage.RunningTasks != 1 {
		t.Fatalf("unexpected usage summary: %+v", status.Usage)
	}
}

func TestRetentionPrunerAndGracefulShutdown(t *testing.T) {
	meta := testutil.NewMemMeta()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default", DataRetentionDays: 7}, testutil.NewMemAX(), nil, nil, hub, nil, "").WithMetadataStore(meta)
	ctx := context.Background()

	oldTime := time.Now().UTC().AddDate(0, 0, -10)
	_ = meta.CreateRun(ctx, domain.AgentRun{ID: "old-done", Atespace: "default", TaskName: "t1", Status: "completed", CreatedAt: oldTime})
	_, _ = meta.AppendRunEvent(ctx, "old-done", protocol.BridgeEvent{Type: protocol.EventDelta, Content: "hi"})
	_ = meta.CreateRun(ctx, domain.AgentRun{ID: "old-running", Atespace: "default", TaskName: "t1", Status: "running", CreatedAt: oldTime})
	_ = meta.CreateRun(ctx, domain.AgentRun{ID: "fresh-done", Atespace: "default", TaskName: "t1", Status: "completed", CreatedAt: time.Now().UTC()})
	_ = meta.CreateWebhookDelivery(ctx, domain.WebhookDelivery{ID: "d-old", TenantID: "default", CreatedAt: oldTime})
	_ = meta.CreateWebhookDelivery(ctx, domain.WebhookDelivery{ID: "d-new", TenantID: "default", CreatedAt: time.Now().UTC()})

	res, err := svc.PruneExpiredDataOnce(ctx)
	if err != nil {
		t.Fatalf("PruneExpiredDataOnce: %v", err)
	}
	if res.RunsDeleted != 1 || res.RunEventsDeleted != 1 || res.WebhookDeliveriesDeleted != 1 {
		t.Fatalf("unexpected prune result: %+v", res)
	}
	if r, _ := meta.GetRun(ctx, "old-running"); r == nil {
		t.Fatalf("running run should never be pruned")
	}
	if r, _ := meta.GetRun(ctx, "fresh-done"); r == nil {
		t.Fatalf("fresh run should never be pruned")
	}

	// Graceful shutdown drains bgWG and closes bridges.
	sess, _ := hub.RegisterBridge("default", "t1", "builtin-react")
	var finished atomic.Bool
	svc.goBackground(func() {
		time.Sleep(40 * time.Millisecond)
		finished.Store(true)
	})
	shutCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := svc.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if !finished.Load() {
		t.Fatalf("expected Shutdown to wait for tracked background goroutine")
	}
	select {
	case <-sess.Done:
	default:
		t.Fatalf("expected Shutdown to close active bridge sessions")
	}
}
