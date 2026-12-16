-- +goose Up
-- +goose StatementBegin
ALTER TABLE memory_dream_jobs
    ADD COLUMN IF NOT EXISTS target_memory_version BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS end_user_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_memory_dream_jobs_tenant_end_user
    ON memory_dream_jobs (tenant_id, end_user_id, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_memory_dream_jobs_tenant_end_user;

ALTER TABLE memory_dream_jobs
    DROP COLUMN IF EXISTS end_user_id,
    DROP COLUMN IF EXISTS target_memory_version;
-- +goose StatementEnd
