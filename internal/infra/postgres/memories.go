package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const memoryCols = `id, tenant_id, slug, name, description, summary, content, category, inject_mode, source_sessions_json, version, is_shared, owner_id, owner_username, created_at, updated_at, end_user_id`

const dreamJobCols = `id, tenant_id, end_user_id, status, sessions_json, target_memory_id, target_memory_version, model_config_id, template, instruction, auto_save, memory_name, result_name, result_description, result_summary, result_content, previous_content, saved_memory_id, error_message, input_tokens, output_tokens, owner_id, owner_username, created_at, updated_at, finished_at`

func scanMemory(sc rowScanner) (domain.Memory, error) {
	var m domain.Memory
	var srcRaw []byte
	err := sc.Scan(&m.ID, &m.TenantID, &m.Slug, &m.Name, &m.Description, &m.Summary, &m.Content, &m.Category, &m.InjectMode, &srcRaw, &m.Version, &m.IsShared, &m.OwnerID, &m.OwnerUsername, &m.CreatedAt, &m.UpdatedAt, &m.EndUserID)
	if err == nil {
		unmarshalSlice(srcRaw, &m.SourceSessions)
	}
	return m, err
}

func scanDreamJob(sc rowScanner) (domain.MemoryDreamJob, error) {
	var j domain.MemoryDreamJob
	var sessRaw []byte
	var finishedAt sql.NullTime
	err := sc.Scan(&j.ID, &j.TenantID, &j.EndUserID, &j.Status, &sessRaw, &j.TargetMemoryID, &j.TargetMemoryVersion, &j.ModelConfigID, &j.Template, &j.Instruction, &j.AutoSave, &j.MemoryName, &j.ResultName, &j.ResultDescription, &j.ResultSummary, &j.ResultContent, &j.PreviousContent, &j.SavedMemoryID, &j.ErrorMessage, &j.InputTokens, &j.OutputTokens, &j.OwnerID, &j.OwnerUsername, &j.CreatedAt, &j.UpdatedAt, &finishedAt)
	if err == nil {
		unmarshalSlice(sessRaw, &j.Sessions)
		if finishedAt.Valid {
			t := finishedAt.Time.UTC()
			j.FinishedAt = &t
		}
	}
	return j, err
}

func (s *Store) ListMemories(ctx context.Context, tenantID, endUserID string) ([]domain.Memory, error) {
	return queryAll(ctx, s.db, `SELECT `+memoryCols+` FROM memories
		WHERE (tenant_id=$1 OR is_shared=TRUE) AND end_user_id IN ('',$2)
		ORDER BY is_shared DESC, updated_at DESC`, scanMemory, tenantID, endUserID)
}

func (s *Store) ListMemorySlugs(ctx context.Context, tenantID, excludeID string) ([]string, error) {
	return queryAll(ctx, s.db, `SELECT slug FROM memories WHERE tenant_id=$1 AND id<>$2`, func(sc rowScanner) (string, error) {
		var slug string
		err := sc.Scan(&slug)
		return slug, err
	}, tenantID, excludeID)
}

// GetMemoryMounts projects only small inline bodies. Large and on-demand bodies stay in PostgreSQL until needed.
func (s *Store) GetMemoryMounts(ctx context.Context, ids []string) (map[string]domain.MemoryMount, error) {
	return queryByIDs(ctx, s, `SELECT id,tenant_id,end_user_id,is_shared,slug,left(name,256),left(description,512),left(summary,512),inject_mode,read_key,
		CASE WHEN (inject_mode='inline' AND octet_length(content)<=65536)
		     OR (inject_mode='auto' AND octet_length(content)<=6144) THEN content ELSE '' END
		FROM memories WHERE id=ANY($1::text[]) AND end_user_id IS NOT NULL`, func(sc rowScanner) (domain.MemoryMount, error) {
		var m domain.MemoryMount
		err := sc.Scan(&m.ID, &m.TenantID, &m.EndUserID, &m.IsShared, &m.Slug, &m.Name, &m.Description, &m.Summary, &m.InjectMode, &m.ReadKey, &m.Content)
		return m, err
	}, func(m domain.MemoryMount) string { return m.ID }, ids)
}

