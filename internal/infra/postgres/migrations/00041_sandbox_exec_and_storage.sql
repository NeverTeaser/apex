-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS sandbox_templates (
    id                  TEXT        PRIMARY KEY,
    atespace            TEXT        NOT NULL DEFAULT 'default',
    name                TEXT        NOT NULL,
    description         TEXT        NOT NULL DEFAULT '',
    image               TEXT        NOT NULL DEFAULT '',
    resolved_image      TEXT        NOT NULL DEFAULT '',
    cpu                 TEXT        NOT NULL DEFAULT '',
    memory              TEXT        NOT NULL DEFAULT '',
    gateway_name        TEXT        NOT NULL DEFAULT '',
    env_profile_ids_json JSONB      NOT NULL DEFAULT '[]'::jsonb,
    startup_script      TEXT        NOT NULL DEFAULT '',
    default_timeout_sec INT         NOT NULL DEFAULT 60,
    max_timeout_sec     INT         NOT NULL DEFAULT 600,
    warm_pool_size      INT         NOT NULL DEFAULT 0,
    is_shared           BOOLEAN     NOT NULL DEFAULT FALSE,
    owner_id            TEXT        NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (atespace, name)
);

CREATE INDEX IF NOT EXISTS idx_sandbox_templates_atespace
    ON sandbox_templates (atespace, updated_at DESC);

CREATE TABLE IF NOT EXISTS storage_spaces (
    storage_id          TEXT        PRIMARY KEY,
    atespace            TEXT        NOT NULL DEFAULT 'default',
    caller_id           TEXT        NOT NULL DEFAULT '',
    end_user_id         TEXT        NOT NULL DEFAULT '',
    storage_key         TEXT        NOT NULL,
    head_version        BIGINT      NOT NULL DEFAULT 0,
    lease_gen           BIGINT      NOT NULL DEFAULT 0,
    writer_owner        TEXT        NOT NULL DEFAULT '',
    writer_expires_at   TIMESTAMPTZ,
    total_bytes         BIGINT      NOT NULL DEFAULT 0,
    file_count          INT         NOT NULL DEFAULT 0,
    max_bytes           BIGINT      NOT NULL DEFAULT 0,
    max_files           INT         NOT NULL DEFAULT 0,
    warm_sandbox_task   TEXT        NOT NULL DEFAULT '',
    warm_template_hash  TEXT        NOT NULL DEFAULT '',
    warm_version        BIGINT      NOT NULL DEFAULT 0,
    warm_last_used_at   TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (atespace, caller_id, end_user_id, storage_key)
);

CREATE INDEX IF NOT EXISTS idx_storage_spaces_atespace
    ON storage_spaces (atespace, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_storage_spaces_warm_task
    ON storage_spaces (warm_sandbox_task)
    WHERE warm_sandbox_task <> '';

CREATE TABLE IF NOT EXISTS storage_versions (
    storage_id      TEXT        NOT NULL REFERENCES storage_spaces(storage_id) ON DELETE CASCADE,
    version         BIGINT      NOT NULL,
    parent_version  BIGINT      NOT NULL DEFAULT 0,
    manifest_key    TEXT        NOT NULL,
    source_exec_id  TEXT        NOT NULL DEFAULT '',
    total_bytes     BIGINT      NOT NULL DEFAULT 0,
    file_count      INT         NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (storage_id, version)
);

CREATE TABLE IF NOT EXISTS storage_entries (
    storage_id      TEXT        NOT NULL REFERENCES storage_spaces(storage_id) ON DELETE CASCADE,
    version         BIGINT      NOT NULL,
    rel_path        TEXT        NOT NULL,
    size            BIGINT      NOT NULL DEFAULT 0,
    mode            INT         NOT NULL DEFAULT 420,
    sha256          TEXT        NOT NULL,
    blob_key        TEXT        NOT NULL,
    content_type    TEXT        NOT NULL DEFAULT '',
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (storage_id, version, rel_path)
);

CREATE INDEX IF NOT EXISTS idx_storage_entries_ver
    ON storage_entries (storage_id, version);

CREATE TABLE IF NOT EXISTS sandbox_executions (
    exec_id             TEXT        PRIMARY KEY,
    atespace            TEXT        NOT NULL DEFAULT 'default',
    caller_id           TEXT        NOT NULL DEFAULT '',
    end_user_id         TEXT        NOT NULL DEFAULT '',
    idempotency_key     TEXT        NOT NULL DEFAULT '',
    template_name       TEXT        NOT NULL DEFAULT '',
    command_json        JSONB       NOT NULL DEFAULT '[]'::jsonb,
    workdir             TEXT        NOT NULL DEFAULT '',
    status              TEXT        NOT NULL DEFAULT 'queued',
    exit_code           INT,
    output              TEXT        NOT NULL DEFAULT '',
    error_message       TEXT        NOT NULL DEFAULT '',
    storage_id          TEXT        NOT NULL DEFAULT '',
    storage_key         TEXT        NOT NULL DEFAULT '',
    storage_mode        TEXT        NOT NULL DEFAULT '',
    commit_policy       TEXT        NOT NULL DEFAULT '',
    commit_status       TEXT        NOT NULL DEFAULT '',
    commit_error        TEXT        NOT NULL DEFAULT '',
    base_version        BIGINT      NOT NULL DEFAULT 0,
    committed_version   BIGINT      NOT NULL DEFAULT 0,
    sandbox_task        TEXT        NOT NULL DEFAULT '',
    artifacts_json      JSONB       NOT NULL DEFAULT '[]'::jsonb,
    started_at          TIMESTAMPTZ,
    finished_at         TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_sandbox_executions_idemp
    ON sandbox_executions (atespace, caller_id, end_user_id, idempotency_key)
    WHERE idempotency_key <> '';

CREATE INDEX IF NOT EXISTS idx_sandbox_executions_atespace
    ON sandbox_executions (atespace, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS sandbox_executions;
DROP TABLE IF EXISTS storage_entries;
DROP TABLE IF EXISTS storage_versions;
DROP TABLE IF EXISTS storage_spaces;
DROP TABLE IF EXISTS sandbox_templates;
-- +goose StatementEnd
