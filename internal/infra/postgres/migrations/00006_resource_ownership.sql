-- +goose Up
-- +goose StatementBegin
ALTER TABLE user_workspaces
    ADD COLUMN IF NOT EXISTS owner_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS owner_username TEXT NOT NULL DEFAULT '';

ALTER TABLE agent_teams
    ADD COLUMN IF NOT EXISTS owner_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS owner_username TEXT NOT NULL DEFAULT '';

ALTER TABLE agent_templates
    ADD COLUMN IF NOT EXISTS owner_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS owner_username TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS task_owners (
    atespace       TEXT NOT NULL DEFAULT 'default',
    task_name      TEXT NOT NULL,
    owner_id       TEXT NOT NULL DEFAULT '',
    owner_username TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (atespace, task_name)
);

CREATE INDEX IF NOT EXISTS idx_task_owners_owner
    ON task_owners (owner_id, atespace);

CREATE INDEX IF NOT EXISTS idx_user_workspaces_owner
    ON user_workspaces (owner_id, atespace);

CREATE INDEX IF NOT EXISTS idx_agent_teams_owner
    ON agent_teams (owner_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS task_owners;
ALTER TABLE agent_templates DROP COLUMN IF EXISTS owner_username, DROP COLUMN IF EXISTS owner_id;
ALTER TABLE agent_teams DROP COLUMN IF EXISTS owner_username, DROP COLUMN IF EXISTS owner_id;
ALTER TABLE user_workspaces DROP COLUMN IF EXISTS owner_username, DROP COLUMN IF EXISTS owner_id;
-- +goose StatementEnd
