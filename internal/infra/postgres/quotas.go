package postgres

import (
	"context"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (s *Store) GetTenantQuota(ctx context.Context, tenantID string) (*domain.TenantQuota, error) {
	return queryOne(ctx, s.db, `SELECT tenant_id, rpm_limit, max_concurrent_runs, max_running_tasks, daily_token_limit, daily_cost_limit, monthly_cost_limit, updated_at FROM tenant_quotas WHERE tenant_id=$1`,
		func(sc rowScanner) (domain.TenantQuota, error) {
			var q domain.TenantQuota
			err := sc.Scan(&q.TenantID, &q.RPMLimit, &q.MaxConcurrentRuns, &q.MaxRunningTasks, &q.DailyTokenLimit, &q.DailyCostLimit, &q.MonthlyCostLimit, &q.UpdatedAt)
			return q, err
		}, tenantID)
}

func (s *Store) UpsertTenantQuota(ctx context.Context, q domain.TenantQuota) error {
	now := time.Now().UTC()
	return s.exec(ctx, `INSERT INTO tenant_quotas (tenant_id, rpm_limit, max_concurrent_runs, max_running_tasks, daily_token_limit, daily_cost_limit, monthly_cost_limit, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (tenant_id) DO UPDATE SET
			rpm_limit=EXCLUDED.rpm_limit,
			max_concurrent_runs=EXCLUDED.max_concurrent_runs,
			max_running_tasks=EXCLUDED.max_running_tasks,
			daily_token_limit=EXCLUDED.daily_token_limit,
			daily_cost_limit=EXCLUDED.daily_cost_limit,
			monthly_cost_limit=EXCLUDED.monthly_cost_limit,
			updated_at=EXCLUDED.updated_at`,
		q.TenantID, q.RPMLimit, q.MaxConcurrentRuns, q.MaxRunningTasks, q.DailyTokenLimit, q.DailyCostLimit, q.MonthlyCostLimit, now)
}

func (s *Store) GetTenantUsageSince(ctx context.Context, tenantID string, since time.Time) (tokens int64, cost float64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(input_tokens + output_tokens), 0), COALESCE(SUM(estimated_cost), 0)
		FROM agent_runs
		WHERE atespace=$1 AND created_at >= $2`, tenantID, since.UTC()).Scan(&tokens, &cost)
	return tokens, cost, err
}

func (s *Store) PruneExpiredData(ctx context.Context, cutoff time.Time, batchSize int) (domain.RetentionPruneResult, error) {
	if batchSize <= 0 {
		batchSize = 500
	}
	cut := cutoff.UTC()
	var res domain.RetentionPruneResult

	if err := s.db.QueryRowContext(ctx, `WITH expired AS (
			SELECT id FROM agent_runs WHERE status <> 'running' AND created_at < $1 ORDER BY created_at ASC LIMIT $2
		), del_ev AS (
			DELETE FROM run_events WHERE run_id IN (SELECT id FROM expired) RETURNING 1
		), del_runs AS (
			DELETE FROM agent_runs WHERE id IN (SELECT id FROM expired) RETURNING 1
		)
		SELECT (SELECT COUNT(*) FROM del_ev), (SELECT COUNT(*) FROM del_runs)`, cut, batchSize).
		Scan(&res.RunEventsDeleted, &res.RunsDeleted); err != nil {
		return res, err
	}

	if r, err := s.db.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE id IN (
		SELECT id FROM webhook_deliveries WHERE created_at < $1 ORDER BY created_at ASC LIMIT $2
	)`, cut, batchSize); err != nil {
		return res, err
	} else if n, _ := r.RowsAffected(); n > 0 {
		res.WebhookDeliveriesDeleted = n
	}

	if r, err := s.db.ExecContext(ctx, `DELETE FROM lifecycle_events WHERE id IN (
		SELECT id FROM lifecycle_events
		WHERE (kind = 'agent_start' AND finished_at IS NOT NULL AND started_at < $1)
		   OR (kind = 'session_create' AND retired_at IS NOT NULL AND retired_at < $1)
		ORDER BY id ASC LIMIT $2
	)`, cut, batchSize); err != nil {
		return res, err
	} else if n, _ := r.RowsAffected(); n > 0 {
		res.LifecycleEventsDeleted = n
	}

	if r, err := s.db.ExecContext(ctx, `DELETE FROM audit_logs WHERE id IN (
		SELECT id FROM audit_logs WHERE created_at < $1 ORDER BY created_at ASC LIMIT $2
	)`, cut, batchSize); err == nil {
		if n, _ := r.RowsAffected(); n > 0 {
			res.AuditLogsDeleted = n
		}
	}

	if r, err := s.db.ExecContext(ctx, `DELETE FROM webhook_outbox WHERE id IN (
		SELECT id FROM webhook_outbox WHERE status IN ('succeeded','failed') AND updated_at < $1 ORDER BY updated_at ASC LIMIT $2
	)`, cut, batchSize); err == nil {
		if n, _ := r.RowsAffected(); n > 0 {
			res.WebhookOutboxDeleted = n
		}
	}

	return res, nil
}
