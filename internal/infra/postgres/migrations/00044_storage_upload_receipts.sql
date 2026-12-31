-- +goose Up
CREATE TABLE IF NOT EXISTS storage_upload_receipts (
    storage_id TEXT NOT NULL,
    owner      TEXT NOT NULL,
    lease_gen  BIGINT NOT NULL,
    sha256     TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (storage_id, owner, lease_gen, sha256)
);

CREATE INDEX IF NOT EXISTS idx_storage_upload_receipts_created
    ON storage_upload_receipts (created_at);

-- +goose Down
DROP TABLE IF EXISTS storage_upload_receipts;
