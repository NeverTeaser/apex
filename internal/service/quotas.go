package service

import (
	"context"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

type (
	quotaStore interface {
		GetTenantQuota(ctx context.Context, tenantID string) (*domain.TenantQuota, error)
		UpsertTenantQuota(ctx context.Context, q domain.TenantQuota) error
		GetTenantUsageSince(ctx context.Context, tenantID string, since time.Time) (tokens int64, cost float64, err error)
	}
	retentionStore interface {
		PruneExpiredData(ctx context.Context, cutoff time.Time, batchSize int) (domain.RetentionPruneResult, error)
	}
	rpmBucket struct {
		windowStart int64 // unix minute (unix / 60)
		currCount   int
		prevCount   int
	}
	slidingWindowLimiter struct {
		mu      sync.Mutex
		buckets map[string]*rpmBucket
		nowFn   func() time.Time
	}
)

func newSlidingWindowLimiter() *slidingWindowLimiter {
	return &slidingWindowLimiter{buckets: map[string]*rpmBucket{}, nowFn: time.Now}
}

// Allow checks and consumes 1 request from the per-minute sliding window.
// Returns (allowed, remaining, retryAfterSeconds).
func (l *slidingWindowLimiter) Allow(key string, limit int) (bool, int, int) {
	if l == nil || limit <= 0 {
		return true, 0, 0
	}
	now := l.nowFn()
	nowSec := now.Unix()
	curMin := nowSec / 60
	elapsed := float64(nowSec%60) / 60.0

	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) > 4096 {
		for k, b := range l.buckets {
			if curMin-b.windowStart > 2 {
				delete(l.buckets, k)
			}
		}
	}
	b := l.buckets[key]
	if b == nil {
		b = &rpmBucket{windowStart: curMin}
		l.buckets[key] = b
	} else if b.windowStart < curMin {
		if curMin-b.windowStart == 1 {
			b.prevCount = b.currCount
		} else {
			b.prevCount = 0
		}
		b.currCount = 0
		b.windowStart = curMin
	}
	weighted := float64(b.currCount) + float64(b.prevCount)*(1.0-elapsed)
	if weighted >= float64(limit) {
		retryAfter := max(1, 60-int(nowSec%60))
		return false, 0, retryAfter
	}
	b.currCount++
	rem := max(0, limit-int(math.Ceil(weighted+1.0)))
	return true, rem, 0
}

func (s *HubService) goBackground(fn func()) {
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		fn()
	}()
}

