-- +goose Up
CREATE TABLE IF NOT EXISTS skills (
    id             TEXT PRIMARY KEY,
    tenant_id      TEXT NOT NULL DEFAULT 'default',
    slug           TEXT NOT NULL,
    name           TEXT NOT NULL,
    description    TEXT NOT NULL DEFAULT '',
    category       TEXT NOT NULL DEFAULT 'general',
    content        TEXT NOT NULL DEFAULT '',
    source_type    TEXT NOT NULL DEFAULT 'local', -- "local", "skillhub", "git"
    external_id    TEXT NOT NULL DEFAULT '',
    source_url     TEXT NOT NULL DEFAULT '',
    bundle_url     TEXT NOT NULL DEFAULT '',
    version        TEXT NOT NULL DEFAULT '1.0.0',
    synced_at      TIMESTAMPTZ,
    is_shared      BOOLEAN NOT NULL DEFAULT FALSE,
    owner_id       TEXT NOT NULL DEFAULT '',
    owner_username TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_skills_tenant
    ON skills (tenant_id, is_shared, updated_at DESC);

CREATE TABLE IF NOT EXISTS mcp_servers (
    id                       TEXT PRIMARY KEY,
    tenant_id                TEXT NOT NULL DEFAULT 'default',
    slug                     TEXT NOT NULL,
    name                     TEXT NOT NULL,
    description              TEXT NOT NULL DEFAULT '',
    transport                TEXT NOT NULL DEFAULT 'http', -- "http", "sse", "stdio"
    endpoint                 TEXT NOT NULL DEFAULT '',
    command                  TEXT NOT NULL DEFAULT '',
    args_json                JSONB NOT NULL DEFAULT '[]'::jsonb,
    env_json                 JSONB NOT NULL DEFAULT '{}'::jsonb,
    headers_json             JSONB NOT NULL DEFAULT '{}'::jsonb,
    secret_name              TEXT NOT NULL DEFAULT '',
    auth_header_name         TEXT NOT NULL DEFAULT 'Authorization',
    auth_header_prefix       TEXT NOT NULL DEFAULT 'Bearer ',
    gateway_name             TEXT NOT NULL DEFAULT '',
    cached_tools_json        JSONB NOT NULL DEFAULT '[]'::jsonb,
    default_allowed_tools_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    source_type              TEXT NOT NULL DEFAULT 'local', -- "local", "skillhub"
    external_id              TEXT NOT NULL DEFAULT '',
    source_url               TEXT NOT NULL DEFAULT '',
    version                  TEXT NOT NULL DEFAULT '1.0.0',
    synced_at                TIMESTAMPTZ,
    is_shared                BOOLEAN NOT NULL DEFAULT FALSE,
    enabled                  BOOLEAN NOT NULL DEFAULT TRUE,
    owner_id                 TEXT NOT NULL DEFAULT '',
    owner_username           TEXT NOT NULL DEFAULT '',
    created_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_mcp_servers_tenant
    ON mcp_servers (tenant_id, enabled, updated_at DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_mcp_servers_tenant;
DROP TABLE IF EXISTS mcp_servers;
DROP INDEX IF EXISTS idx_skills_tenant;
DROP TABLE IF EXISTS skills;
