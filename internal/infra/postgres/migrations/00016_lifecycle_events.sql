-- +goose Up
CREATE TABLE lifecycle_events (
    id BIGSERIAL PRIMARY KEY,
    atespace TEXT NOT NULL,
    task_name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('agent_start', 'session_create')),
    source TEXT NOT NULL,
    session_id TEXT NOT NULL DEFAULT '',
    caller_name TEXT NOT NULL DEFAULT '',
    runner TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ,
    failure TEXT NOT NULL DEFAULT '',
    retired_at TIMESTAMPTZ
);

CREATE INDEX lifecycle_tenant_time ON lifecycle_events (atespace, started_at DESC);
CREATE INDEX lifecycle_task_time ON lifecycle_events (atespace, task_name, started_at DESC);
CREATE UNIQUE INDEX lifecycle_pending_start ON lifecycle_events (atespace, task_name)
    WHERE kind = 'agent_start' AND finished_at IS NULL;
CREATE UNIQUE INDEX lifecycle_current_session ON lifecycle_events (atespace, task_name, session_id)
    WHERE kind = 'session_create' AND retired_at IS NULL;

-- Older implicit sessions have no explicit creation timestamp. Keep the
-- earliest evidence separate from instrumented creations.
INSERT INTO lifecycle_events (atespace, task_name, session_id, kind, source, started_at, finished_at)
SELECT atespace, task_name, COALESCE(NULLIF(session_id, ''), 'default'),
       'session_create', 'historical', MIN(created_at), MIN(created_at)
FROM (
    SELECT atespace, task_name, session_id, created_at FROM task_sessions
    UNION ALL
    SELECT atespace, task_name, session_id, created_at FROM task_transcripts
    UNION ALL
    SELECT atespace, task_name, session_id, created_at FROM agent_runs
) history
GROUP BY atespace, task_name, COALESCE(NULLIF(session_id, ''), 'default');

-- +goose Down
DROP TABLE lifecycle_events;
