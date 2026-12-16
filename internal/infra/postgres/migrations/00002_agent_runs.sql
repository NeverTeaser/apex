-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS agent_runs (
    id             TEXT PRIMARY KEY,
    atespace       TEXT NOT NULL DEFAULT 'default',
    task_name      TEXT NOT NULL,
    team_id        TEXT NOT NULL DEFAULT '',
    runner         TEXT NOT NULL DEFAULT '',
    prompt         TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'running',
    content        TEXT NOT NULL DEFAULT '',
    steps_json     JSONB NOT NULL DEFAULT '[]'::jsonb,
    artifacts_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    session_id     TEXT NOT NULL DEFAULT '',
    error_message  TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at    TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_agent_runs_task
    ON agent_runs (atespace, task_name, created_at DESC);

CREATE TABLE IF NOT EXISTS run_events (
    id         BIGSERIAL PRIMARY KEY,
    run_id     TEXT NOT NULL,
    seq        INTEGER NOT NULL,
    event_type TEXT NOT NULL,
    payload    JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (run_id, seq)
);

CREATE INDEX IF NOT EXISTS idx_run_events_lookup
    ON run_events (run_id, seq ASC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS run_events;
DROP TABLE IF EXISTS agent_runs;
-- +goose StatementEnd