func (s *Store) ReadMemoryBodies(ctx context.Context, keys []string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT read_key,content FROM memories WHERE read_key=ANY($1::text[]) AND end_user_id IS NOT NULL`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string, len(keys))
	for rows.Next() {
		var key, content string
		if err := rows.Scan(&key, &content); err != nil {
			return nil, err
		}
		out[key] = content
	}
	return out, rows.Err()
}

func (s *Store) GetMemory(ctx context.Context, id string) (*domain.Memory, error) {
	return queryOne(ctx, s.db, `SELECT `+memoryCols+` FROM memories WHERE id=$1 AND end_user_id IS NOT NULL`, scanMemory, id)
}

// UpsertMemoryCAS writes the document and its snapshot atomically. A zero expected
// version means create only, so a competing insert can never overwrite another owner.
func (s *Store) UpsertMemoryCAS(ctx context.Context, m domain.Memory, expectedVersion int64, changeNote, updatedBy string) (domain.Memory, error) {
	now := time.Now().UTC()
	args := []any{m.ID, m.TenantID, m.Slug, m.Name, m.Description, m.Summary, m.Content,
		defaultStr(m.Category, "general"), defaultStr(m.InjectMode, "auto"), mustJSONSlice(m.SourceSessions),
		m.IsShared, now, m.EndUserID, changeNote, updatedBy}
	write := `UPDATE memories SET
		tenant_id=$2, slug=$3, name=$4, description=$5, summary=$6, content=$7,
		category=$8, inject_mode=$9, source_sessions_json=$10, is_shared=$11,
		updated_at=$12, version=version+1, read_key=DEFAULT
		WHERE id=$1 AND end_user_id=$13 AND version=$16`
	if expectedVersion == 0 {
		write = `INSERT INTO memories (` + memoryCols + `)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,1,$11,$16,$17,$18,$12,$13)
			ON CONFLICT (id) DO NOTHING`
		args = append(args, m.OwnerID, m.OwnerUsername, utcOrNow(m.CreatedAt))
	} else {
		args = append(args, expectedVersion)
	}
	saved, err := scanMemory(s.db.QueryRowContext(ctx, `WITH saved AS (
		`+write+` RETURNING `+memoryCols+`
	), snapshot AS (
		INSERT INTO memory_versions (memory_id,version,name,description,summary,content,change_note,updated_by,created_at)
		SELECT id,version,name,description,summary,content,$14,$15,updated_at FROM saved
	)
	SELECT * FROM saved`, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Memory{}, domain.ErrConflict
	}
	return saved, err
}

func (s *Store) DeleteMemory(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM memories WHERE id=$1`, id)
}

func (s *Store) ListMemoryVersions(ctx context.Context, memoryID string, limit int) ([]domain.MemoryVersion, error) {
	return queryAll(ctx, s.db, `SELECT memory_id, version, name, description, summary, content, change_note, updated_by, created_at
		FROM memory_versions WHERE memory_id=$1 ORDER BY version DESC LIMIT $2`,
		func(sc rowScanner) (domain.MemoryVersion, error) {
			var v domain.MemoryVersion
			err := sc.Scan(&v.MemoryID, &v.Version, &v.Name, &v.Description, &v.Summary, &v.Content, &v.ChangeNote, &v.UpdatedBy, &v.CreatedAt)
			return v, err
		}, memoryID, clampLimit(limit, 30, 100))
}

