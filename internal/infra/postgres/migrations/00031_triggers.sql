-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS agent_triggers (
    id                    TEXT PRIMARY KEY,
    atespace              TEXT NOT NULL DEFAULT 'default',
    name                  TEXT NOT NULL,
    kind                  TEXT NOT NULL DEFAULT 'cron',
    task_name             TEXT NOT NULL,
    workspace_name        TEXT NOT NULL DEFAULT '',
    env_profile_ids_json  JSONB NOT NULL DEFAULT '[]'::jsonb,
    session_policy        TEXT NOT NULL DEFAULT 'per_run',
    fixed_session_id      TEXT NOT NULL DEFAULT '',
    cron_expr             TEXT NOT NULL DEFAULT '',
    timezone              TEXT NOT NULL DEFAULT 'UTC',
    prompt_template       TEXT NOT NULL DEFAULT '',
    secret                TEXT NOT NULL DEFAULT '',
    config_json           JSONB NOT NULL DEFAULT '{}'::jsonb,
    enabled               BOOLEAN NOT NULL DEFAULT TRUE,
    next_run_at           TIMESTAMPTZ,
    last_run_at           TIMESTAMPTZ,
    last_run_id           TEXT NOT NULL DEFAULT '',
    last_status           TEXT NOT NULL DEFAULT '',
    last_error            TEXT NOT NULL DEFAULT '',
    consecutive_failures  INT NOT NULL DEFAULT 0,
    owner_id              TEXT NOT NULL DEFAULT '',
    owner_username        TEXT NOT NULL DEFAULT '',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agent_triggers_atespace
    ON agent_triggers (atespace, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_agent_triggers_due_cron
    ON agent_triggers (next_run_at ASC)
    WHERE enabled = TRUE AND kind = 'cron' AND next_run_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS trigger_deliveries (
    id            TEXT PRIMARY KEY,
    trigger_id    TEXT NOT NULL,
    atespace      TEXT NOT NULL DEFAULT 'default',
    kind          TEXT NOT NULL DEFAULT '',
    event_summary TEXT NOT NULL DEFAULT '',
    session_id    TEXT NOT NULL DEFAULT '',
    run_id        TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'triggered',
    error_message TEXT NOT NULL DEFAULT '',
    duration_ms   BIGINT NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_trigger_deliveries_trigger
    ON trigger_deliveries (trigger_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_trigger_deliveries_atespace
    ON trigger_deliveries (atespace, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_trigger_deliveries_atespace;
DROP INDEX IF EXISTS idx_trigger_deliveries_trigger;
DROP TABLE IF EXISTS trigger_deliveries;
DROP INDEX IF EXISTS idx_agent_triggers_due_cron;
DROP INDEX IF EXISTS idx_agent_triggers_atespace;
DROP TABLE IF EXISTS agent_triggers;
-- +goose StatementEnd
