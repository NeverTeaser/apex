-- +goose Up
-- +goose StatementBegin
ALTER TABLE task_transcripts
    ADD COLUMN IF NOT EXISTS messages_json JSONB NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE agent_runs
    ADD COLUMN IF NOT EXISTS messages_json JSONB NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE task_sessions
    ADD COLUMN IF NOT EXISTS sandbox_lease_gen      BIGINT  NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS sandbox_active_refs    INT     NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS sandbox_active_jobs    INT     NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS sandbox_startup_done   BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS sandbox_recovery_state TEXT    NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS sandbox_recovery_error TEXT    NOT NULL DEFAULT '';

ALTER TABLE harness_agents
    ADD COLUMN IF NOT EXISTS sandbox_lease_gen      BIGINT  NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS sandbox_active_refs    INT     NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS sandbox_active_jobs    INT     NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS sandbox_startup_done   BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS sandbox_recovery_state TEXT    NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS sandbox_recovery_error TEXT    NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE harness_agents
    DROP COLUMN IF EXISTS sandbox_recovery_error,
    DROP COLUMN IF EXISTS sandbox_recovery_state,
    DROP COLUMN IF EXISTS sandbox_startup_done,
    DROP COLUMN IF EXISTS sandbox_active_jobs,
    DROP COLUMN IF EXISTS sandbox_active_refs,
    DROP COLUMN IF EXISTS sandbox_lease_gen;

ALTER TABLE task_sessions
    DROP COLUMN IF EXISTS sandbox_recovery_error,
    DROP COLUMN IF EXISTS sandbox_recovery_state,
    DROP COLUMN IF EXISTS sandbox_startup_done,
    DROP COLUMN IF EXISTS sandbox_active_jobs,
    DROP COLUMN IF EXISTS sandbox_active_refs,
    DROP COLUMN IF EXISTS sandbox_lease_gen;

ALTER TABLE agent_runs
    DROP COLUMN IF EXISTS messages_json;

ALTER TABLE task_transcripts
    DROP COLUMN IF EXISTS messages_json;
-- +goose StatementEnd