func (s *Store) GetMemoryVersion(ctx context.Context, memoryID string, version int64) (*domain.MemoryVersion, error) {
	return queryOne(ctx, s.db, `SELECT memory_id, version, name, description, summary, content, change_note, updated_by, created_at
		FROM memory_versions WHERE memory_id=$1 AND version=$2`,
		func(sc rowScanner) (domain.MemoryVersion, error) {
			var v domain.MemoryVersion
			err := sc.Scan(&v.MemoryID, &v.Version, &v.Name, &v.Description, &v.Summary, &v.Content, &v.ChangeNote, &v.UpdatedBy, &v.CreatedAt)
			return v, err
		}, memoryID, version)
}

// --- Async PostgreSQL Dreaming Jobs Queue ---

func (s *Store) CreateDreamJob(ctx context.Context, j domain.MemoryDreamJob) error {
	return s.exec(ctx, `INSERT INTO memory_dream_jobs (id, tenant_id, end_user_id, status, sessions_json, target_memory_id, target_memory_version, model_config_id, template, instruction, auto_save, memory_name, previous_content, owner_id, owner_username, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$16)`,
		j.ID, defaultStr(j.TenantID, "default"), j.EndUserID, defaultStr(j.Status, "pending"), mustJSONSlice(j.Sessions),
		j.TargetMemoryID, j.TargetMemoryVersion, j.ModelConfigID, defaultStr(j.Template, "general"), j.Instruction,
		j.AutoSave, j.MemoryName, j.PreviousContent, j.OwnerID, j.OwnerUsername, utcOrNow(j.CreatedAt))
}

func (s *Store) GetDreamJob(ctx context.Context, id string) (*domain.MemoryDreamJob, error) {
	return queryOne(ctx, s.db, `SELECT `+dreamJobCols+` FROM memory_dream_jobs WHERE id=$1`, scanDreamJob, id)
}

func (s *Store) ListDreamJobs(ctx context.Context, tenantID, endUserID string, limit int) ([]domain.MemoryDreamJob, error) {
	return queryAll(ctx, s.db, `SELECT `+dreamJobCols+` FROM memory_dream_jobs WHERE tenant_id=$1 AND end_user_id=$2 ORDER BY created_at DESC,id DESC LIMIT $3`,
		scanDreamJob, defaultStr(tenantID, "default"), endUserID, clampLimit(limit, 30, 100))
}

func (s *Store) ClaimDueDreamJobs(ctx context.Context, limit int) ([]domain.MemoryDreamJob, error) {
	return queryAll(ctx, s.db, `WITH due AS (
			SELECT id FROM memory_dream_jobs
			WHERE status='pending'
			ORDER BY created_at ASC
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE memory_dream_jobs j
		SET status='running', updated_at=NOW()
		FROM due
		WHERE j.id = due.id
		RETURNING j.id, j.tenant_id, j.end_user_id, j.status, j.sessions_json, j.target_memory_id, j.target_memory_version, j.model_config_id, j.template, j.instruction, j.auto_save, j.memory_name, j.result_name, j.result_description, j.result_summary, j.result_content, j.previous_content, j.saved_memory_id, j.error_message, j.input_tokens, j.output_tokens, j.owner_id, j.owner_username, j.created_at, j.updated_at, j.finished_at`,
		scanDreamJob, clampLimit(limit, 3, 20))
}

