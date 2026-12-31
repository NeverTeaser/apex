package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const harnessAgentCols = `id, atespace, name, description, model_config_id, model, system_prompt, gateway_name, workspace_name, cpu, memory, image, web_search, collab_enabled, collab_targets_json, tool_mode, enabled_tools_json, skill_ids_json, memory_ids_json, mcp_bindings_json, mcp_json, approval_tools_json, tool_permissions_json, env_json, sandbox_task_name, sandbox_state, sandbox_last_used_at, sandbox_lease_gen, sandbox_active_refs, sandbox_active_jobs, sandbox_startup_done, sandbox_recovery_state, sandbox_recovery_error, COALESCE(snapshot_key,''), COALESCE(snapshot_dirty,FALSE), snapshot_updated_at, max_steps, context_max_turns, config_version, owner_id, owner_username, reasoning_effort, created_at, updated_at`

func scanHarnessAgent(sc rowScanner) (domain.HarnessAgent, error) {
	var a domain.HarnessAgent
	var collabRaw, toolsRaw, skillsRaw, memsRaw, mcpsRaw, apprRaw, permRaw, envRaw []byte
	var lastUsed, snapUpdated sql.NullTime
	err := sc.Scan(
		&a.ID, &a.Atespace, &a.Name, &a.Description, &a.ModelConfigID, &a.Model, &a.SystemPrompt,
		&a.GatewayName, &a.WorkspaceName, &a.CPU, &a.Memory, &a.Image, &a.WebSearch, &a.CollabEnabled,
		&collabRaw, &a.ToolMode, &toolsRaw, &skillsRaw, &memsRaw, &mcpsRaw, &a.MCPJSON, &apprRaw, &permRaw, &envRaw,
		&a.SandboxTaskName, &a.SandboxState, &lastUsed,
		&a.SandboxLeaseGen, &a.SandboxActiveRefs, &a.SandboxActiveJobs, &a.SandboxStartupDone, &a.SandboxRecoveryState, &a.SandboxRecoveryError,
		&a.SnapshotKey, &a.SnapshotDirty, &snapUpdated,
		&a.MaxSteps, &a.ContextMaxTurns, &a.ConfigVersion,
		&a.OwnerID, &a.OwnerUsername, &a.ReasoningEffort, &a.CreatedAt, &a.UpdatedAt,
	)
	if err == nil {
		unmarshalSlice(collabRaw, &a.CollabTargets)
		unmarshalSlice(toolsRaw, &a.EnabledTools)
		unmarshalSlice(skillsRaw, &a.SkillIDs)
		unmarshalSlice(memsRaw, &a.MemoryIDs)
		unmarshalSlice(mcpsRaw, &a.MCPBindings)
		unmarshalSlice(apprRaw, &a.ApprovalTools)
		unmarshalJSON(permRaw, &a.ToolPermissions)
		unmarshalJSON(envRaw, &a.Env)
		if lastUsed.Valid {
			t := lastUsed.Time.UTC()
			a.SandboxLastUsedAt = &t
		}
		if snapUpdated.Valid {
			t := snapUpdated.Time.UTC()
			a.SnapshotUpdatedAt = &t
		}
	}
	return a, err
}

func (s *Store) ListHarnessAgents(ctx context.Context, atespace string) ([]domain.HarnessAgent, error) {
	return queryAll(ctx, s.db, `SELECT `+harnessAgentCols+` FROM harness_agents WHERE ($1='' OR atespace=$1) ORDER BY updated_at DESC`, scanHarnessAgent, atespace)
}

func (s *Store) GetHarnessAgent(ctx context.Context, atespace, name string) (*domain.HarnessAgent, error) {
	return queryOne(ctx, s.db, `SELECT `+harnessAgentCols+` FROM harness_agents WHERE atespace=$1 AND name=$2`, scanHarnessAgent, defaultStr(atespace, "default"), name)
}

func (s *Store) GetHarnessAgentByID(ctx context.Context, id string) (*domain.HarnessAgent, error) {
	return queryOne(ctx, s.db, `SELECT `+harnessAgentCols+` FROM harness_agents WHERE id=$1`, scanHarnessAgent, id)
}

