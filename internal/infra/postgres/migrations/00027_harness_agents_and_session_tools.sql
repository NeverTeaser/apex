-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS harness_agents (
    id                   TEXT PRIMARY KEY,
    atespace             TEXT NOT NULL DEFAULT 'default',
    name                 TEXT NOT NULL,
    description          TEXT NOT NULL DEFAULT '',
    model_config_id      TEXT NOT NULL DEFAULT '',
    model                TEXT NOT NULL DEFAULT '',
    system_prompt        TEXT NOT NULL DEFAULT '',
    gateway_name         TEXT NOT NULL DEFAULT '',
    workspace_name       TEXT NOT NULL DEFAULT '',
    cpu                  TEXT NOT NULL DEFAULT '',
    memory               TEXT NOT NULL DEFAULT '',
    image                TEXT NOT NULL DEFAULT '',
    web_search           BOOLEAN NOT NULL DEFAULT FALSE,
    collab_enabled       BOOLEAN NOT NULL DEFAULT FALSE,
    collab_targets_json  JSONB NOT NULL DEFAULT '[]'::jsonb,
    tool_mode            TEXT NOT NULL DEFAULT 'default',
    enabled_tools_json   JSONB NOT NULL DEFAULT '[]'::jsonb,
    skill_ids_json       JSONB NOT NULL DEFAULT '[]'::jsonb,
    mcp_bindings_json    JSONB NOT NULL DEFAULT '[]'::jsonb,
    approval_tools_json  JSONB NOT NULL DEFAULT '[]'::jsonb,
    env_json             JSONB NOT NULL DEFAULT '{}'::jsonb,
    sandbox_task_name    TEXT NOT NULL DEFAULT '',
    sandbox_state        TEXT NOT NULL DEFAULT 'none',
    sandbox_last_used_at TIMESTAMPTZ,
    max_steps            INT NOT NULL DEFAULT 30,
    context_max_turns    INT NOT NULL DEFAULT 30,
    config_version       BIGINT NOT NULL DEFAULT 1,
    owner_id             TEXT NOT NULL DEFAULT '',
    owner_username       TEXT NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_harness_agents_atespace_name
    ON harness_agents (atespace, name);

CREATE INDEX IF NOT EXISTS idx_harness_agents_atespace_updated
    ON harness_agents (atespace, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_harness_agents_owner
    ON harness_agents (owner_id, atespace)
    WHERE owner_id <> '';

CREATE INDEX IF NOT EXISTS idx_harness_agents_model_config
    ON harness_agents (model_config_id)
    WHERE model_config_id <> '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_harness_agents_sandbox_task
    ON harness_agents (atespace, sandbox_task_name)
    WHERE sandbox_task_name <> '';

CREATE INDEX IF NOT EXISTS idx_harness_agents_active_sandbox
    ON harness_agents (sandbox_last_used_at ASC)
    WHERE sandbox_task_name <> '' AND sandbox_state IN ('starting', 'running');

ALTER TABLE task_sessions
    ADD COLUMN IF NOT EXISTS skill_ids_json       JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS mcp_bindings_json    JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS system_prompt        TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS model_config_id      TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS sandbox_task_name    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS sandbox_last_used_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_task_sessions_tenant_updated
    ON task_sessions (atespace, updated_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS idx_task_sessions_sandbox_task
    ON task_sessions (atespace, sandbox_task_name)
    WHERE sandbox_task_name <> '';

CREATE INDEX IF NOT EXISTS idx_task_sessions_active_sandbox
    ON task_sessions (sandbox_last_used_at ASC)
    WHERE sandbox_task_name <> '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_task_sessions_active_sandbox;
DROP INDEX IF EXISTS idx_task_sessions_sandbox_task;
DROP INDEX IF EXISTS idx_task_sessions_tenant_updated;

ALTER TABLE task_sessions
    DROP COLUMN IF EXISTS sandbox_last_used_at,
    DROP COLUMN IF EXISTS sandbox_task_name,
    DROP COLUMN IF EXISTS model_config_id,
    DROP COLUMN IF EXISTS system_prompt,
    DROP COLUMN IF EXISTS mcp_bindings_json,
    DROP COLUMN IF EXISTS skill_ids_json;

DROP TABLE IF EXISTS harness_agents;
-- +goose StatementEnd