func (s *Store) RecoverStaleDreamJobs(ctx context.Context, staleBefore time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE memory_dream_jobs
		SET status='pending', updated_at=NOW()
		WHERE status='running' AND updated_at < $1`, staleBefore.UTC())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *Store) FinishDreamJob(ctx context.Context, j domain.MemoryDreamJob) error {
	return s.exec(ctx, `UPDATE memory_dream_jobs
		SET status=$2, result_name=$3, result_description=$4, result_summary=$5, result_content=$6, saved_memory_id=$7, error_message=$8, input_tokens=$9, output_tokens=$10, updated_at=NOW(), finished_at=NOW()
		WHERE id=$1`,
		j.ID, j.Status, j.ResultName, j.ResultDescription, j.ResultSummary, j.ResultContent, j.SavedMemoryID, j.ErrorMessage, j.InputTokens, j.OutputTokens)
}

// --- Per-Session Configuration (Memories, Env Overrides, MaxSteps) ---

func (s *Store) GetSessionConfig(ctx context.Context, atespace, taskName, sessionID string) (*domain.SessionConfig, error) {
	var cfg domain.SessionConfig
	var memRaw, envProfRaw, extraEnvRaw, skillsRaw, mcpsRaw, collabAllowedRaw []byte
	var collabEnabled sql.NullBool
	var compactedBefore, snapUpdated sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT title, workspace_name, sandbox_isolation, memory_ids_json, env_profile_ids_json, extra_env_json, skill_ids_json, mcp_bindings_json, system_prompt, system_prompt_mode, collab_enabled, collab_allowed_agents_json, model_config_id, reasoning_effort, max_steps, snapshot_key, snapshot_size, snapshot_sha256, snapshot_dirty, snapshot_updated_at, COALESCE(sandbox_lease_gen,0), COALESCE(sandbox_startup_done,FALSE), COALESCE(sandbox_recovery_state,''), COALESCE(sandbox_recovery_error,''), compaction_summary, compacted_before, compaction_count
		FROM task_sessions WHERE atespace=$1 AND task_name=$2 AND session_id=$3`,
		atespace, taskName, defaultStr(sessionID, "default")).
		Scan(&cfg.Title, &cfg.WorkspaceName, &cfg.SandboxIsolation, &memRaw, &envProfRaw, &extraEnvRaw, &skillsRaw, &mcpsRaw, &cfg.SystemPrompt, &cfg.SystemPromptMode, &collabEnabled, &collabAllowedRaw, &cfg.ModelConfigID, &cfg.ReasoningEffort, &cfg.MaxSteps, &cfg.SnapshotKey, &cfg.SnapshotSize, &cfg.SnapshotSHA256, &cfg.SnapshotDirty, &snapUpdated, &cfg.SandboxLeaseGen, &cfg.SandboxStartupDone, &cfg.SandboxRecoveryState, &cfg.SandboxRecoveryError, &cfg.CompactionSummary, &compactedBefore, &cfg.CompactionCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if collabEnabled.Valid {
		b := collabEnabled.Bool
		cfg.CollabEnabled = &b
	}
	if snapUpdated.Valid {
		t := snapUpdated.Time.UTC()
		cfg.SnapshotUpdatedAt = &t
	}
	if compactedBefore.Valid {
		t := compactedBefore.Time.UTC()
		cfg.CompactedBefore = &t
	}
	unmarshalSlice(memRaw, &cfg.MemoryIDs)
	unmarshalSlice(envProfRaw, &cfg.EnvProfileIDs)
	unmarshalJSON(extraEnvRaw, &cfg.ExtraEnv)
	unmarshalSlice(skillsRaw, &cfg.SkillIDs)
	unmarshalSlice(mcpsRaw, &cfg.MCPBindings)
	unmarshalSlice(collabAllowedRaw, &cfg.CollabAllowedAgents)
	return &cfg, nil
}

func (s *Store) SaveSessionCompaction(ctx context.Context, atespace, taskName, sessionID, summary string, compactedBefore time.Time) error {
	sid := defaultStr(sessionID, "default")
	ts := compactedBefore.UTC()
	return s.exec(ctx, `INSERT INTO task_sessions (atespace, task_name, session_id, end_user_id, compaction_summary, compacted_before, compaction_count, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,1,NOW(),NOW())
		ON CONFLICT (atespace, task_name, session_id) DO UPDATE SET
			compaction_summary = EXCLUDED.compaction_summary,
			compacted_before   = EXCLUDED.compacted_before,
			compaction_count   = task_sessions.compaction_count + 1,
			updated_at         = NOW()`,
		atespace, taskName, sid, domain.EndUserIDFrom(ctx), summary, ts)
}

