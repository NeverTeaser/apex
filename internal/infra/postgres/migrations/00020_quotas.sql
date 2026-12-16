-- +goose Up
CREATE TABLE IF NOT EXISTS tenant_quotas (
    tenant_id           TEXT PRIMARY KEY,
    rpm_limit           INT NOT NULL DEFAULT 0,
    max_concurrent_runs INT NOT NULL DEFAULT 0,
    max_running_tasks   INT NOT NULL DEFAULT 0,
    daily_token_limit   BIGINT NOT NULL DEFAULT 0,
    daily_cost_limit    DOUBLE PRECISION NOT NULL DEFAULT 0,
    monthly_cost_limit  DOUBLE PRECISION NOT NULL DEFAULT 0,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS tenant_quotas;