func (s *HubService) shutdownContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	if s.shutdownCh == nil {
		return ctx, cancel
	}
	go func() {
		select {
		case <-s.shutdownCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// Shutdown closes active bridge tunnels, signals background watchers, and drains tracked goroutines until ctx expires.
func (s *HubService) Shutdown(ctx context.Context) error {
	s.shutdownOnce.Do(func() {
		if s.shutdownCh != nil {
			close(s.shutdownCh)
		}
	})
	if s.hub != nil {
		s.hub.CloseAllBridges()
	}
	done := make(chan struct{})
	go func() {
		s.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *HubService) loadTenantQuota(ctx context.Context, tenantID string) domain.TenantQuota {
	ns := s.normalizeAtespace(tenantID)
	if q, ok := s.quotaCache.Get(ns); ok {
		return q
	}
	q := domain.TenantQuota{TenantID: ns, RPMLimit: s.cfg.DefaultTenantRPM}
	if qs, ok := s.meta.(quotaStore); ok {
		if rec, err := qs.GetTenantQuota(ctx, ns); err == nil && rec != nil {
			q = *rec
			if q.RPMLimit <= 0 && s.cfg.DefaultTenantRPM > 0 {
				q.RPMLimit = s.cfg.DefaultTenantRPM
			}
		}
	}
	s.quotaCache.Set(ns, q, 5*time.Second)
	return q
}

func (s *HubService) GetTenantQuota(ctx context.Context, tenantID string) (domain.TenantQuotaStatus, error) {
	return withTenant(ctx, s, tenantID, "caller", false, func(ns string) (domain.TenantQuotaStatus, error) {
		q := s.loadTenantQuota(ctx, ns)
		usage := domain.TenantUsageSummary{
			TenantID:     ns,
			ActiveRuns:   s.hub.ActiveRunsForTenant(ns),
			RunningTasks: s.hub.OnlineBridgesForTenant(ns),
		}
		if qs, ok := s.meta.(quotaStore); ok {
			now := time.Now().UTC()
			dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
			monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
			if dt, dc, err := qs.GetTenantUsageSince(ctx, ns, dayStart); err == nil {
				usage.DailyTokens, usage.DailyCost = dt, dc
			}
			if mt, mc, err := qs.GetTenantUsageSince(ctx, ns, monthStart); err == nil {
				usage.MonthlyTokens, usage.MonthlyCost = mt, mc
			}
		}
		return domain.TenantQuotaStatus{Quota: q, Usage: usage}, nil
	})
}

func (s *HubService) UpsertTenantQuota(ctx context.Context, tenantID string, req domain.TenantQuota) (domain.TenantQuota, error) {
	if err := firstErr(
		s.requireMeta("PostgreSQL 未启用，无法保存租户配额"),
		invalidIf(req.RPMLimit < 0 || req.MaxConcurrentRuns < 0 || req.MaxRunningTasks < 0 || req.DailyTokenLimit < 0 || req.DailyCostLimit < 0 || req.MonthlyCostLimit < 0, "配额数值不能为负数"),
	); err != nil {
		return domain.TenantQuota{}, err
	}
	qs, ok := s.meta.(quotaStore)
	if !ok {
		return domain.TenantQuota{}, errUnavail("当前存储不支持租户配额")
	}
	return withTenant(ctx, s, tenantID, "admin", false, func(ns string) (domain.TenantQuota, error) {
		req.TenantID = ns
		req.UpdatedAt = time.Now().UTC()
		if err := qs.UpsertTenantQuota(ctx, req); err != nil {
			return domain.TenantQuota{}, errUp(err)
		}
		s.quotaCache.Delete(ns)
		s.RecordAudit(ctx, ns, "tenant.quota.upsert", "tenant_quota", ns, "ok", map[string]any{"rpm_limit": req.RPMLimit, "max_concurrent_runs": req.MaxConcurrentRuns, "daily_cost_limit": req.DailyCostLimit})
		return req, nil
	})
}

// CheckRateLimit enforces the per-minute request quota for the caller's tenant.
func (s *HubService) CheckRateLimit(ctx context.Context, tenantID string) (limit, remaining, retryAfter int, err error) {
	ns := s.activeTenantOf(ctx, tenantID)
	q := s.loadTenantQuota(ctx, ns)
	if q.RPMLimit <= 0 {
		return 0, 0, 0, nil
	}
	allowed, rem, retry := s.limiter.Allow("tenant:"+strings.ToLower(ns), q.RPMLimit)
	if !allowed {
		s.metrics.IncRateLimited()
		return q.RPMLimit, 0, retry, errWrap(domain.ErrRateLimited, "租户 %q 已超出每分钟请求速率限制 (%d RPM)，请 %d 秒后重试", ns, q.RPMLimit, retry)
	}
	return q.RPMLimit, rem, 0, nil
}

// CheckRunQuota enforces concurrent run and daily/monthly token & cost circuit breakers.
func (s *HubService) CheckRunQuota(ctx context.Context, tenantID string) error {
	ns := s.normalizeAtespace(tenantID)
	q := s.loadTenantQuota(ctx, ns)
	if q.MaxConcurrentRuns <= 0 && q.DailyTokenLimit <= 0 && q.DailyCostLimit <= 0 && q.MonthlyCostLimit <= 0 {
		return nil
	}
	if q.MaxConcurrentRuns > 0 {
		if active := s.hub.ActiveRunsForTenant(ns); active >= q.MaxConcurrentRuns {
			s.metrics.IncQuotaRejected()
			return errWrap(domain.ErrQuotaExceeded, "租户 %q 并发运行数已达上限 (%d/%d)", ns, active, q.MaxConcurrentRuns)
		}
	}
	qs, ok := s.meta.(quotaStore)
	if !ok {
		return nil
	}
	now := time.Now().UTC()
	if q.DailyTokenLimit > 0 || q.DailyCostLimit > 0 {
		dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		tokens, cost, err := qs.GetTenantUsageSince(ctx, ns, dayStart)
		if err != nil {
			s.warnErr("query daily tenant usage failed", err, "tenant", ns)
		} else {
			if q.DailyTokenLimit > 0 && tokens >= q.DailyTokenLimit {
				s.metrics.IncQuotaRejected()
				return errWrap(domain.ErrQuotaExceeded, "租户 %q 今日 Token 配额已用尽 (%d/%d)", ns, tokens, q.DailyTokenLimit)
			}
			if q.DailyCostLimit > 0 && cost >= q.DailyCostLimit {
				s.metrics.IncQuotaRejected()
				return errWrap(domain.ErrQuotaExceeded, "租户 %q 今日费用预算已触发熔断 (%.4f/%.4f)", ns, cost, q.DailyCostLimit)
			}
		}
	}
	if q.MonthlyCostLimit > 0 {
		monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		_, cost, err := qs.GetTenantUsageSince(ctx, ns, monthStart)
		if err != nil {
			s.warnErr("query monthly tenant usage failed", err, "tenant", ns)
		} else if cost >= q.MonthlyCostLimit {
			s.metrics.IncQuotaRejected()
			return errWrap(domain.ErrQuotaExceeded, "租户 %q 本月费用预算已触发熔断 (%.4f/%.4f)", ns, cost, q.MonthlyCostLimit)
		}
	}
	return nil
}

// CheckTaskQuota enforces the maximum number of concurrently running sandbox instances for a tenant.
func (s *HubService) CheckTaskQuota(ctx context.Context, tenantID string) error {
	ns := s.normalizeAtespace(tenantID)
	q := s.loadTenantQuota(ctx, ns)
	if q.MaxRunningTasks <= 0 {
		return nil
	}
	if running := s.hub.OnlineBridgesForTenant(ns); running >= q.MaxRunningTasks {
		s.metrics.IncQuotaRejected()
		return errWrap(domain.ErrQuotaExceeded, "租户 %q 在线沙箱实例数已达上限 (%d/%d)", ns, running, q.MaxRunningTasks)
	}
	return nil
}

// PruneExpiredDataOnce deletes expired historical runs/events/deliveries/lifecycle rows older than DATA_RETENTION_DAYS.
func (s *HubService) PruneExpiredDataOnce(ctx context.Context) (domain.RetentionPruneResult, error) {
	if s.cfg.DataRetentionDays <= 0 {
		return domain.RetentionPruneResult{}, nil
	}
	rs, ok := s.meta.(retentionStore)
	if !ok {
		return domain.RetentionPruneResult{}, nil
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -s.cfg.DataRetentionDays)
	const batchSize = 500
	var total domain.RetentionPruneResult
	for range 20 {
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		res, err := rs.PruneExpiredData(ctx, cutoff, batchSize)
		if err != nil {
			return total, err
		}
		total.RunEventsDeleted += res.RunEventsDeleted
		total.RunsDeleted += res.RunsDeleted
		total.WebhookDeliveriesDeleted += res.WebhookDeliveriesDeleted
		total.LifecycleEventsDeleted += res.LifecycleEventsDeleted
		if res.RunsDeleted < batchSize && res.WebhookDeliveriesDeleted < batchSize && res.LifecycleEventsDeleted < batchSize {
			break
		}
	}
	if total.RunsDeleted > 0 || total.WebhookDeliveriesDeleted > 0 || total.LifecycleEventsDeleted > 0 {
		s.log.Info("pruned expired retention data",
			"retention_days", s.cfg.DataRetentionDays,
			"runs_deleted", total.RunsDeleted,
			"run_events_deleted", total.RunEventsDeleted,
			"webhook_deliveries_deleted", total.WebhookDeliveriesDeleted,
			"lifecycle_events_deleted", total.LifecycleEventsDeleted,
		)
	}
	return total, nil
}

// StartRetentionPruner periodically prunes old rows when DATA_RETENTION_DAYS > 0.
func (s *HubService) StartRetentionPruner(ctx context.Context) {
	if s.cfg.DataRetentionDays <= 0 {
		return
	}
	if _, ok := s.meta.(retentionStore); !ok {
		return
	}
	run := func() {
		withTimeout(ctx, 30*time.Second, func(pctx context.Context) {
			if _, err := s.PruneExpiredDataOnce(pctx); err != nil && ctx.Err() == nil {
				s.log.Warn("data retention prune failed", "error", err)
			}
		})
	}
	initTimer := time.NewTimer(time.Minute)
	defer initTimer.Stop()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-initTimer.C:
			run()
		case <-ticker.C:
			run()
		}
	}
}