func (s *Store) UpsertHarnessAgent(ctx context.Context, a domain.HarnessAgent) (domain.HarnessAgent, error) {
	envBytes := []byte("{}")
	if len(a.Env) > 0 {
		if b, err := json.Marshal(a.Env); err == nil {
			envBytes = b
		}
	}
	permBytes := []byte("{}")
	if len(a.ToolPermissions) > 0 {
		if b, err := json.Marshal(a.ToolPermissions); err == nil {
			permBytes = b
		}
	}
	return scanHarnessAgent(s.db.QueryRowContext(ctx, `INSERT INTO harness_agents (
			id, atespace, name, description, model_config_id, model, system_prompt,
			gateway_name, workspace_name, cpu, memory, image, web_search, collab_enabled,
			collab_targets_json, tool_mode, enabled_tools_json, skill_ids_json, memory_ids_json, mcp_bindings_json,
			mcp_json, approval_tools_json, tool_permissions_json, env_json, sandbox_task_name, sandbox_state, sandbox_last_used_at,
			max_steps, context_max_turns, config_version, owner_id, owner_username, reasoning_effort, created_at, updated_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,1,$30,$31,$32,NOW(),NOW()
		) ON CONFLICT (atespace, name) DO UPDATE SET
			description=EXCLUDED.description,
			model_config_id=EXCLUDED.model_config_id,
			model=EXCLUDED.model,
			system_prompt=EXCLUDED.system_prompt,
			gateway_name=EXCLUDED.gateway_name,
			workspace_name=EXCLUDED.workspace_name,
			cpu=EXCLUDED.cpu,
			memory=EXCLUDED.memory,
			image=EXCLUDED.image,
			web_search=EXCLUDED.web_search,
			collab_enabled=EXCLUDED.collab_enabled,
			collab_targets_json=EXCLUDED.collab_targets_json,
			tool_mode=EXCLUDED.tool_mode,
			enabled_tools_json=EXCLUDED.enabled_tools_json,
			skill_ids_json=EXCLUDED.skill_ids_json,
			memory_ids_json=EXCLUDED.memory_ids_json,
			mcp_bindings_json=EXCLUDED.mcp_bindings_json,
			mcp_json=EXCLUDED.mcp_json,
			approval_tools_json=EXCLUDED.approval_tools_json,
			tool_permissions_json=EXCLUDED.tool_permissions_json,
			env_json=EXCLUDED.env_json,
			sandbox_task_name=EXCLUDED.sandbox_task_name,
			sandbox_state=EXCLUDED.sandbox_state,
			sandbox_last_used_at=EXCLUDED.sandbox_last_used_at,
			max_steps=EXCLUDED.max_steps,
			context_max_turns=EXCLUDED.context_max_turns,
			reasoning_effort=EXCLUDED.reasoning_effort,
			config_version=harness_agents.config_version+1,
			updated_at=NOW()
		RETURNING `+harnessAgentCols,
		a.ID, defaultStr(a.Atespace, "default"), a.Name, a.Description, a.ModelConfigID, a.Model, a.SystemPrompt,
		a.GatewayName, a.WorkspaceName, a.CPU, a.Memory, a.Image, a.WebSearch, a.CollabEnabled,
		mustJSONSlice(a.CollabTargets), defaultStr(a.ToolMode, "default"), mustJSONSlice(a.EnabledTools),
		mustJSONSlice(a.SkillIDs), mustJSONSlice(a.MemoryIDs), mustJSONSlice(a.MCPBindings), a.MCPJSON, mustJSONSlice(a.ApprovalTools), permBytes, envBytes,
		a.SandboxTaskName, defaultStr(a.SandboxState, "none"), a.SandboxLastUsedAt,
		max(a.MaxSteps, 0), max(a.ContextMaxTurns, 1), a.OwnerID, a.OwnerUsername, a.ReasoningEffort,
	))
}

