-- +goose Up
-- +goose StatementBegin
ALTER TABLE task_transcripts
    ADD COLUMN IF NOT EXISTS session_id TEXT NOT NULL DEFAULT 'default';

CREATE INDEX IF NOT EXISTS idx_task_transcripts_session
    ON task_transcripts (atespace, task_name, session_id, id ASC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_task_transcripts_session;
ALTER TABLE task_transcripts DROP COLUMN IF EXISTS session_id;
-- +goose StatementEnd
