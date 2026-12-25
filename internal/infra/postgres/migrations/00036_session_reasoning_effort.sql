-- +goose Up
ALTER TABLE task_sessions
    ADD COLUMN IF NOT EXISTS reasoning_effort TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE task_sessions
    DROP COLUMN IF EXISTS reasoning_effort;
