-- +goose Up
ALTER TABLE agent_teams
    ADD COLUMN IF NOT EXISTS roster_json JSONB NOT NULL DEFAULT '[]'::jsonb;

-- +goose Down
ALTER TABLE agent_teams
    DROP COLUMN IF EXISTS roster_json;
