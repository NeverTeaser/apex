-- +goose Up
ALTER TABLE model_configs
    ADD COLUMN IF NOT EXISTS web_search BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE model_configs
    DROP COLUMN IF EXISTS web_search;