func (s *Store) DeleteHarnessAgent(ctx context.Context, atespace, name string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM harness_agents WHERE atespace=$1 AND name=$2`, defaultStr(atespace, "default"), name)
}

func (s *Store) UpdateHarnessSandboxState(ctx context.Context, atespace, name, sandboxTask, state string, lastUsed *time.Time) error {
	return s.exec(ctx, `UPDATE harness_agents
		SET sandbox_lease_gen = CASE WHEN sandbox_task_name <> $3 THEN sandbox_lease_gen + 1 ELSE sandbox_lease_gen END,
			sandbox_startup_done = CASE WHEN sandbox_task_name <> $3 THEN FALSE ELSE sandbox_startup_done END,
			sandbox_active_refs = CASE WHEN sandbox_task_name <> $3 THEN 0 ELSE sandbox_active_refs END,
			sandbox_ref_updated_at = CASE WHEN sandbox_task_name <> $3 OR $4 IN ('none','suspended') THEN NULL ELSE sandbox_ref_updated_at END,
			sandbox_active_jobs = CASE WHEN sandbox_task_name <> $3 THEN 0 ELSE sandbox_active_jobs END,
			sandbox_task_name=$3, sandbox_state=$4, sandbox_last_used_at=$5, updated_at=NOW()
		WHERE atespace=$1 AND name=$2`,
		defaultStr(atespace, "default"), name, sandboxTask, defaultStr(state, "none"), lastUsed)
}

func (s *Store) ListIdleHarnessSandboxes(ctx context.Context, idleBefore time.Time, limit int) ([]domain.HarnessAgent, error) {
	return queryAll(ctx, s.db, `SELECT `+harnessAgentCols+` FROM harness_agents
		WHERE sandbox_task_name <> ''
			AND (sandbox_state IN ('starting','running') OR (sandbox_state='suspending' AND updated_at < NOW() - INTERVAL '3 minutes'))
			AND (sandbox_active_refs = 0 OR COALESCE(sandbox_ref_updated_at, sandbox_last_used_at, updated_at) < NOW() - INTERVAL '30 minutes')
			AND sandbox_active_jobs = 0
			AND sandbox_last_used_at IS NOT NULL AND sandbox_last_used_at < $1
		ORDER BY sandbox_last_used_at ASC LIMIT $2`,
		scanHarnessAgent, idleBefore.UTC(), clampLimit(limit, 50, 200))
}

func (s *Store) GetSessionSandbox(ctx context.Context, atespace, taskName, sessionID string) (string, error) {
	var sb string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(sandbox_task_name,'') FROM task_sessions WHERE atespace=$1 AND task_name=$2 AND session_id=$3`,
		defaultStr(atespace, "default"), taskName, defaultStr(sessionID, "default")).Scan(&sb)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return sb, err
}

func (s *Store) UpdateSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, lastUsed *time.Time) error {
	return s.exec(ctx, `INSERT INTO task_sessions (atespace, task_name, session_id, sandbox_task_name, sandbox_state, sandbox_last_used_at, sandbox_lease_gen, created_at, updated_at)
		VALUES ($1,$2,$3,$4,CASE WHEN $4 <> '' THEN 'running' ELSE 'none' END,$5,CASE WHEN $4 <> '' THEN 1 ELSE 0 END,NOW(),NOW())
		ON CONFLICT (atespace, task_name, session_id) DO UPDATE SET
			sandbox_lease_gen = CASE WHEN task_sessions.sandbox_task_name <> EXCLUDED.sandbox_task_name THEN task_sessions.sandbox_lease_gen + 1 ELSE task_sessions.sandbox_lease_gen END,
			sandbox_startup_done = CASE WHEN task_sessions.sandbox_task_name <> EXCLUDED.sandbox_task_name THEN FALSE ELSE task_sessions.sandbox_startup_done END,
			sandbox_active_refs = CASE WHEN task_sessions.sandbox_task_name <> EXCLUDED.sandbox_task_name THEN 0 ELSE task_sessions.sandbox_active_refs END,
			sandbox_ref_updated_at = CASE WHEN task_sessions.sandbox_task_name <> EXCLUDED.sandbox_task_name OR EXCLUDED.sandbox_task_name = '' THEN NULL ELSE task_sessions.sandbox_ref_updated_at END,
			sandbox_active_jobs = CASE WHEN task_sessions.sandbox_task_name <> EXCLUDED.sandbox_task_name THEN 0 ELSE task_sessions.sandbox_active_jobs END,
			sandbox_task_name=EXCLUDED.sandbox_task_name,
			sandbox_state=EXCLUDED.sandbox_state,
			sandbox_last_used_at=EXCLUDED.sandbox_last_used_at,
			updated_at=NOW()`,
		defaultStr(atespace, "default"), taskName, defaultStr(sessionID, "default"), sandboxTask, lastUsed)
}

