package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const triggerCols = `id, atespace, name, kind, task_name, workspace_name, env_profile_ids_json, session_policy, fixed_session_id, cron_expr, timezone, prompt_template, secret, config_json, enabled, next_run_at, last_run_at, last_run_id, last_status, last_error, consecutive_failures, owner_id, owner_username, created_at, updated_at`

func scanTrigger(sc rowScanner) (domain.AgentTrigger, error) {
	var t domain.AgentTrigger
	var envRaw, cfgRaw []byte
	var nextAt, lastAt sql.NullTime
	err := sc.Scan(
		&t.ID, &t.Atespace, &t.Name, &t.Kind, &t.TaskName, &t.WorkspaceName, &envRaw,
		&t.SessionPolicy, &t.FixedSessionID, &t.CronExpr, &t.Timezone, &t.PromptTemplate,
		&t.Secret, &cfgRaw, &t.Enabled, &nextAt, &lastAt, &t.LastRunID, &t.LastStatus,
		&t.LastError, &t.ConsecutiveFailures, &t.OwnerID, &t.OwnerUsername, &t.CreatedAt, &t.UpdatedAt,
	)
	if err == nil {
		t.HasSecret = t.Secret != ""
		unmarshalSlice(envRaw, &t.EnvProfileIDs)
		unmarshalJSON(cfgRaw, &t.Config)
		if nextAt.Valid {
			v := nextAt.Time.UTC()
			t.NextRunAt = &v
		}
		if lastAt.Valid {
			v := lastAt.Time.UTC()
			t.LastRunAt = &v
		}
	}
	return t, err
}

func (s *Store) ListTriggers(ctx context.Context, atespace string) ([]domain.AgentTrigger, error) {
	return queryAll(ctx, s.db, `SELECT `+triggerCols+` FROM agent_triggers WHERE atespace=$1 ORDER BY updated_at DESC`, scanTrigger, defaultStr(atespace, "default"))
}

func (s *Store) GetTrigger(ctx context.Context, id string) (*domain.AgentTrigger, error) {
	return queryOne(ctx, s.db, `SELECT `+triggerCols+` FROM agent_triggers WHERE id=$1`, scanTrigger, id)
}

func (s *Store) UpsertTrigger(ctx context.Context, t domain.AgentTrigger) error {
	cfgBytes := []byte("{}")
	if len(t.Config) > 0 {
		if b, err := json.Marshal(t.Config); err == nil {
			cfgBytes = b
		}
	}
	return s.exec(ctx, `INSERT INTO agent_triggers (`+triggerCols+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,NOW(),NOW())
		ON CONFLICT (id) DO UPDATE SET
			name=EXCLUDED.name,
			kind=EXCLUDED.kind,
			task_name=EXCLUDED.task_name,
			workspace_name=EXCLUDED.workspace_name,
			env_profile_ids_json=EXCLUDED.env_profile_ids_json,
			session_policy=EXCLUDED.session_policy,
			fixed_session_id=EXCLUDED.fixed_session_id,
			cron_expr=EXCLUDED.cron_expr,
			timezone=EXCLUDED.timezone,
			prompt_template=EXCLUDED.prompt_template,
			secret=CASE WHEN EXCLUDED.secret<>'' THEN EXCLUDED.secret ELSE agent_triggers.secret END,
			config_json=EXCLUDED.config_json,
			enabled=EXCLUDED.enabled,
			next_run_at=EXCLUDED.next_run_at,
			updated_at=NOW()`,
		t.ID, defaultStr(t.Atespace, "default"), t.Name, t.Kind, t.TaskName, t.WorkspaceName,
		mustJSONSlice(t.EnvProfileIDs), defaultStr(t.SessionPolicy, domain.TriggerSessionPerRun),
		t.FixedSessionID, t.CronExpr, defaultStr(t.Timezone, "UTC"), t.PromptTemplate,
		t.Secret, cfgBytes, t.Enabled, t.NextRunAt, t.LastRunAt, t.LastRunID, t.LastStatus,
		t.LastError, t.ConsecutiveFailures, t.OwnerID, t.OwnerUsername,
	)
}

func (s *Store) DeleteTrigger(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM agent_triggers WHERE id=$1`, id)
}

