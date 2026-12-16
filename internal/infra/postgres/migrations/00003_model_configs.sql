-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS model_configs (
    id             TEXT PRIMARY KEY,
    name           TEXT NOT NULL,
    api_protocol   TEXT NOT NULL DEFAULT 'openai-completions',
    base_url       TEXT NOT NULL,
    model_id       TEXT NOT NULL,
    gateway_name   TEXT NOT NULL DEFAULT 'platform-ai-gw',
    secret_name    TEXT NOT NULL DEFAULT '',
    header_name    TEXT NOT NULL DEFAULT 'Authorization',
    header_prefix  TEXT NOT NULL DEFAULT 'Bearer ',
    context_window INTEGER NOT NULL DEFAULT 131072,
    max_tokens     INTEGER NOT NULL DEFAULT 16384,
    reasoning      BOOLEAN NOT NULL DEFAULT TRUE,
    is_default     BOOLEAN NOT NULL DEFAULT FALSE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE agent_teams
    ADD COLUMN IF NOT EXISTS model_config_id TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE agent_teams DROP COLUMN IF EXISTS model_config_id;
DROP TABLE IF EXISTS model_configs;
-- +goose StatementEnd
