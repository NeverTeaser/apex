-- +goose Up
CREATE TABLE IF NOT EXISTS env_profiles (
    id                 TEXT PRIMARY KEY,
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    name               TEXT NOT NULL,
    description        TEXT NOT NULL DEFAULT '',
    entries_json       JSONB NOT NULL DEFAULT '[]'::jsonb,
    auto_inject        BOOLEAN NOT NULL DEFAULT FALSE,
    target_runners_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    enabled            BOOLEAN NOT NULL DEFAULT TRUE,
    is_shared          BOOLEAN NOT NULL DEFAULT FALSE,
    owner_id           TEXT NOT NULL DEFAULT '',
    owner_username     TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_env_profiles_tenant
    ON env_profiles (tenant_id, is_shared, enabled, updated_at DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_env_profiles_tenant;
DROP TABLE IF EXISTS env_profiles;
