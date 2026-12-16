package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func scanToolApproval(sc rowScanner) (domain.ToolApproval, error) {
	var a domain.ToolApproval
	return a, sc.Scan(&a.ID, &a.RunID, &a.Atespace, &a.TaskName, &a.SmartAgentID, &a.ToolName, &a.ToolInput,
		&a.Status, &a.DecisionBy, &a.DecisionReason, &a.ExpiresAt, &a.CreatedAt, &a.DecidedAt)
}

func (s *Store) CreateToolApproval(ctx context.Context, a domain.ToolApproval) error {
	now := utcOrNow(a.CreatedAt)
	exp := a.ExpiresAt.UTC()
	if exp.IsZero() {
		exp = now.Add(10 * time.Minute)
	}
	return s.exec(ctx, `INSERT INTO tool_approvals (id, run_id, atespace, task_name, smart_agent_id, tool_name, tool_input, status, decision_by, decision_reason, expires_at, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (id) DO NOTHING`,
		a.ID, a.RunID, defaultStr(a.Atespace, "default"), a.TaskName, a.SmartAgentID, a.ToolName, a.ToolInput,
		defaultStr(a.Status, "pending"), a.DecisionBy, a.DecisionReason, exp, now)
}

func (s *Store) GetToolApproval(ctx context.Context, id string) (*domain.ToolApproval, error) {
	return queryOne(ctx, s.db, `SELECT id, run_id, atespace, task_name, smart_agent_id, tool_name, tool_input, status, decision_by, decision_reason, expires_at, created_at, decided_at
		FROM tool_approvals WHERE id=$1`, scanToolApproval, id)
}

func (s *Store) ListToolApprovals(ctx context.Context, atespace, status, runID string, limit int) ([]domain.ToolApproval, error) {
	return queryAll(ctx, s.db, `SELECT id, run_id, atespace, task_name, smart_agent_id, tool_name, tool_input, status, decision_by, decision_reason, expires_at, created_at, decided_at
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

func (s *Store) SaveSmartAgentVersion(ctx context.Context, v domain.SmartAgentVersion) error {
	raw, err := json.Marshal(v.Snapshot)
	if err != nil {
		return err
	}
	return s.exec(ctx, `INSERT INTO smart_agent_versions (agent_id, version, snapshot_json, edited_by, change_note, created_at)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (agent_id, version) DO UPDATE SET snapshot_json=EXCLUDED.snapshot_json, edited_by=EXCLUDED.edited_by, change_note=EXCLUDED.change_note`,
		v.AgentID, v.Version, raw, v.EditedBy, v.ChangeNote, utcOrNow(v.CreatedAt))
}

func scanSmartAgentVersion(sc rowScanner) (domain.SmartAgentVersion, error) {
	var v domain.SmartAgentVersion
	var snapRaw []byte
	err := sc.Scan(&v.AgentID, &v.Version, &snapRaw, &v.EditedBy, &v.ChangeNote, &v.CreatedAt)
	if err == nil {
		unmarshalJSON(snapRaw, &v.Snapshot)
	}
	return v, err
}

func (s *Store) ListSmartAgentVersions(ctx context.Context, agentID string, limit int) ([]domain.SmartAgentVersion, error) {
	return queryAll(ctx, s.db, `SELECT agent_id, version, snapshot_json, edited_by, change_note, created_at
		FROM smart_agent_versions WHERE agent_id=$1 ORDER BY version DESC LIMIT $2`,
		scanSmartAgentVersion, agentID, clampLimit(limit, 50, 200))
}

func (s *Store) GetSmartAgentVersion(ctx context.Context, agentID string, version int64) (*domain.SmartAgentVersion, error) {
	return queryOne(ctx, s.db, `SELECT agent_id, version, snapshot_json, edited_by, change_note, created_at
		FROM smart_agent_versions WHERE agent_id=$1 AND version=$2`,
		scanSmartAgentVersion, agentID, version)
}

func (s *Store) GetAgentApprovalTools(ctx context.Context, agentID string) ([]string, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT approval_tools_json FROM agent_approval_policies WHERE agent_id=$1`, agentID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	unmarshalSlice(raw, &out)
	return out, nil
}

func (s *Store) UpsertAgentApprovalTools(ctx context.Context, agentID string, tools []string) error {
	if len(tools) == 0 {
		return s.exec(ctx, `DELETE FROM agent_approval_policies WHERE agent_id=$1`, agentID)
	}
	return s.exec(ctx, `INSERT INTO agent_approval_policies (agent_id, approval_tools_json, updated_at)
		VALUES ($1,$2,NOW())
		ON CONFLICT (agent_id) DO UPDATE SET approval_tools_json=EXCLUDED.approval_tools_json, updated_at=NOW()`,
		agentID, mustJSONSlice(tools))
}
