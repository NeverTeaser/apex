package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (s *Store) CreateAuditLog(ctx context.Context, entry domain.AuditLog) error {
	detailRaw := []byte("{}")
	if len(entry.Detail) > 0 {
		if b, err := json.Marshal(entry.Detail); err == nil {
			detailRaw = b
		}
	}
	return s.exec(ctx, `INSERT INTO audit_logs (id, tenant_id, actor_user_id, actor_username, auth_type, key_id, action, resource_type, resource_id, status, detail_json, client_ip, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		entry.ID, entry.TenantID, entry.ActorUserID, entry.ActorUsername, entry.AuthType, entry.KeyID,
		entry.Action, entry.ResourceType, entry.ResourceID, defaultStr(entry.Status, "ok"),
		detailRaw, entry.ClientIP, utcOrNow(entry.CreatedAt))
}

func (s *Store) ListAuditLogs(ctx context.Context, f domain.AuditLogFilter) ([]domain.AuditLog, error) {
	var w whereBuilder
	w.addTrim("tenant_id = $?", f.TenantID)
	w.addTrim("action = $?", f.Action)
	w.addTrim("resource_type = $?", f.ResourceType)
	w.addTrim("(actor_username = $? OR actor_user_id = $?)", f.Actor)
	limit := clampLimit(f.Limit, 50, 200)
	offset := max(0, f.Offset)
	q := fmt.Sprintf(`SELECT id, tenant_id, actor_user_id, actor_username, auth_type, key_id, action, resource_type, resource_id, status, detail_json, client_ip, created_at
		FROM audit_logs %s ORDER BY created_at DESC LIMIT $%d OFFSET $%d`, w.sql(), len(w.args)+1, len(w.args)+2)
	args := append(w.args, limit, offset)
	return queryAll(ctx, s.db, q, func(sc rowScanner) (domain.AuditLog, error) {
		var a domain.AuditLog
		var detailRaw []byte
		err := sc.Scan(&a.ID, &a.TenantID, &a.ActorUserID, &a.ActorUsername, &a.AuthType, &a.KeyID,
			&a.Action, &a.ResourceType, &a.ResourceID, &a.Status, &detailRaw, &a.ClientIP, &a.CreatedAt)
		if err == nil {
			unmarshalJSON(detailRaw, &a.Detail)
		}
		return a, err
	}, args...)
}

func scanWebhookOutbox(sc rowScanner) (domain.WebhookOutboxItem, error) {
	var item domain.WebhookOutboxItem
	var hdrRaw, payloadRaw []byte
	err := sc.Scan(&item.ID, &item.TenantID, &item.WebhookID, &item.RunID, &item.TaskName, &item.Event,
		&item.URL, &item.Secret, &hdrRaw, &payloadRaw, &item.Attempts, &item.MaxAttempts, &item.Status,
		&item.LastError, &item.NextAttemptAt, &item.CreatedAt, &item.UpdatedAt)
	if err == nil {
		unmarshalJSON(hdrRaw, &item.Headers)
		item.Payload = json.RawMessage(payloadRaw)
	}
	return item, err
}

func (s *Store) EnqueueWebhookOutbox(ctx context.Context, item domain.WebhookOutboxItem) error {
	now := time.Now().UTC()
	nextAt := utcOrNow(item.NextAttemptAt)
	maxAtt := item.MaxAttempts
	if maxAtt <= 0 {
		maxAtt = 5
	}
	payload := []byte("{}")
	if len(item.Payload) > 0 && json.Valid(item.Payload) {
		payload = item.Payload
	}
	return s.exec(ctx, `INSERT INTO webhook_outbox (id, tenant_id, webhook_id, run_id, task_name, event, url, secret, headers_json, payload_json, attempts, max_attempts, status, last_error, next_attempt_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$16)`,
		item.ID, defaultStr(item.TenantID, "default"), item.WebhookID, item.RunID, item.TaskName, item.Event,
		item.URL, item.Secret, mustJSONMap(item.Headers), payload, item.Attempts, maxAtt,
		defaultStr(item.Status, "pending"), item.LastError, nextAt, now)
}

func (s *Store) RecoverStaleWebhookOutbox(ctx context.Context, staleBefore time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE webhook_outbox
		SET status='pending', next_attempt_at=NOW(), updated_at=NOW()
		WHERE status='processing' AND updated_at < $1`, staleBefore.UTC())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *Store) ClaimDueWebhookOutbox(ctx context.Context, limit int) ([]domain.WebhookOutboxItem, error) {
	return queryAll(ctx, s.db, `WITH due AS (
			SELECT id FROM webhook_outbox
			WHERE status='pending' AND next_attempt_at <= NOW()
			ORDER BY next_attempt_at ASC
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE webhook_outbox o
		SET status='processing', attempts=o.attempts + 1, updated_at=NOW()
		FROM due
		WHERE o.id = due.id
		RETURNING o.id, o.tenant_id, o.webhook_id, o.run_id, o.task_name, o.event, o.url, o.secret, o.headers_json, o.payload_json, o.attempts, o.max_attempts, o.status, o.last_error, o.next_attempt_at, o.created_at, o.updated_at`,
		scanWebhookOutbox, clampLimit(limit, 20, 100))
}

func (s *Store) CompleteWebhookOutbox(ctx context.Context, id, status, lastErr string) error {
	return s.exec(ctx, `UPDATE webhook_outbox SET status=$2, last_error=$3, updated_at=NOW() WHERE id=$1`, id, status, lastErr)
}

func (s *Store) RescheduleWebhookOutbox(ctx context.Context, id, lastErr string, nextAttempt time.Time) error {
	return s.exec(ctx, `UPDATE webhook_outbox SET status='pending', last_error=$2, next_attempt_at=$3, updated_at=NOW() WHERE id=$1`, id, lastErr, nextAttempt.UTC())
}
