-- +goose Up
CREATE TABLE IF NOT EXISTS agent_swarms (
    id               TEXT PRIMARY KEY,
    atespace         TEXT NOT NULL DEFAULT 'default',
    team_id          TEXT NOT NULL DEFAULT '',
    session_id       TEXT NOT NULL DEFAULT '',
    title            TEXT NOT NULL DEFAULT 'Swarm',
    coordinator_task TEXT NOT NULL DEFAULT '',
    gateway_name     TEXT NOT NULL DEFAULT '',
    workspace_name   TEXT NOT NULL DEFAULT '',
    workspace_path   TEXT NOT NULL DEFAULT '',
    channels_json    JSONB NOT NULL DEFAULT '[{"name":"main"}]'::jsonb,
    plan_json        JSONB,
    done_json        JSONB,
    monitor_json     JSONB NOT NULL DEFAULT '{"alerts":0}'::jsonb,
    next_seq         INTEGER NOT NULL DEFAULT 1,
    owner_id         TEXT NOT NULL DEFAULT '',
    owner_username   TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_swarms_team_session
    ON agent_swarms (team_id, session_id)
    WHERE team_id <> '' AND session_id <> '';

CREATE INDEX IF NOT EXISTS idx_agent_swarms_atespace_updated
    ON agent_swarms (atespace, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_agent_swarms_team_updated
    ON agent_swarms (team_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS agent_swarm_members (
    swarm_id       TEXT NOT NULL REFERENCES agent_swarms(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    role           TEXT NOT NULL DEFAULT 'worker',
    task_name      TEXT NOT NULL DEFAULT '',
    session_id     TEXT NOT NULL DEFAULT '',
    runtime        TEXT NOT NULL DEFAULT '',
    model_config_id TEXT NOT NULL DEFAULT '',
    model          TEXT NOT NULL DEFAULT '',
    parent         TEXT NOT NULL DEFAULT '',
    group_name     TEXT NOT NULL DEFAULT '',
    channels_json  JSONB NOT NULL DEFAULT '["main"]'::jsonb,
    killed         BOOLEAN NOT NULL DEFAULT FALSE,
    done           BOOLEAN NOT NULL DEFAULT FALSE,
    brief_seq      INTEGER NOT NULL DEFAULT 0,
    last_read_seq  INTEGER NOT NULL DEFAULT 0,
    woke_at_seq    INTEGER NOT NULL DEFAULT 0,
    nudged_at_seq  INTEGER NOT NULL DEFAULT 0,
    answered_seq   INTEGER NOT NULL DEFAULT 0,
    active_run_id  TEXT NOT NULL DEFAULT '',
    workdir        TEXT NOT NULL DEFAULT '',
    workspace_mode TEXT NOT NULL DEFAULT 'inherit',
    joined_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (swarm_id, name)
);

CREATE INDEX IF NOT EXISTS idx_agent_swarm_members_joined
    ON agent_swarm_members (swarm_id, joined_at ASC);

CREATE INDEX IF NOT EXISTS idx_agent_swarm_members_active_run
    ON agent_swarm_members (active_run_id)
    WHERE active_run_id <> '';

CREATE TABLE IF NOT EXISTS agent_swarm_posts (
    swarm_id        TEXT NOT NULL REFERENCES agent_swarms(id) ON DELETE CASCADE,
    seq             INTEGER NOT NULL,
    agent           TEXT NOT NULL,
    text            TEXT NOT NULL,
    channel         TEXT NOT NULL DEFAULT '',
    recipients_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    mention_all     BOOLEAN NOT NULL DEFAULT FALSE,
    kind            TEXT NOT NULL DEFAULT '',
    artifacts_json  JSONB NOT NULL DEFAULT '[]'::jsonb,
    run_id          TEXT NOT NULL DEFAULT '',
    duration_ms     BIGINT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (swarm_id, seq)
);

CREATE INDEX IF NOT EXISTS idx_agent_swarm_posts_swarm_seq_desc
    ON agent_swarm_posts (swarm_id, seq DESC);

-- +goose Down
DROP TABLE IF EXISTS agent_swarm_posts;
DROP TABLE IF EXISTS agent_swarm_members;
DROP TABLE IF EXISTS agent_swarms;
