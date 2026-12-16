-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS tenants (
    id          TEXT PRIMARY KEY,
    slug        TEXT NOT NULL,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    is_default  BOOLEAN NOT NULL DEFAULT FALSE,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_tenants_slug_lower
    ON tenants (LOWER(slug));

INSERT INTO tenants (id, slug, name, description, is_default, created_by)
VALUES ('default', 'default', '默认空间', '平台默认租户空间（绑定 AX default Atespace）', TRUE, 'system')
ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS tenant_members (
    tenant_id  TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       TEXT NOT NULL DEFAULT 'developer',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_tenant_members_user
    ON tenant_members (user_id);

-- Tenant scoping for templates, models, and scoped API keys
ALTER TABLE agent_templates
    ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS is_shared BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS idx_agent_templates_tenant
    ON agent_templates (tenant_id, is_shared);

ALTER TABLE model_configs
    ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_model_configs_tenant
    ON model_configs (tenant_id, is_shared);

ALTER TABLE api_keys
    ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS allowed_agents_json JSONB NOT NULL DEFAULT '["*"]'::jsonb;

CREATE INDEX IF NOT EXISTS idx_api_keys_tenant
    ON api_keys (tenant_id);

CREATE INDEX IF NOT EXISTS idx_agent_teams_atespace
    ON agent_teams (atespace);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_agent_teams_atespace;
DROP INDEX IF EXISTS idx_api_keys_tenant;
ALTER TABLE api_keys DROP COLUMN IF EXISTS allowed_agents_json, DROP COLUMN IF EXISTS tenant_id;
DROP INDEX IF EXISTS idx_model_configs_tenant;
ALTER TABLE model_configs DROP COLUMN IF EXISTS tenant_id;
DROP INDEX IF EXISTS idx_agent_templates_tenant;
ALTER TABLE agent_templates DROP COLUMN IF EXISTS is_shared, DROP COLUMN IF EXISTS tenant_id;
DROP TABLE IF EXISTS tenant_members;
DROP TABLE IF EXISTS tenants;
-- +goose StatementEnd
