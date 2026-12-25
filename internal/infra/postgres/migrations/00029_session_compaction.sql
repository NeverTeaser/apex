-- +goose Up
-- +goose StatementBegin
ALTER TABLE task_sessions
    ADD COLUMN IF NOT EXISTS compaction_summary TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS compacted_before   TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS compaction_count   INT NOT NULL DEFAULT 0;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE task_sessions
    DROP COLUMN IF EXISTS compaction_count,
    DROP COLUMN IF EXISTS compacted_before,
    DROP COLUMN IF EXISTS compaction_summary;
-- +goose StatementEnd
