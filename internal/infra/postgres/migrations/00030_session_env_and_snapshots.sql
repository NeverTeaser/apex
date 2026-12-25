-- +goose Up
-- +goose StatementBegin
ALTER TABLE user_workspaces
    ADD COLUMN IF NOT EXISTS startup_script       TEXT  NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS env_profile_ids_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS mounts_json          JSONB NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE task_sessions
    ADD COLUMN IF NOT EXISTS workspace_name       TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS sandbox_isolation    TEXT        NOT NULL DEFAULT 'session',
    ADD COLUMN IF NOT EXISTS snapshot_key         TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS snapshot_size        BIGINT      NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS snapshot_sha256      TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS snapshot_dirty       BOOLEAN     NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS snapshot_updated_at  TIMESTAMPTZ;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE task_sessions
    DROP COLUMN IF EXISTS snapshot_updated_at,
    DROP COLUMN IF EXISTS snapshot_dirty,
    DROP COLUMN IF EXISTS snapshot_sha256,
    DROP COLUMN IF EXISTS snapshot_size,
    DROP COLUMN IF EXISTS snapshot_key,
    DROP COLUMN IF EXISTS sandbox_isolation,
    DROP COLUMN IF EXISTS workspace_name;

ALTER TABLE user_workspaces
    DROP COLUMN IF EXISTS mounts_json,
    DROP COLUMN IF EXISTS env_profile_ids_json,
    DROP COLUMN IF EXISTS startup_script;
-- +goose StatementEnd