func (s *Store) ListIdleSessionSandboxes(ctx context.Context, idleBefore time.Time, limit int) ([]domain.SessionSandboxLease, error) {
	return queryAll(ctx, s.db, `SELECT atespace, task_name, session_id, sandbox_task_name, COALESCE(sandbox_state,''), COALESCE(workspace_name,''), COALESCE(sandbox_isolation,'shared'), COALESCE(snapshot_key,''), COALESCE(snapshot_dirty,FALSE), COALESCE(sandbox_last_used_at, updated_at), COALESCE(sandbox_lease_gen,0), COALESCE(sandbox_active_refs,0), COALESCE(sandbox_active_jobs,0), COALESCE(sandbox_startup_done,FALSE), COALESCE(sandbox_recovery_state,''), COALESCE(sandbox_recovery_error,''), updated_at
		FROM task_sessions
		WHERE sandbox_task_name <> ''
			AND (COALESCE(sandbox_state,'') <> 'suspending' OR updated_at < NOW() - INTERVAL '3 minutes')
			AND (sandbox_active_refs = 0 OR COALESCE(sandbox_ref_updated_at, sandbox_last_used_at, updated_at) < NOW() - INTERVAL '30 minutes')
			AND sandbox_active_jobs = 0 AND COALESCE(sandbox_last_used_at, updated_at) < $1
		ORDER BY sandbox_last_used_at ASC LIMIT $2`,
		func(sc rowScanner) (domain.SessionSandboxLease, error) {
			var l domain.SessionSandboxLease
			err := sc.Scan(&l.Atespace, &l.TaskName, &l.SessionID, &l.SandboxTaskName, &l.SandboxState, &l.WorkspaceName, &l.SandboxIsolation, &l.SnapshotKey, &l.SnapshotDirty, &l.SandboxLastUsedAt, &l.SandboxLeaseGen, &l.SandboxActiveRefs, &l.SandboxActiveJobs, &l.SandboxStartupDone, &l.SandboxRecoveryState, &l.SandboxRecoveryError, &l.UpdatedAt)
			return l, err
		}, idleBefore.UTC(), clampLimit(limit, 50, 200))
}

func (s *Store) MarkSessionSnapshotDirty(ctx context.Context, atespace, taskName, sessionID string) error {
	return s.exec(ctx, `INSERT INTO task_sessions (atespace, task_name, session_id, snapshot_dirty, created_at, updated_at)
		VALUES ($1,$2,$3,TRUE,NOW(),NOW())
		ON CONFLICT (atespace, task_name, session_id) DO UPDATE SET snapshot_dirty=TRUE, updated_at=NOW()`,
		defaultStr(atespace, "default"), taskName, defaultStr(sessionID, "default"))
}

func (s *Store) SaveSessionSnapshotMeta(ctx context.Context, atespace, taskName, sessionID, key string, size int64, sha string, updatedAt time.Time) error {
	return s.exec(ctx, `INSERT INTO task_sessions (atespace, task_name, session_id, snapshot_key, snapshot_size, snapshot_sha256, snapshot_dirty, snapshot_updated_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,FALSE,$7,NOW(),NOW())
		ON CONFLICT (atespace, task_name, session_id) DO UPDATE SET
			snapshot_key=EXCLUDED.snapshot_key,
			snapshot_size=EXCLUDED.snapshot_size,
			snapshot_sha256=EXCLUDED.snapshot_sha256,
			snapshot_dirty=CASE WHEN task_sessions.sandbox_active_refs > 0 THEN TRUE ELSE FALSE END,
			snapshot_updated_at=EXCLUDED.snapshot_updated_at,
			updated_at=NOW()`,
		defaultStr(atespace, "default"), taskName, defaultStr(sessionID, "default"), key, size, sha, updatedAt.UTC())
}

