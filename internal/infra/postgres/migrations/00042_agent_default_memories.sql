-- +goose Up
-- +goose StatementBegin
ALTER TABLE harness_agents
    ADD COLUMN IF NOT EXISTS memory_ids_json JSONB NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE storage_spaces
    ADD COLUMN IF NOT EXISTS recovery_state        TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS recovery_sandbox_task TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS recovery_error        TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_sandbox_executions_status_updated
    ON sandbox_executions (status, updated_at);

DROP INDEX IF EXISTS idx_storage_entries_ver;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_sandbox_executions_status_updated;

ALTER TABLE storage_spaces
    DROP COLUMN IF EXISTS recovery_error,
    DROP COLUMN IF EXISTS recovery_sandbox_task,
    DROP COLUMN IF EXISTS recovery_state;

ALTER TABLE harness_agents
    DROP COLUMN IF EXISTS memory_ids_json;
-- +goose StatementEnd
