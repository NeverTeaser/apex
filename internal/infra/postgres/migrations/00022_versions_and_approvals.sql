-- +goose Up
CREATE TABLE IF NOT EXISTS tool_approvals (
    id              TEXT PRIMARY KEY,
    run_id          TEXT NOT NULL,
    atespace        TEXT NOT NULL DEFAULT 'default',
    task_name       TEXT NOT NULL,
    smart_agent_id  TEXT NOT NULL DEFAULT '',
    tool_name       TEXT NOT NULL,
    tool_input      TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'pending',
    decision_by     TEXT NOT NULL DEFAULT '',
    decision_reason TEXT NOT NULL DEFAULT '',
    expires_at      TIMESTAMPTZ NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    decided_at      TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_tool_approvals_tenant_status
    ON tool_approvals (atespace, status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_tool_approvals_run
    ON tool_approvals (run_id, created_at DESC);

CREATE TABLE IF NOT EXISTS smart_agent_versions (
    agent_id      TEXT NOT NULL,
    version       BIGINT NOT NULL,
    snapshot_json JSONB NOT NULL,
    edited_by     TEXT NOT NULL DEFAULT '',
    change_note   TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (agent_id, version)
);

CREATE INDEX IF NOT EXISTS idx_smart_agent_versions_agent
    ON smart_agent_versions (agent_id, version DESC);

CREATE TABLE IF NOT EXISTS agent_approval_policies (
    agent_id            TEXT PRIMARY KEY,
    approval_tools_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS agent_approval_policies;
DROP TABLE IF EXISTS smart_agent_versions;
DROP TABLE IF EXISTS tool_approvals;