func (s *Store) MarkHarnessSnapshotDirty(ctx context.Context, atespace, name string) error {
	return s.exec(ctx, `UPDATE harness_agents SET snapshot_dirty=TRUE, updated_at=NOW() WHERE atespace=$1 AND name=$2`,
		defaultStr(atespace, "default"), name)
}

func (s *Store) SaveHarnessSnapshotMeta(ctx context.Context, atespace, name, key string, updatedAt time.Time) error {
	return s.exec(ctx, `UPDATE harness_agents
		SET snapshot_key=$3,
			snapshot_dirty=CASE WHEN sandbox_active_refs > 0 THEN TRUE ELSE FALSE END,
			snapshot_updated_at=$4,
			updated_at=NOW()
		WHERE atespace=$1 AND name=$2`,
		defaultStr(atespace, "default"), name, key, updatedAt.UTC())
}

func (s *Store) ClaimIdleHarnessSandbox(ctx context.Context, atespace, name, sandboxTask string, idleBefore time.Time) (bool, error) {
	return s.execAffected(ctx, `UPDATE harness_agents
		SET sandbox_state='suspending', sandbox_lease_gen=sandbox_lease_gen+1, sandbox_active_refs=0, sandbox_ref_updated_at=NULL, updated_at=NOW()
		WHERE atespace=$1 AND name=$2 AND sandbox_task_name=$3
			AND (sandbox_state IN ('starting','running') OR (sandbox_state='suspending' AND updated_at < NOW() - INTERVAL '3 minutes'))
			AND (sandbox_active_refs = 0 OR COALESCE(sandbox_ref_updated_at, sandbox_last_used_at, updated_at) < NOW() - INTERVAL '30 minutes')
			AND sandbox_active_jobs = 0
			AND sandbox_last_used_at IS NOT NULL AND sandbox_last_used_at < $4`,
		defaultStr(atespace, "default"), name, sandboxTask, idleBefore.UTC())
}

func (s *Store) ClaimIdleSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, idleBefore time.Time) (bool, error) {
	return s.execAffected(ctx, `UPDATE task_sessions
		SET sandbox_state='suspending', sandbox_lease_gen=sandbox_lease_gen+1, sandbox_active_refs=0, sandbox_ref_updated_at=NULL, updated_at=NOW()
		WHERE atespace=$1 AND task_name=$2 AND session_id=$3
			AND sandbox_task_name=$4
			AND (COALESCE(sandbox_state,'') <> 'suspending' OR updated_at < NOW() - INTERVAL '3 minutes')
			AND (sandbox_active_refs = 0 OR COALESCE(sandbox_ref_updated_at, sandbox_last_used_at, updated_at) < NOW() - INTERVAL '30 minutes')
			AND sandbox_active_jobs = 0
			AND COALESCE(sandbox_last_used_at, updated_at) < $5`,
		defaultStr(atespace, "default"), taskName, defaultStr(sessionID, "default"), sandboxTask, idleBefore.UTC())
}

func (s *Store) ClaimPersistentSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, idleBefore time.Time) (bool, error) {
	return s.execAffected(ctx, `UPDATE task_sessions
		SET sandbox_state='suspending', sandbox_lease_gen=sandbox_lease_gen+1, sandbox_active_refs=0, sandbox_ref_updated_at=NULL, updated_at=NOW()
		WHERE atespace=$1 AND task_name=$2 AND session_id=$3
			AND sandbox_task_name=$4
			AND (COALESCE(sandbox_state,'') <> 'suspending' OR updated_at < NOW() - INTERVAL '3 minutes')
			AND (sandbox_active_refs = 0 OR COALESCE(sandbox_ref_updated_at, sandbox_last_used_at, updated_at) < NOW() - INTERVAL '30 minutes')
			AND sandbox_active_jobs = 0
			AND COALESCE(sandbox_last_used_at, updated_at) < $5`,
		defaultStr(atespace, "default"), taskName, defaultStr(sessionID, "default"), sandboxTask, idleBefore.UTC())
}

