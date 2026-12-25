package postgres

import (
	"context"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func scanToolApproval(sc rowScanner) (domain.ToolApproval, error) {
	var a domain.ToolApproval
	return a, sc.Scan(&a.ID, &a.RunID, &a.Atespace, &a.TaskName, &a.ToolName, &a.ToolInput,
		&a.Status, &a.DecisionBy, &a.DecisionReason, &a.ExpiresAt, &a.CreatedAt, &a.DecidedAt)
}

func (s *Store) CreateToolApproval(ctx context.Context, a domain.ToolApproval) error {
	now := utcOrNow(a.CreatedAt)
	exp := a.ExpiresAt.UTC()
	if exp.IsZero() {
		exp = now.Add(10 * time.Minute)
	}
	return s.exec(ctx, `INSERT INTO tool_approvals (id, run_id, atespace, task_name, tool_name, tool_input, status, decision_by, decision_reason, expires_at, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (id) DO NOTHING`,
		a.ID, a.RunID, defaultStr(a.Atespace, "default"), a.TaskName, a.ToolName, a.ToolInput,
		defaultStr(a.Status, "pending"), a.DecisionBy, a.DecisionReason, exp, now)
}

func (s *Store) GetToolApproval(ctx context.Context, id string) (*domain.ToolApproval, error) {
	return queryOne(ctx, s.db, `SELECT id, run_id, atespace, task_name, tool_name, tool_input, status, decision_by, decision_reason, expires_at, created_at, decided_at
		FROM tool_approvals WHERE id=$1`, scanToolApproval, id)
}

func (s *Store) ListToolApprovals(ctx context.Context, atespace, status, runID string, limit int) ([]domain.ToolApproval, error) {
	return queryAll(ctx, s.db, `SELECT id, run_id, atespace, task_name, tool_name, tool_input, status, decision_by, decision_reason, expires_at, created_at, decided_at
		FROM tool_approvals
		WHERE ($1='' OR atespace=$1) AND ($2='' OR status=$2) AND ($3='' OR run_id=$3)
		ORDER BY created_at DESC LIMIT $4`,
		scanToolApproval, atespace, status, runID, clampLimit(limit, 50, 200))
}

func (s *Store) DecideToolApproval(ctx context.Context, id, status, decisionBy, reason string) (bool, error) {
	return s.execAffected(ctx, `UPDATE tool_approvals
		SET status=$2, decision_by=$3, decision_reason=$4, decided_at=NOW()
		WHERE id=$1 AND status='pending'`, id, status, decisionBy, reason)
}

func (s *Store) CancelPendingApprovalsForRun(ctx context.Context, runID, reason string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE tool_approvals
		SET status='canceled', decision_by='system', decision_reason=$2, decided_at=NOW()
		WHERE run_id=$1 AND status='pending'`, runID, reason)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
