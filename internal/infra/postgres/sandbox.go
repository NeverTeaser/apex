package postgres

import (
	"context"
	"database/sql"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const sandboxTemplateCols = `id, atespace, name, description, image, resolved_image, cpu, memory, gateway_name, env_profile_ids_json, startup_script, default_timeout_sec, max_timeout_sec, warm_pool_size, is_shared, owner_id, created_at, updated_at`

func scanSandboxTemplate(sc rowScanner) (domain.SandboxTemplate, error) {
	var t domain.SandboxTemplate
	var envRaw []byte
	err := sc.Scan(
		&t.ID, &t.Atespace, &t.Name, &t.Description, &t.Image, &t.ResolvedImage,
		&t.CPU, &t.Memory, &t.GatewayName, &envRaw, &t.StartupScript,
		&t.DefaultTimeoutSec, &t.MaxTimeoutSec, &t.WarmPoolSize, &t.IsShared, &t.OwnerID,
		&t.CreatedAt, &t.UpdatedAt,
	)
	if err == nil {
		unmarshalSlice(envRaw, &t.EnvProfileIDs)
	}
	return t, err
}

func (s *Store) ListSandboxTemplates(ctx context.Context, atespace string) ([]domain.SandboxTemplate, error) {
	ns := defaultStr(atespace, "default")
	return queryAll(ctx, s.db, `SELECT DISTINCT ON (name) `+sandboxTemplateCols+` FROM sandbox_templates
		WHERE atespace=$1 OR is_shared=TRUE
		ORDER BY name ASC, CASE WHEN atespace=$1 THEN 0 ELSE 1 END ASC, created_at ASC`, scanSandboxTemplate, ns)
}

func (s *Store) GetSandboxTemplate(ctx context.Context, atespace, name string) (*domain.SandboxTemplate, error) {
	ns := defaultStr(atespace, "default")
	return queryOne(ctx, s.db, `SELECT `+sandboxTemplateCols+` FROM sandbox_templates
		WHERE name=$2 AND (atespace=$1 OR is_shared=TRUE)
		ORDER BY CASE WHEN atespace=$1 THEN 0 ELSE 1 END ASC, created_at ASC
		LIMIT 1`, scanSandboxTemplate, ns, name)
}

func (s *Store) UpsertSandboxTemplate(ctx context.Context, t domain.SandboxTemplate) (domain.SandboxTemplate, error) {
	ns := defaultStr(t.Atespace, "default")
	return scanSandboxTemplate(s.db.QueryRowContext(ctx, `INSERT INTO sandbox_templates (
			id, atespace, name, description, image, resolved_image, cpu, memory, gateway_name,
			env_profile_ids_json, startup_script, default_timeout_sec, max_timeout_sec,
			warm_pool_size, is_shared, owner_id, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,NOW(),NOW())
		ON CONFLICT (atespace, name) DO UPDATE SET
			description=EXCLUDED.description,
			image=EXCLUDED.image,
			resolved_image=EXCLUDED.resolved_image,
			cpu=EXCLUDED.cpu,
			memory=EXCLUDED.memory,
			gateway_name=EXCLUDED.gateway_name,
			env_profile_ids_json=EXCLUDED.env_profile_ids_json,
			startup_script=EXCLUDED.startup_script,
			default_timeout_sec=EXCLUDED.default_timeout_sec,
			max_timeout_sec=EXCLUDED.max_timeout_sec,
			warm_pool_size=EXCLUDED.warm_pool_size,
			is_shared=EXCLUDED.is_shared,
			updated_at=NOW()
		RETURNING `+sandboxTemplateCols,
		t.ID, ns, t.Name, sanitizePGText(t.Description), sanitizePGText(t.Image), sanitizePGText(t.ResolvedImage),
		sanitizePGText(t.CPU), sanitizePGText(t.Memory), sanitizePGText(t.GatewayName),
		mustJSONSlice(t.EnvProfileIDs), sanitizePGText(t.StartupScript), max(t.DefaultTimeoutSec, 1), max(t.MaxTimeoutSec, 1),
		max(t.WarmPoolSize, 0), t.IsShared, t.OwnerID,
	))
}

func (s *Store) DeleteSandboxTemplate(ctx context.Context, atespace, name string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM sandbox_templates WHERE atespace=$1 AND name=$2`, defaultStr(atespace, "default"), name)
}

const sandboxExecutionCols = `exec_id, atespace, caller_id, end_user_id, idempotency_key, template_name, command_json, workdir, status, exit_code, output, error_message, storage_id, storage_key, storage_mode, commit_policy, commit_status, commit_error, base_version, committed_version, sandbox_task, artifacts_json, started_at, finished_at, created_at, updated_at`

func scanSandboxExecution(sc rowScanner) (domain.SandboxExecution, error) {
	var e domain.SandboxExecution
	var cmdRaw, artRaw []byte
	var exitCode sql.NullInt32
	var startedAt, finishedAt sql.NullTime
	err := sc.Scan(
		&e.ExecID, &e.Atespace, &e.CallerID, &e.EndUserID, &e.IdempotencyKey, &e.Template,
		&cmdRaw, &e.Workdir, &e.Status, &exitCode, &e.Output, &e.Error,
		&e.StorageID, &e.StorageKey, &e.StorageMode, &e.CommitPolicy, &e.CommitStatus, &e.CommitError,
		&e.BaseVersion, &e.CommittedVersion, &e.SandboxTask, &artRaw,
		&startedAt, &finishedAt, &e.CreatedAt, &e.UpdatedAt,
	)
	if err == nil {
		unmarshalSlice(cmdRaw, &e.Command)
		var arts []protocol.ArtifactInfo
		unmarshalJSON(artRaw, &arts)
		e.Artifacts = arts
		if exitCode.Valid {
			v := int(exitCode.Int32)
			e.ExitCode = &v
		}
		if startedAt.Valid {
			t := startedAt.Time.UTC()
			e.StartedAt = &t
		}
		if finishedAt.Valid {
			t := finishedAt.Time.UTC()
			e.FinishedAt = &t
			base := e.CreatedAt
			if e.StartedAt != nil && !e.StartedAt.IsZero() {
				base = *e.StartedAt
			}
			if !base.IsZero() {
				if d := t.Sub(base).Milliseconds(); d > 0 {
					e.DurationMs = d
				}
			}
		}
	}
	return e, err
}

func (s *Store) CreateSandboxExecution(ctx context.Context, e domain.SandboxExecution) (domain.SandboxExecution, error) {
	artBytes := mustJSONSlice(e.Artifacts)
	return scanSandboxExecution(s.db.QueryRowContext(ctx, `INSERT INTO sandbox_executions (
			exec_id, atespace, caller_id, end_user_id, idempotency_key, template_name, command_json, workdir,
			status, exit_code, output, error_message, storage_id, storage_key, storage_mode,
			commit_policy, commit_status, commit_error, base_version, committed_version,
			sandbox_task, artifacts_json, started_at, finished_at, created_at, updated_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,NOW(),NOW()
		) RETURNING `+sandboxExecutionCols,
		e.ExecID, defaultStr(e.Atespace, "default"), e.CallerID, e.EndUserID, sanitizePGText(e.IdempotencyKey), e.Template,
		mustJSONSlice(e.Command), sanitizePGText(e.Workdir), defaultStr(e.Status, domain.SandboxExecQueued), e.ExitCode,
		sanitizePGText(e.Output), sanitizePGText(e.Error), e.StorageID, e.StorageKey, e.StorageMode,
		e.CommitPolicy, e.CommitStatus, sanitizePGText(e.CommitError), e.BaseVersion, e.CommittedVersion,
		e.SandboxTask, artBytes, e.StartedAt, e.FinishedAt,
	))
}

func (s *Store) GetSandboxExecution(ctx context.Context, execID string) (*domain.SandboxExecution, error) {
	return queryOne(ctx, s.db, `SELECT `+sandboxExecutionCols+` FROM sandbox_executions WHERE exec_id=$1`, scanSandboxExecution, execID)
}

func (s *Store) GetSandboxExecutionByIdempotencyKey(ctx context.Context, atespace, callerID, endUserID, key string) (*domain.SandboxExecution, error) {
	if key == "" {
		return nil, nil
	}
	return queryOne(ctx, s.db, `SELECT `+sandboxExecutionCols+` FROM sandbox_executions
		WHERE atespace=$1 AND caller_id=$2 AND end_user_id=$3 AND idempotency_key=$4`,
		scanSandboxExecution, defaultStr(atespace, "default"), callerID, endUserID, key)
}

func (s *Store) ListSandboxExecutions(ctx context.Context, atespace, callerID, endUserID string, limit int) ([]domain.SandboxExecution, error) {
	ns := defaultStr(atespace, "default")
	lim := clampLimit(limit, 30, 200)
	return queryAll(ctx, s.db, `SELECT `+sandboxExecutionCols+` FROM sandbox_executions
		WHERE atespace=$1 AND ($2='' OR caller_id=$2) AND ($3='*' OR end_user_id=$3)
		ORDER BY created_at DESC LIMIT $4`, scanSandboxExecution, ns, callerID, endUserID, lim)
}

func (s *Store) ListActiveSandboxExecutionTasks(ctx context.Context, atespace string) ([]string, error) {
	ns := defaultStr(atespace, "default")
	return queryAll(ctx, s.db, `SELECT DISTINCT sandbox_task FROM sandbox_executions
		WHERE atespace=$1 AND status IN ('queued','running') AND sandbox_task <> ''`,
		func(sc rowScanner) (string, error) {
			var task string
			return task, sc.Scan(&task)
		}, ns)
}

func (s *Store) UpdateSandboxExecution(ctx context.Context, e domain.SandboxExecution) error {
	artBytes := mustJSONSlice(e.Artifacts)
	if len(artBytes) == 0 {
		artBytes = []byte("[]")
	}
	return s.exec(ctx, `UPDATE sandbox_executions SET
			status=$2, exit_code=$3, output=$4, error_message=$5,
			commit_status=$6, commit_error=$7, base_version=$8, committed_version=$9,
			sandbox_task=$10, artifacts_json=$11, started_at=$12, finished_at=$13, updated_at=NOW()
		WHERE exec_id=$1`,
		e.ExecID, e.Status, e.ExitCode, sanitizePGText(e.Output), sanitizePGText(e.Error),
		e.CommitStatus, sanitizePGText(e.CommitError), e.BaseVersion, e.CommittedVersion,
		e.SandboxTask, artBytes, e.StartedAt, e.FinishedAt,
	)
}

const sandboxPolicyCols = `atespace, ephemeral_idle_seconds, persistent_idle_seconds, storage_warm_idle_seconds, default_warm_pool_size, updated_at`

func scanSandboxPolicy(sc rowScanner) (domain.SandboxPolicyRecord, error) {
	var p domain.SandboxPolicyRecord
	var warmPool sql.NullInt32
	err := sc.Scan(&p.Atespace, &p.EphemeralIdleSeconds, &p.PersistentIdleSeconds, &p.StorageWarmIdleSeconds, &warmPool, &p.UpdatedAt)
	if err == nil && warmPool.Valid {
		v := int(warmPool.Int32)
		p.DefaultWarmPoolSize = &v
	}
	return p, err
}

func (s *Store) GetSandboxPolicy(ctx context.Context, atespace string) (*domain.SandboxPolicyRecord, error) {
	return queryOne(ctx, s.db, `SELECT `+sandboxPolicyCols+` FROM sandbox_policies WHERE atespace=$1`, scanSandboxPolicy, defaultStr(atespace, "default"))
}

func (s *Store) ListSandboxPolicies(ctx context.Context) ([]domain.SandboxPolicyRecord, error) {
	return queryAll(ctx, s.db, `SELECT `+sandboxPolicyCols+` FROM sandbox_policies ORDER BY atespace ASC`, scanSandboxPolicy)
}

func (s *Store) UpsertSandboxPolicy(ctx context.Context, p domain.SandboxPolicyRecord) (domain.SandboxPolicyRecord, error) {
	ns := defaultStr(p.Atespace, "default")
	var warmPool any
	if p.DefaultWarmPoolSize != nil {
		warmPool = *p.DefaultWarmPoolSize
	}
	return scanSandboxPolicy(s.db.QueryRowContext(ctx, `INSERT INTO sandbox_policies (
			atespace, ephemeral_idle_seconds, persistent_idle_seconds, storage_warm_idle_seconds, default_warm_pool_size, updated_at
		) VALUES ($1,$2,$3,$4,$5,NOW())
		ON CONFLICT (atespace) DO UPDATE SET
			ephemeral_idle_seconds=EXCLUDED.ephemeral_idle_seconds,
			persistent_idle_seconds=EXCLUDED.persistent_idle_seconds,
			storage_warm_idle_seconds=EXCLUDED.storage_warm_idle_seconds,
			default_warm_pool_size=EXCLUDED.default_warm_pool_size,
			updated_at=NOW()
		RETURNING `+sandboxPolicyCols,
		ns, max(p.EphemeralIdleSeconds, 0), max(p.PersistentIdleSeconds, 0), max(p.StorageWarmIdleSeconds, 0), warmPool,
	))
}

func (s *Store) DeleteSandboxPolicy(ctx context.Context, atespace string) error {
	return s.exec(ctx, `DELETE FROM sandbox_policies WHERE atespace=$1`, defaultStr(atespace, "default"))
}