func (s *Store) FinalizeIdleSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, clearBinding bool) error {
	ns, sid := defaultStr(atespace, "default"), defaultStr(sessionID, "default")
	if clearBinding {
		return s.exec(ctx, `UPDATE task_sessions
			SET sandbox_task_name='', sandbox_state='none', sandbox_last_used_at=NULL, sandbox_startup_done=FALSE, sandbox_active_refs=0, sandbox_ref_updated_at=NULL, sandbox_active_jobs=0, updated_at=NOW()
			WHERE atespace=$1 AND task_name=$2 AND session_id=$3 AND sandbox_task_name=$4 AND sandbox_state='suspending'`,
			ns, taskName, sid, sandboxTask)
	}
	return s.exec(ctx, `UPDATE task_sessions
		SET sandbox_state='suspended', sandbox_active_refs=0, sandbox_ref_updated_at=NULL, updated_at=NOW()
		WHERE atespace=$1 AND task_name=$2 AND session_id=$3 AND sandbox_task_name=$4 AND sandbox_state='suspending'`,
		ns, taskName, sid, sandboxTask)
}

func (s *Store) RestoreSuspendingSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string) error {
	return s.exec(ctx, `UPDATE task_sessions
		SET sandbox_state='running', updated_at=NOW()
		WHERE atespace=$1 AND task_name=$2 AND session_id=$3 AND sandbox_task_name=$4 AND sandbox_state='suspending'`,
		defaultStr(atespace, "default"), taskName, defaultStr(sessionID, "default"), sandboxTask)
}

func (s *Store) AcquireSandboxLeaseRef(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, sharedAgent bool) (int64, error) {
	ns := defaultStr(atespace, "default")
	var gen int64
	if sharedAgent {
		err := s.db.QueryRowContext(ctx, `UPDATE harness_agents
			SET sandbox_active_refs=sandbox_active_refs+1, sandbox_ref_updated_at=NOW(), sandbox_lease_gen=GREATEST(sandbox_lease_gen, 1), sandbox_last_used_at=NOW(), updated_at=NOW()
			WHERE atespace=$1 AND name=$2 AND sandbox_task_name=$3 AND sandbox_state <> 'suspending' AND COALESCE(sandbox_recovery_state,'') = ''
			RETURNING sandbox_lease_gen`, ns, taskName, sandboxTask).Scan(&gen)
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return gen, err
	}
	err := s.db.QueryRowContext(ctx, `UPDATE task_sessions
		SET sandbox_active_refs=sandbox_active_refs+1, sandbox_ref_updated_at=NOW(), sandbox_lease_gen=GREATEST(sandbox_lease_gen, 1), sandbox_last_used_at=NOW(), updated_at=NOW()
		WHERE atespace=$1 AND task_name=$2 AND session_id=$3 AND sandbox_task_name=$4 AND COALESCE(sandbox_state,'') <> 'suspending' AND COALESCE(sandbox_recovery_state,'') = ''
		RETURNING sandbox_lease_gen`, ns, taskName, defaultStr(sessionID, "default"), sandboxTask).Scan(&gen)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return gen, err
}

func (s *Store) ReleaseSandboxLeaseRef(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, sharedAgent bool) error {
	ns := defaultStr(atespace, "default")
	if sharedAgent {
		return s.exec(ctx, `UPDATE harness_agents
			SET sandbox_active_refs=GREATEST(0, sandbox_active_refs-1),
				sandbox_ref_updated_at=CASE WHEN sandbox_active_refs <= 1 THEN NULL ELSE NOW() END,
				sandbox_last_used_at=NOW(), updated_at=NOW()
			WHERE atespace=$1 AND name=$2 AND sandbox_task_name=$3`, ns, taskName, sandboxTask)
	}
	return s.exec(ctx, `UPDATE task_sessions
		SET sandbox_active_refs=GREATEST(0, sandbox_active_refs-1),
			sandbox_ref_updated_at=CASE WHEN sandbox_active_refs <= 1 THEN NULL ELSE NOW() END,
			sandbox_last_used_at=NOW(), updated_at=NOW()
		WHERE atespace=$1 AND task_name=$2 AND session_id=$3 AND sandbox_task_name=$4`, ns, taskName, defaultStr(sessionID, "default"), sandboxTask)
}

