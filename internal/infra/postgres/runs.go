package postgres

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// --- Task Transcripts & Sessions ---

func (s *Store) ListTaskSessions(ctx context.Context, atespace, taskName string) ([]domain.TaskSessionSummary, error) {
	return queryAll(ctx, s.db, `WITH t AS (SELECT session_id, COUNT(*) AS msg_count, MAX(created_at) AS last_ts FROM task_transcripts WHERE atespace=$1 AND task_name=$2 GROUP BY session_id), t_last AS (SELECT DISTINCT ON (session_id) session_id, content AS last_msg FROM task_transcripts WHERE atespace=$1 AND task_name=$2 ORDER BY session_id, id DESC), merged AS (SELECT session_id, MAX(ts) AS last_updated FROM (SELECT session_id, updated_at AS ts FROM task_sessions WHERE atespace=$1 AND task_name=$2 UNION ALL SELECT session_id, last_ts FROM t) u GROUP BY session_id) SELECT m.session_id, COALESCE(ts.title,''), COALESCE(ts.end_user_id,''), COALESCE(ts.workspace_name,''), COALESCE(ts.sandbox_isolation,'shared'), COALESCE(ts.snapshot_key,''), COALESCE(ts.snapshot_size,0), ts.snapshot_updated_at, COALESCE(ts.memory_ids_json,'[]'::jsonb), COALESCE(ts.env_profile_ids_json,'[]'::jsonb), COALESCE(ts.extra_env_json,'{}'::jsonb), COALESCE(ts.skill_ids_json,'[]'::jsonb), COALESCE(ts.mcp_bindings_json,'[]'::jsonb), COALESCE(ts.system_prompt,''), COALESCE(ts.system_prompt_mode,''), ts.collab_enabled, COALESCE(ts.collab_allowed_agents_json,'[]'::jsonb), COALESCE(ts.model_config_id,''), COALESCE(ts.reasoning_effort,''), COALESCE(ts.max_steps,0), COALESCE(t.msg_count,0), m.last_updated, COALESCE(tl.last_msg,'') FROM merged m LEFT JOIN task_sessions ts ON ts.atespace=$1 AND ts.task_name=$2 AND ts.session_id=m.session_id LEFT JOIN t ON t.session_id=m.session_id LEFT JOIN t_last tl ON tl.session_id=m.session_id ORDER BY m.last_updated DESC`,
		func(sc rowScanner) (domain.TaskSessionSummary, error) {
			var item domain.TaskSessionSummary
			var memRaw, envProfRaw, extraEnvRaw, skillsRaw, mcpsRaw, collabAllowedRaw []byte
			var collabEnabled sql.NullBool
			var snapUpdated sql.NullTime
			err := sc.Scan(&item.SessionID, &item.Title, &item.EndUserID, &item.WorkspaceName, &item.SandboxIsolation, &item.SnapshotKey, &item.SnapshotSize, &snapUpdated, &memRaw, &envProfRaw, &extraEnvRaw, &skillsRaw, &mcpsRaw, &item.SystemPrompt, &item.SystemPromptMode, &collabEnabled, &collabAllowedRaw, &item.ModelConfigID, &item.ReasoningEffort, &item.MaxSteps, &item.MessageCount, &item.LastUpdatedAt, &item.LastMessage)
			if err == nil {
				if collabEnabled.Valid {
					b := collabEnabled.Bool
					item.CollabEnabled = &b
				}
				if snapUpdated.Valid {
					t := snapUpdated.Time.UTC()
					item.SnapshotUpdatedAt = &t
				}
				unmarshalSlice(memRaw, &item.MemoryIDs)
				unmarshalSlice(envProfRaw, &item.EnvProfileIDs)
				unmarshalJSON(extraEnvRaw, &item.ExtraEnv)
				unmarshalSlice(skillsRaw, &item.SkillIDs)
				unmarshalSlice(mcpsRaw, &item.MCPBindings)
				unmarshalSlice(collabAllowedRaw, &item.CollabAllowedAgents)
			}
			item.LastMessage = truncRunes(item.LastMessage, 80)
			return item, err
		}, atespace, taskName)
}
func (s *Store) UpsertTaskSession(ctx context.Context, atespace, taskName, sessionID, title string) error {
	_, _, caller := domain.CallerIdentityFrom(ctx)
	return s.exec(ctx, `WITH saved AS (INSERT INTO task_sessions (atespace, task_name, session_id, title, end_user_id, created_at, updated_at) VALUES ($1,$2,$3,$4,$6,NOW(),NOW()) ON CONFLICT (atespace, task_name, session_id) DO UPDATE SET title=CASE WHEN EXCLUDED.title<>'' THEN EXCLUDED.title ELSE task_sessions.title END, end_user_id=CASE WHEN EXCLUDED.end_user_id<>'' THEN EXCLUDED.end_user_id ELSE task_sessions.end_user_id END, updated_at=NOW() RETURNING atespace, task_name, session_id, end_user_id, created_at) INSERT INTO lifecycle_events (atespace, task_name, session_id, kind, source, caller_name, end_user_id, started_at, finished_at) SELECT atespace, task_name, session_id, 'session_create', 'explicit', $5, end_user_id, created_at, created_at FROM saved ON CONFLICT DO NOTHING`,
		atespace, taskName, defaultStr(sessionID, "default"), title, caller, domain.EndUserIDFrom(ctx))
}
func (s *Store) DeleteTaskSession(ctx context.Context, atespace, taskName, sessionID string) error {
	return s.exec(ctx, `WITH transcripts AS (DELETE FROM task_transcripts WHERE atespace=$1 AND task_name=$2 AND session_id=$3), sessions AS (DELETE FROM task_sessions WHERE atespace=$1 AND task_name=$2 AND session_id=$3) UPDATE lifecycle_events SET retired_at=NOW() WHERE atespace=$1 AND task_name=$2 AND session_id=$3 AND kind='session_create' AND retired_at IS NULL`,
		atespace, taskName, sessionID)
}
func (s *Store) ListTranscript(ctx context.Context, atespace, taskName, sessionID string, limit int) ([]domain.TranscriptMessage, error) {
	return queryAll(ctx, s.db, `SELECT role, runner, content, messages_json, steps_json, artifacts_json, created_at FROM (SELECT id, role, runner, content, messages_json, steps_json, artifacts_json, created_at FROM task_transcripts WHERE atespace=$1 AND task_name=$2 AND session_id=$3 ORDER BY id DESC LIMIT $4) sub ORDER BY id ASC`,
		func(sc rowScanner) (domain.TranscriptMessage, error) {
			var m domain.TranscriptMessage
			var msgsRaw, stepsRaw, artsRaw []byte
			err := sc.Scan(&m.Role, &m.Runner, &m.Content, &msgsRaw, &stepsRaw, &artsRaw, &m.Timestamp)
			if err == nil {
				unmarshalJSON(msgsRaw, &m.Messages)
				unmarshalJSON(stepsRaw, &m.Steps)
				unmarshalJSON(artsRaw, &m.Artifacts)
			}
			return m, err
		}, atespace, taskName, defaultStr(sessionID, "default"), clampLimit(limit, 100, 200))
}
func (s *Store) AppendTranscriptTurn(ctx context.Context, atespace, taskName, sessionID string, userMsg, assistantMsg domain.TranscriptMessage) error {
	return s.exec(ctx, `INSERT INTO task_transcripts (atespace, task_name, session_id, role, runner, content, messages_json, steps_json, artifacts_json, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10), ($1,$2,$3,$11,$12,$13,$14,$15,$16,$17)`,
		atespace, taskName, defaultStr(sessionID, "default"),
		userMsg.Role, userMsg.Runner, sanitizePGText(userMsg.Content), mustJSONSlice(userMsg.Messages), mustJSONSlice(userMsg.Steps), mustJSONSlice(userMsg.Artifacts), utcOrNow(userMsg.Timestamp),
		assistantMsg.Role, assistantMsg.Runner, sanitizePGText(assistantMsg.Content), mustJSONSlice(assistantMsg.Messages), mustJSONSlice(assistantMsg.Steps), mustJSONSlice(assistantMsg.Artifacts), utcOrNow(assistantMsg.Timestamp))
}
func (s *Store) ClearTranscript(ctx context.Context, atespace, taskName, sessionID string) error {
	return s.exec(ctx, `DELETE FROM task_transcripts WHERE atespace=$1 AND task_name=$2 AND session_id=$3`, atespace, taskName, defaultStr(sessionID, "default"))
}

