-- +goose Up
ALTER TABLE model_configs
    ADD COLUMN IF NOT EXISTS reasoning_effort TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE model_configs
    DROP COLUMN IF EXISTS reasoning_effort;
