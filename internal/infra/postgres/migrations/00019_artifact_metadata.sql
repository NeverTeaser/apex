-- +goose Up
CREATE TABLE IF NOT EXISTS artifact_metadata (
    object_key   TEXT PRIMARY KEY,
    atespace     TEXT NOT NULL,
    task_name    TEXT NOT NULL,
    filename     TEXT NOT NULL,
    size_bytes   BIGINT NOT NULL DEFAULT 0,
    content_type TEXT NOT NULL DEFAULT '',
    sha256       TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_artifact_metadata_atespace_task
    ON artifact_metadata (atespace, task_name, updated_at DESC);

-- +goose Down
DROP TABLE IF EXISTS artifact_metadata;