// --- Persistent Agent Runs ---

const (
	runIdentityCols    = "id, trace_id, parent_run_id, atespace, task_name"
	runDetailCols      = `team_id, source, caller_type, caller_id, caller_name, end_user_id, runner, model, model_config_id, prompt, status, content, messages_json, steps_json, artifacts_json, session_id, error_message, callback_url, callback_secret, callback_headers_json, first_token_ms, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, estimated_cost, cost_currency, tool_call_count, created_at, finished_at`
	agentRunSelectCols = runIdentityCols + ", " + runDetailCols
)

func (s *Store) CreateRun(ctx context.Context, run domain.AgentRun) error {
	return s.exec(ctx, `WITH inserted AS (INSERT INTO agent_runs (id, trace_id, parent_run_id, atespace, task_name, team_id, session_id, source, caller_type, caller_id, caller_name, end_user_id, runner, model, model_config_id, prompt, status, callback_url, callback_secret, callback_headers_json, cost_currency, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22) ON CONFLICT (id) DO NOTHING RETURNING atespace, task_name, session_id, source, caller_name, end_user_id, runner, created_at) INSERT INTO lifecycle_events (atespace, task_name, session_id, kind, source, caller_name, end_user_id, started_at, finished_at) SELECT atespace, task_name, session_id, 'session_create', source, caller_name, end_user_id, created_at, created_at FROM inserted ON CONFLICT DO NOTHING`,
		run.ID, defaultStr(run.TraceID, run.ID), run.ParentRunID, run.Atespace, run.TaskName, run.TeamID, defaultStr(run.SessionID, "default"), defaultStr(run.Source, domain.RunSourceUIChat), run.CallerType, run.CallerID, run.CallerName, run.EndUserID, run.Runner, run.Model, run.ModelConfigID, sanitizePGText(run.Prompt), defaultStr(run.Status, "running"), run.CallbackURL, run.CallbackSecret, mustJSONMap(run.CallbackHeaders), defaultStr(run.CostCurrency, "CNY"), utcOrNow(run.CreatedAt))
}
func scanAgentRun(sc rowScanner) (domain.AgentRun, error) {
	var r domain.AgentRun
	var msgsRaw, stepsRaw, artsRaw, cbHeadersRaw []byte
	err := sc.Scan(&r.ID, &r.TraceID, &r.ParentRunID, &r.Atespace, &r.TaskName, &r.TeamID, &r.Source, &r.CallerType, &r.CallerID, &r.CallerName, &r.EndUserID, &r.Runner, &r.Model, &r.ModelConfigID, &r.Prompt, &r.Status, &r.Content, &msgsRaw, &stepsRaw, &artsRaw, &r.SessionID, &r.ErrorMessage, &r.CallbackURL, &r.CallbackSecret, &cbHeadersRaw, &r.FirstTokenMs, &r.InputTokens, &r.OutputTokens, &r.CacheReadTokens, &r.CacheWriteTokens, &r.EstimatedCost, &r.CostCurrency, &r.ToolCallCount, &r.CreatedAt, &r.FinishedAt)
	if err != nil {
		return r, err
	}
	r.TraceID, r.Source, r.CostCurrency = defaultStr(r.TraceID, r.ID), defaultStr(r.Source, domain.RunSourceUIChat), defaultStr(r.CostCurrency, "CNY")
	unmarshalJSON(msgsRaw, &r.Messages)
	unmarshalJSON(stepsRaw, &r.Steps)
	unmarshalJSON(artsRaw, &r.Artifacts)
	unmarshalJSON(cbHeadersRaw, &r.CallbackHeaders)
	if r.FinishedAt != nil {
		if d := r.FinishedAt.Sub(r.CreatedAt).Milliseconds(); d > 0 {
			r.DurationMs = d
		}
	}
	return r, nil
}
func (s *Store) GetRun(ctx context.Context, runID string) (*domain.AgentRun, error) {
	return queryOne(ctx, s.db, `SELECT `+agentRunSelectCols+` FROM agent_runs WHERE id=$1`, scanAgentRun, runID)
}
func (s *Store) GetLatestRunningRun(ctx context.Context, atespace, taskName, sessionID string) (*domain.AgentRun, error) {
	return queryOne(ctx, s.db, `SELECT `+agentRunSelectCols+` FROM agent_runs WHERE atespace=$1 AND task_name=$2 AND session_id=$3 AND status='running' ORDER BY created_at DESC LIMIT 1`,
		scanAgentRun, defaultStr(atespace, "default"), taskName, defaultStr(sessionID, "default"))
}
func (s *Store) AppendRunEvent(ctx context.Context, runID string, ev protocol.BridgeEvent) (int, error) {
	seqs, err := s.AppendRunEventsBatch(ctx, runID, []protocol.BridgeEvent{ev})
	if err != nil || len(seqs) == 0 {
		return 0, err
	}
	return seqs[0], nil
}
func (s *Store) AppendRunEventsBatch(ctx context.Context, runID string, events []protocol.BridgeEvent) ([]int, error) {
	if len(events) == 0 {
		return []int{}, nil
	}
	reqSeqs, types, payloads := make([]int32, len(events)), make([]string, len(events)), make([]string, len(events))
	prevReq := 0
	for i, ev := range events {
		reqSeq := ev.Seq
		if prevReq > 0 && reqSeq <= prevReq {
			reqSeq = prevReq + 1
		}
		if reqSeq > 0 {
			prevReq = reqSeq
		}
		reqSeqs[i] = int32(reqSeq)
		b, err := json.Marshal(ev)
		if err != nil {
			return nil, err
		}
		types[i], payloads[i] = ev.Type, string(sanitizePGJSON(b))
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// Statement 1 acquires the transaction advisory lock BEFORE Statement 2 takes its MVCC snapshot.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, runID); err != nil {
		return nil, err
	}
	const q = `INSERT INTO run_events (run_id, seq, event_type, payload, created_at)
		SELECT $1,
			CASE WHEN u.req_seq > 0
				THEN GREATEST(u.req_seq, COALESCE((SELECT MAX(seq) FROM run_events WHERE run_id=$1), 0) + u.ord::int)
				ELSE COALESCE((SELECT MAX(seq) FROM run_events WHERE run_id=$1), 0) + u.ord::int
			END,
			u.event_type, u.payload::jsonb, NOW()
		FROM unnest($2::int[], $3::text[], $4::text[]) WITH ORDINALITY AS u(req_seq, event_type, payload, ord)
		ORDER BY u.ord RETURNING seq`
	rows, err := tx.QueryContext(ctx, q, runID, reqSeqs, types, payloads)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seqs := make([]int, 0, len(events))
	for rows.Next() {
		var seq int
		if err := rows.Scan(&seq); err != nil {
			return nil, err
		}
		seqs = append(seqs, seq)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return seqs, nil
}
func (s *Store) ListRunEvents(ctx context.Context, runID string, afterSeq int) ([]domain.RunEventRecord, error) {
	return queryAll(ctx, s.db, `SELECT run_id, seq, event_type, payload, created_at FROM run_events WHERE run_id=$1 AND seq>$2 ORDER BY seq ASC`,
		func(sc rowScanner) (domain.RunEventRecord, error) {
			var rec domain.RunEventRecord
			var raw []byte
			err := sc.Scan(&rec.RunID, &rec.Seq, &rec.EventType, &raw, &rec.CreatedAt)
			unmarshalJSON(raw, &rec.Event)
			return rec, err
		}, runID, afterSeq)
}
func (s *Store) FinishRun(ctx context.Context, runID, status, runner, sessionID, content string, steps []domain.TranscriptStep, artifacts []protocol.ArtifactInfo, errMsg string) (bool, error) {
	return s.execAffected(ctx, `UPDATE agent_runs SET status=$2, runner=CASE WHEN $3<>'' THEN $3 ELSE runner END, session_id=CASE WHEN $4<>'' THEN $4 ELSE session_id END, content=$5, steps_json=$6, artifacts_json=$7, error_message=$8, finished_at=NOW() WHERE id=$1 AND status='running'`,
		runID, status, runner, sessionID, sanitizePGText(content), mustJSONSlice(steps), mustJSONSlice(artifacts), sanitizePGText(errMsg))
}
func (s *Store) SaveRunMessages(ctx context.Context, runID string, messages []domain.TurnMessage) error {
	return s.exec(ctx, `UPDATE agent_runs SET messages_json=$2 WHERE id=$1`, runID, mustJSONSlice(messages))
}
func (s *Store) UpdateRunMetrics(ctx context.Context, runID string, m domain.RunFinishMetrics) error {
	return s.exec(ctx, `UPDATE agent_runs SET model=CASE WHEN $2<>'' THEN $2 ELSE model END, model_config_id=CASE WHEN $3<>'' THEN $3 ELSE model_config_id END, first_token_ms=$4, input_tokens=$5, output_tokens=$6, cache_read_tokens=$7, cache_write_tokens=$8, estimated_cost=$9, cost_currency=$10, tool_call_count=$11 WHERE id=$1`,
		runID, m.Model, m.ModelConfigID, m.FirstTokenMs, m.InputTokens, m.OutputTokens, m.CacheReadTokens, m.CacheWriteTokens, m.EstimatedCost, defaultStr(m.CostCurrency, "CNY"), m.ToolCallCount)
}
