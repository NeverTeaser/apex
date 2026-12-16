-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS agent_templates (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL,
    badge             TEXT NOT NULL DEFAULT '',
    description       TEXT NOT NULL DEFAULT '',
    base_runner       TEXT NOT NULL DEFAULT 'cli-json',
    image             TEXT NOT NULL DEFAULT '',
    default_image     TEXT NOT NULL DEFAULT '',
    default_workspace TEXT NOT NULL DEFAULT '',
    default_model     TEXT NOT NULL DEFAULT '',
    command           TEXT NOT NULL DEFAULT '',
    system_prompt     TEXT NOT NULL DEFAULT '',
    mcp_json          TEXT NOT NULL DEFAULT '',
    skills_json       JSONB NOT NULL DEFAULT '[]'::jsonb,
    files_json        JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS user_workspaces (
    atespace            TEXT NOT NULL DEFAULT 'default',
    name                TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    gateway_name        TEXT NOT NULL DEFAULT '',
    base_runner         TEXT NOT NULL DEFAULT '',
    image               TEXT NOT NULL DEFAULT '',
    cpu_limit           TEXT NOT NULL DEFAULT '2',
    memory_limit        TEXT NOT NULL DEFAULT '2Gi',
    agents_md           TEXT NOT NULL DEFAULT '',
    git_repos_json      JSONB NOT NULL DEFAULT '[]'::jsonb,
    setup_commands_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    files_json          JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (atespace, name)
);

CREATE TABLE IF NOT EXISTS agent_teams (
    id                     TEXT PRIMARY KEY,
    name                   TEXT NOT NULL,
    description            TEXT NOT NULL DEFAULT '',
    atespace               TEXT NOT NULL DEFAULT 'default',
    gateway_name           TEXT NOT NULL DEFAULT '',
    workspace_name         TEXT NOT NULL DEFAULT '',
    workspace_path         TEXT NOT NULL DEFAULT '/workspace',
    leader_runner          TEXT NOT NULL DEFAULT 'omp',
    leader_task            TEXT NOT NULL DEFAULT '',
    leader_model           TEXT NOT NULL DEFAULT '',
    allowed_templates_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    max_subagents          INTEGER NOT NULL DEFAULT 4,
    max_calls              INTEGER NOT NULL DEFAULT 8,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS team_board_messages (
    id             TEXT PRIMARY KEY,
    team_id        TEXT NOT NULL,
    kind           TEXT NOT NULL DEFAULT 'note',
    sender         TEXT NOT NULL DEFAULT '',
    recipient      TEXT NOT NULL DEFAULT '',
    template       TEXT NOT NULL DEFAULT '',
    content        TEXT NOT NULL DEFAULT '',
    artifacts_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    duration_ms    BIGINT NOT NULL DEFAULT 0,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_team_board_team_time
    ON team_board_messages (team_id, created_at ASC);

CREATE TABLE IF NOT EXISTS task_transcripts (
    id             BIGSERIAL PRIMARY KEY,
    atespace       TEXT NOT NULL DEFAULT 'default',
    task_name      TEXT NOT NULL,
    role           TEXT NOT NULL,
    runner         TEXT NOT NULL DEFAULT '',
    content        TEXT NOT NULL DEFAULT '',
    steps_json     JSONB NOT NULL DEFAULT '[]'::jsonb,
    artifacts_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_task_transcripts_lookup
    ON task_transcripts (atespace, task_name, id ASC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS task_transcripts;
DROP TABLE IF EXISTS team_board_messages;
DROP TABLE IF EXISTS agent_teams;
DROP TABLE IF EXISTS user_workspaces;
DROP TABLE IF EXISTS agent_templates;
-- +goose StatementEnd
