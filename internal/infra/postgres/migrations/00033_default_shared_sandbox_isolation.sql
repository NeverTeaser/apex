-- +goose Up
-- +goose StatementBegin
ALTER TABLE task_sessions
    ALTER COLUMN sandbox_isolation SET DEFAULT 'shared';

UPDATE task_sessions
   SET sandbox_isolation = 'shared'
 WHERE sandbox_isolation = 'session'
   AND COALESCE(snapshot_key, '') = ''
   AND COALESCE(workspace_name, '') = '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE task_sessions
    ALTER COLUMN sandbox_isolation SET DEFAULT 'session';
-- +goose StatementEnd
