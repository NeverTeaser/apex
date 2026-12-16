-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS memories (
    id                   TEXT PRIMARY KEY,
    tenant_id            TEXT NOT NULL DEFAULT '',
    slug                 TEXT NOT NULL,
    name                 TEXT NOT NULL,
    description          TEXT NOT NULL DEFAULT '',
    summary              TEXT NOT NULL DEFAULT '',
    content              TEXT NOT NULL DEFAULT '',
    category             TEXT NOT NULL DEFAULT 'general',
    inject_mode          TEXT NOT NULL DEFAULT 'auto',
    source_sessions_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    version              BIGINT NOT NULL DEFAULT 1,
    is_shared            BOOLEAN NOT NULL DEFAULT FALSE,
    owner_id             TEXT NOT NULL DEFAULT '',
    owner_username       TEXT NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_memories_tenant_slug
    ON memories (tenant_id, slug);

CREATE INDEX IF NOT EXISTS idx_memories_tenant_updated
    ON memories (tenant_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS memory_versions (
    memory_id   TEXT NOT NULL REFERENCES memories(id) ON DELETE CASCADE,
    version     BIGINT NOT NULL,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    summary     TEXT NOT NULL DEFAULT '',
    content     TEXT NOT NULL DEFAULT '',
    change_note TEXT NOT NULL DEFAULT '',
    updated_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (memory_id, version)
);

CREATE TABLE IF NOT EXISTS memory_dream_jobs (
    id                 TEXT PRIMARY KEY,
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    status             TEXT NOT NULL DEFAULT 'pending',
    sessions_json      JSONB NOT NULL DEFAULT '[]'::jsonb,
    target_memory_id   TEXT NOT NULL DEFAULT '',
    model_config_id    TEXT NOT NULL DEFAULT '',
    template           TEXT NOT NULL DEFAULT 'general',
    instruction        TEXT NOT NULL DEFAULT '',
    auto_save          BOOLEAN NOT NULL DEFAULT FALSE,
    memory_name        TEXT NOT NULL DEFAULT '',
    result_name        TEXT NOT NULL DEFAULT '',
    result_description TEXT NOT NULL DEFAULT '',
    result_summary     TEXT NOT NULL DEFAULT '',
    result_content     TEXT NOT NULL DEFAULT '',
    previous_content   TEXT NOT NULL DEFAULT '',
    saved_memory_id    TEXT NOT NULL DEFAULT '',
    error_message      TEXT NOT NULL DEFAULT '',
    input_tokens       BIGINT NOT NULL DEFAULT 0,
    output_tokens      BIGINT NOT NULL DEFAULT 0,
    owner_id           TEXT NOT NULL DEFAULT '',
    owner_username     TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at        TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_memory_dream_jobs_due
    ON memory_dream_jobs (status, created_at ASC);

CREATE INDEX IF NOT EXISTS idx_memory_dream_jobs_tenant
    ON memory_dream_jobs (tenant_id, created_at DESC);

ALTER TABLE task_sessions
    ADD COLUMN IF NOT EXISTS memory_ids_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS env_profile_ids_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS extra_env_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS max_steps INT NOT NULL DEFAULT 0;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE task_sessions
    DROP COLUMN IF EXISTS max_steps,
    DROP COLUMN IF EXISTS extra_env_json,
    DROP COLUMN IF EXISTS env_profile_ids_json,
    DROP COLUMN IF EXISTS memory_ids_json;

DROP TABLE IF EXISTS memory_dream_jobs;
DROP TABLE IF EXISTS memory_versions;
DROP TABLE IF EXISTS memories;
-- +goose StatementEnd