func (s *Store) ClearSessionCompaction(ctx context.Context, atespace, taskName, sessionID string) error {
	return s.exec(ctx, `UPDATE task_sessions
		SET compaction_summary='', compacted_before=NULL, compaction_count=0, updated_at=NOW()
		WHERE atespace=$1 AND task_name=$2 AND session_id=$3`,
		atespace, taskName, defaultStr(sessionID, "default"))
}

func (s *Store) UpsertSessionConfig(ctx context.Context, atespace, taskName, sessionID string, cfg domain.SessionConfig) error {
	_, _, caller := domain.CallerIdentityFrom(ctx)
	extraEnv := []byte("{}")
	if len(cfg.ExtraEnv) > 0 {
		if b, err := json.Marshal(cfg.ExtraEnv); err == nil {
			extraEnv = b
		}
	}
	var collabEnabled sql.NullBool
	if cfg.CollabEnabled != nil {
		collabEnabled = sql.NullBool{Bool: *cfg.CollabEnabled, Valid: true}
	}
	isolation := defaultStr(cfg.SandboxIsolation, "shared")
	return s.exec(ctx, `WITH saved AS (
			INSERT INTO task_sessions (atespace, task_name, session_id, title, end_user_id, workspace_name, sandbox_isolation, memory_ids_json, env_profile_ids_json, extra_env_json, skill_ids_json, mcp_bindings_json, system_prompt, system_prompt_mode, collab_enabled, collab_allowed_agents_json, model_config_id, reasoning_effort, max_steps, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,NOW(),NOW())
			ON CONFLICT (atespace, task_name, session_id) DO UPDATE SET
				title=CASE WHEN EXCLUDED.title<>'' THEN EXCLUDED.title ELSE task_sessions.title END,
				end_user_id=CASE WHEN EXCLUDED.end_user_id<>'' THEN EXCLUDED.end_user_id ELSE task_sessions.end_user_id END,
				workspace_name=EXCLUDED.workspace_name,
				sandbox_isolation=EXCLUDED.sandbox_isolation,
				memory_ids_json=EXCLUDED.memory_ids_json,
				env_profile_ids_json=EXCLUDED.env_profile_ids_json,
				extra_env_json=EXCLUDED.extra_env_json,
				skill_ids_json=EXCLUDED.skill_ids_json,
				mcp_bindings_json=EXCLUDED.mcp_bindings_json,
				system_prompt=EXCLUDED.system_prompt,
				system_prompt_mode=EXCLUDED.system_prompt_mode,
				collab_enabled=EXCLUDED.collab_enabled,
				collab_allowed_agents_json=EXCLUDED.collab_allowed_agents_json,
				model_config_id=EXCLUDED.model_config_id,
				reasoning_effort=EXCLUDED.reasoning_effort,
				max_steps=EXCLUDED.max_steps,
				updated_at=NOW()
			RETURNING atespace, task_name, session_id, end_user_id, created_at
		)
		INSERT INTO lifecycle_events (atespace, task_name, session_id, kind, source, caller_name, end_user_id, started_at, finished_at)
		SELECT atespace, task_name, session_id, 'session_create', 'explicit', $20, end_user_id, created_at, created_at FROM saved
		ON CONFLICT DO NOTHING`,
		atespace, taskName, defaultStr(sessionID, "default"), cfg.Title, domain.EndUserIDFrom(ctx),
		cfg.WorkspaceName, isolation,
		mustJSONSlice(cfg.MemoryIDs), mustJSONSlice(cfg.EnvProfileIDs), extraEnv,
		mustJSONSlice(cfg.SkillIDs), mustJSONSlice(cfg.MCPBindings), cfg.SystemPrompt, cfg.SystemPromptMode,
		collabEnabled, mustJSONSlice(cfg.CollabAllowedAgents), cfg.ModelConfigID,
		cfg.ReasoningEffort, cfg.MaxSteps, caller)
}