// ClaimDueCronTriggers atomically claims due cron triggers across HA replicas using SKIP LOCKED,
// setting next_run_at to a temporary hold timestamp so concurrent replicas never double-fire.
func (s *Store) ClaimDueCronTriggers(ctx context.Context, now time.Time, holdUntil time.Time, limit int) ([]domain.AgentTrigger, error) {
	return queryAll(ctx, s.db, `WITH due AS (
			SELECT id FROM agent_triggers
			WHERE enabled=TRUE AND kind='cron' AND next_run_at IS NOT NULL AND next_run_at <= $1
			ORDER BY next_run_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE agent_triggers t
		SET next_run_at=$3, updated_at=NOW()
		FROM due
		WHERE t.id = due.id
		RETURNING t.id, t.atespace, t.name, t.kind, t.task_name, t.workspace_name, t.env_profile_ids_json, t.session_policy, t.fixed_session_id, t.cron_expr, t.timezone, t.prompt_template, t.secret, t.config_json, t.enabled, t.next_run_at, t.last_run_at, t.last_run_id, t.last_status, t.last_error, t.consecutive_failures, t.owner_id, t.owner_username, t.created_at, t.updated_at`,
		scanTrigger, now.UTC(), clampLimit(limit, 10, 50), holdUntil.UTC())
}

func (s *Store) UpdateTriggerRunState(ctx context.Context, id, runID, status, errMsg string, nextRun *time.Time, failed bool) error {
	return s.exec(ctx, `UPDATE agent_triggers
		SET last_run_at=NOW(),
			last_run_id=CASE WHEN $2<>'' THEN $2 ELSE last_run_id END,
			last_status=$3,
			last_error=$4,
			next_run_at=COALESCE($5, next_run_at),
			consecutive_failures=CASE WHEN $6 THEN consecutive_failures+1 ELSE 0 END,
			updated_at=NOW()
		WHERE id=$1`,
		id, runID, status, errMsg, nextRun, failed)
}

func (s *Store) CreateTriggerDelivery(ctx context.Context, d domain.TriggerDelivery) error {
	return s.exec(ctx, `INSERT INTO trigger_deliveries (id, trigger_id, atespace, kind, event_summary, session_id, run_id, status, error_message, duration_ms, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NOW())`,
		d.ID, d.TriggerID, defaultStr(d.Atespace, "default"), d.Kind, d.EventSummary, d.SessionID, d.RunID, d.Status, d.ErrorMessage, d.DurationMs)
}

func (s *Store) ListTriggerDeliveries(ctx context.Context, atespace, triggerID string, limit int) ([]domain.TriggerDelivery, error) {
	if triggerID != "" {
		return queryAll(ctx, s.db, `SELECT id, trigger_id, atespace, kind, event_summary, session_id, run_id, status, error_message, duration_ms, created_at
			FROM trigger_deliveries WHERE atespace=$1 AND trigger_id=$2 ORDER BY created_at DESC LIMIT $3`,
			scanTriggerDelivery, defaultStr(atespace, "default"), triggerID, clampLimit(limit, 50, 200))
	}
	return queryAll(ctx, s.db, `SELECT id, trigger_id, atespace, kind, event_summary, session_id, run_id, status, error_message, duration_ms, created_at
		FROM trigger_deliveries WHERE atespace=$1 ORDER BY created_at DESC LIMIT $2`,
		scanTriggerDelivery, defaultStr(atespace, "default"), clampLimit(limit, 50, 200))
}

func scanTriggerDelivery(sc rowScanner) (domain.TriggerDelivery, error) {
	var d domain.TriggerDelivery
	err := sc.Scan(&d.ID, &d.TriggerID, &d.Atespace, &d.Kind, &d.EventSummary, &d.SessionID, &d.RunID, &d.Status, &d.ErrorMessage, &d.DurationMs, &d.CreatedAt)
	return d, err
}