func (s *Store) UpdateSandboxActiveJobs(ctx context.Context, atespace, sandboxTask string, activeJobs int) error {
	ns := defaultStr(atespace, "default")
	n := max(activeJobs, 0)
	_ = s.exec(ctx, `UPDATE harness_agents
		SET sandbox_active_jobs=$3, sandbox_last_used_at=CASE WHEN $3>0 THEN NOW() ELSE sandbox_last_used_at END, updated_at=NOW()
		WHERE atespace=$1 AND sandbox_task_name=$2`, ns, sandboxTask, n)
	return s.exec(ctx, `UPDATE task_sessions
		SET sandbox_active_jobs=$3, sandbox_last_used_at=CASE WHEN $3>0 THEN NOW() ELSE sandbox_last_used_at END, updated_at=NOW()
		WHERE atespace=$1 AND sandbox_task_name=$2`, ns, sandboxTask, n)
}

func (s *Store) MarkSandboxStartupDone(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, sharedAgent, done bool) error {
	ns := defaultStr(atespace, "default")
	if sharedAgent {
		return s.exec(ctx, `UPDATE harness_agents SET sandbox_startup_done=$4, updated_at=NOW() WHERE atespace=$1 AND name=$2 AND sandbox_task_name=$3`, ns, taskName, sandboxTask, done)
	}
	return s.exec(ctx, `UPDATE task_sessions SET sandbox_startup_done=$5, updated_at=NOW() WHERE atespace=$1 AND task_name=$2 AND session_id=$3 AND sandbox_task_name=$4`, ns, taskName, defaultStr(sessionID, "default"), sandboxTask, done)
}

func (s *Store) SetSandboxRecoveryState(ctx context.Context, atespace, taskName, sessionID, state, errMsg string, sharedAgent bool) error {
	ns := defaultStr(atespace, "default")
	if sharedAgent {
		return s.exec(ctx, `UPDATE harness_agents SET sandbox_recovery_state=$3, sandbox_recovery_error=$4, updated_at=NOW() WHERE atespace=$1 AND name=$2`, ns, taskName, state, sanitizePGText(errMsg))
	}
	return s.exec(ctx, `INSERT INTO task_sessions (atespace, task_name, session_id, sandbox_recovery_state, sandbox_recovery_error, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,NOW(),NOW())
		ON CONFLICT (atespace, task_name, session_id) DO UPDATE SET
			sandbox_recovery_state=EXCLUDED.sandbox_recovery_state,
			sandbox_recovery_error=EXCLUDED.sandbox_recovery_error,
			updated_at=NOW()`, ns, taskName, defaultStr(sessionID, "default"), state, sanitizePGText(errMsg))
}

func (s *Store) RenewSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, lastUsed time.Time) (bool, error) {
	return s.execAffected(ctx, `UPDATE task_sessions
		SET sandbox_last_used_at=$5, sandbox_state='running', updated_at=NOW()
		WHERE atespace=$1 AND task_name=$2 AND session_id=$3 AND sandbox_task_name=$4 AND COALESCE(sandbox_state,'') <> 'suspending'`,
		defaultStr(atespace, "default"), taskName, defaultStr(sessionID, "default"), sandboxTask, lastUsed.UTC())
}

func (s *Store) ListSessionSandboxesForTask(ctx context.Context, atespace, taskName string) ([]domain.SessionSandboxLease, error) {
	return queryAll(ctx, s.db, `SELECT atespace, task_name, session_id, sandbox_task_name, COALESCE(sandbox_last_used_at, updated_at)
		FROM task_sessions
		WHERE atespace=$1 AND task_name=$2 AND sandbox_task_name <> ''`,
		func(sc rowScanner) (domain.SessionSandboxLease, error) {
			var l domain.SessionSandboxLease
			err := sc.Scan(&l.Atespace, &l.TaskName, &l.SessionID, &l.SandboxTaskName, &l.SandboxLastUsedAt)
			return l, err
		}, defaultStr(atespace, "default"), taskName)
}
