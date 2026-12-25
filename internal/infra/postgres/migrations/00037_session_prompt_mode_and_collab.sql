-- +goose Up
ALTER TABLE task_sessions
    ADD COLUMN IF NOT EXISTS system_prompt_mode TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS collab_enabled BOOLEAN,
    ADD COLUMN IF NOT EXISTS collab_allowed_agents_json JSONB NOT NULL DEFAULT '[]'::jsonb;

-- +goose Down
ALTER TABLE task_sessions
    DROP COLUMN IF EXISTS collab_allowed_agents_json,
    DROP COLUMN IF EXISTS collab_enabled,
    DROP COLUMN IF EXISTS system_prompt_mode;
