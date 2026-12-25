-- +goose Up
-- +goose StatementBegin
ALTER TABLE harness_agents
    ADD COLUMN IF NOT EXISTS tool_permissions_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS mcp_json              TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE harness_agents
    DROP COLUMN IF EXISTS mcp_json,
    DROP COLUMN IF EXISTS tool_permissions_json;
-- +goose StatementEnd
