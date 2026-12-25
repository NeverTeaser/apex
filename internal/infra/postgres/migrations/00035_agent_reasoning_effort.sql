-- +goose Up
ALTER TABLE harness_agents
    ADD COLUMN IF NOT EXISTS reasoning_effort TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE harness_agents
    DROP COLUMN IF EXISTS reasoning_effort;
