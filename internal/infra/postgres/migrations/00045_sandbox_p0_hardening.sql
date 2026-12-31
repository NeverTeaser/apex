-- +goose Up
-- +goose StatementBegin
ALTER TABLE storage_upload_receipts
    ADD COLUMN IF NOT EXISTS size_bytes BIGINT NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_storage_spaces_recovery_task
    ON storage_spaces (recovery_sandbox_task)
    WHERE recovery_sandbox_task <> '';

CREATE INDEX IF NOT EXISTS idx_sandbox_executions_active_task
    ON sandbox_executions (atespace, sandbox_task)
    WHERE status IN ('queued', 'running') AND sandbox_task <> '';

CREATE INDEX IF NOT EXISTS idx_storage_entries_ver_sha
    ON storage_entries (storage_id, version, sha256);

ALTER TABLE task_sessions
    ADD COLUMN IF NOT EXISTS sandbox_state TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS sandbox_ref_updated_at TIMESTAMPTZ;

ALTER TABLE harness_agents
    ADD COLUMN IF NOT EXISTS sandbox_ref_updated_at TIMESTAMPTZ;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE harness_agents
    DROP COLUMN IF EXISTS sandbox_ref_updated_at;

ALTER TABLE task_sessions
    DROP COLUMN IF EXISTS sandbox_ref_updated_at,
    DROP COLUMN IF EXISTS sandbox_state;

DROP INDEX IF EXISTS idx_storage_entries_ver_sha;
DROP INDEX IF EXISTS idx_sandbox_executions_active_task;
DROP INDEX IF EXISTS idx_storage_spaces_recovery_task;

ALTER TABLE storage_upload_receipts
    DROP COLUMN IF EXISTS size_bytes;
-- +goose StatementEnd
