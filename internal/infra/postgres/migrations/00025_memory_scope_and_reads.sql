-- +goose Up
ALTER TABLE memories
    ADD COLUMN end_user_id TEXT DEFAULT '',
    ADD COLUMN read_key TEXT NOT NULL DEFAULT gen_random_uuid()::text;

-- Recover attribution from server-recorded jobs, never from caller-supplied source metadata.
-- NULL quarantines mixed histories for manual review. Empty string means a team document.
WITH owners AS (
    SELECT saved_memory_id, CASE WHEN count(DISTINCT end_user_id) = 1
        THEN min(end_user_id) END AS end_user_id
    FROM memory_dream_jobs
    WHERE saved_memory_id <> '' AND end_user_id <> ''
    GROUP BY saved_memory_id
)
UPDATE memories m SET end_user_id = owners.end_user_id
FROM owners WHERE m.id = owners.saved_memory_id AND m.tenant_id <> '' AND NOT m.is_shared;

CREATE UNIQUE INDEX idx_memories_read_key ON memories (read_key);
CREATE INDEX idx_memories_scope_updated ON memories (tenant_id, end_user_id, updated_at DESC);

-- +goose Down
ALTER TABLE memories DROP COLUMN read_key, DROP COLUMN end_user_id;
