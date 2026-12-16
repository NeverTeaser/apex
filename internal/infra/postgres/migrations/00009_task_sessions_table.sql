-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS task_sessions (
    atespace   TEXT NOT NULL DEFAULT 'default',
    task_name  TEXT NOT NULL,
    session_id TEXT NOT NULL,
    title      TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (atespace, task_name, session_id)
);

CREATE INDEX IF NOT EXISTS idx_task_sessions_lookup
    ON task_sessions (atespace, task_name, updated_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS task_sessions;
-- +goose StatementEnd
