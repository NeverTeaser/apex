-- +goose Up
-- +goose StatementBegin
ALTER TABLE model_configs
    ADD COLUMN IF NOT EXISTS owner_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS owner_username TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS is_shared BOOLEAN NOT NULL DEFAULT TRUE;

CREATE INDEX IF NOT EXISTS idx_model_configs_owner
    ON model_configs (owner_id, is_shared);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_model_configs_owner;
ALTER TABLE model_configs
    DROP COLUMN IF EXISTS is_shared,
    DROP COLUMN IF EXISTS owner_username,
    DROP COLUMN IF EXISTS owner_id;
-- +goose StatementEnd
