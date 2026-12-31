-- +goose Up
-- +goose StatementBegin
ALTER TABLE harness_agents
    ADD COLUMN IF NOT EXISTS snapshot_key        TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS snapshot_dirty      BOOLEAN     NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS snapshot_updated_at TIMESTAMPTZ;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE harness_agents
    DROP COLUMN IF EXISTS snapshot_updated_at,
    DROP COLUMN IF EXISTS snapshot_dirty,
    DROP COLUMN IF EXISTS snapshot_key;
-- +goose StatementEnd
