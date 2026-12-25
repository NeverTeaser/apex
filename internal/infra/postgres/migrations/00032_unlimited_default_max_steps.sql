-- +goose Up
-- +goose StatementBegin
ALTER TABLE harness_agents
    ALTER COLUMN max_steps SET DEFAULT 0;

UPDATE harness_agents
   SET max_steps = 0
 WHERE max_steps = 30;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE harness_agents
    ALTER COLUMN max_steps SET DEFAULT 30;

UPDATE harness_agents
   SET max_steps = 30
 WHERE max_steps = 0;
-- +goose StatementEnd
