-- +goose Up
ALTER TABLE agent_runs ADD COLUMN IF NOT EXISTS end_user_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_agent_runs_end_user
    ON agent_runs (atespace, end_user_id, created_at DESC)
    WHERE end_user_id <> '';

ALTER TABLE task_sessions ADD COLUMN IF NOT EXISTS end_user_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_task_sessions_end_user
    ON task_sessions (atespace, task_name, end_user_id)
    WHERE end_user_id <> '';

ALTER TABLE lifecycle_events ADD COLUMN IF NOT EXISTS end_user_id TEXT NOT NULL DEFAULT '';

-- +goose Down
DROP INDEX IF EXISTS idx_agent_runs_end_user;
ALTER TABLE agent_runs DROP COLUMN IF EXISTS end_user_id;
DROP INDEX IF EXISTS idx_task_sessions_end_user;
ALTER TABLE task_sessions DROP COLUMN IF EXISTS end_user_id;
ALTER TABLE lifecycle_events DROP COLUMN IF EXISTS end_user_id;
