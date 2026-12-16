-- +goose Up
ALTER TABLE team_board_messages
    ADD COLUMN IF NOT EXISTS session_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_team_board_team_session_time
    ON team_board_messages (team_id, session_id, created_at ASC);

-- +goose Down
DROP INDEX IF EXISTS idx_team_board_team_session_time;
ALTER TABLE team_board_messages DROP COLUMN IF EXISTS session_id;
