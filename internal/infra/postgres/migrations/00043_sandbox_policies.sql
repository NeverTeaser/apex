-- +goose Up
CREATE TABLE IF NOT EXISTS sandbox_policies (
    atespace                   TEXT PRIMARY KEY,
    ephemeral_idle_seconds     INTEGER NOT NULL DEFAULT 0,
    persistent_idle_seconds    INTEGER NOT NULL DEFAULT 0,
    storage_warm_idle_seconds  INTEGER NOT NULL DEFAULT 0,
    default_warm_pool_size     INTEGER,
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS sandbox_policies;
