-- +goose Up
-- +goose StatementBegin
ALTER TABLE user_workspaces
    ADD COLUMN IF NOT EXISTS upload_bundles_json JSONB NOT NULL DEFAULT '[]'::jsonb;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE user_workspaces
    DROP COLUMN IF EXISTS upload_bundles_json;
-- +goose StatementEnd
