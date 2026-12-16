-- +goose Up
ALTER TABLE agent_runs
    ADD COLUMN IF NOT EXISTS callback_url          TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS callback_secret       TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS callback_headers_json JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE TABLE IF NOT EXISTS webhooks (
    id             TEXT PRIMARY KEY,
    tenant_id      TEXT NOT NULL DEFAULT 'default',
    name           TEXT NOT NULL,
    task_name      TEXT NOT NULL DEFAULT '*',
    url            TEXT NOT NULL,
    secret         TEXT NOT NULL DEFAULT '',
    events_json    JSONB NOT NULL DEFAULT '["run.completed","run.failed","run.canceled"]'::jsonb,
    headers_json   JSONB NOT NULL DEFAULT '{}'::jsonb,
    enabled        BOOLEAN NOT NULL DEFAULT TRUE,
    owner_id       TEXT NOT NULL DEFAULT '',
    owner_username TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_webhooks_tenant
    ON webhooks (tenant_id, enabled, created_at DESC);

CREATE TABLE IF NOT EXISTS webhook_deliveries (
    id            TEXT PRIMARY KEY,
    tenant_id     TEXT NOT NULL DEFAULT 'default',
    webhook_id    TEXT NOT NULL DEFAULT '',
    run_id        TEXT NOT NULL DEFAULT '',
    task_name     TEXT NOT NULL DEFAULT '',
    event         TEXT NOT NULL,
    url           TEXT NOT NULL,
    status        TEXT NOT NULL,
    http_status   INT NOT NULL DEFAULT 0,
    attempts      INT NOT NULL DEFAULT 1,
    response_body TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    duration_ms   BIGINT NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_tenant
    ON webhook_deliveries (tenant_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_run
    ON webhook_deliveries (run_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS webhook_deliveries;
DROP TABLE IF EXISTS webhooks;
ALTER TABLE agent_runs
    DROP COLUMN IF EXISTS callback_headers_json,
    DROP COLUMN IF EXISTS callback_secret,
    DROP COLUMN IF EXISTS callback_url;
