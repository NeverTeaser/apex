-- +goose Up
ALTER TABLE model_configs
    ADD COLUMN IF NOT EXISTS input_price_per_1m  DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS output_price_per_1m DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS price_currency      TEXT NOT NULL DEFAULT 'CNY';

ALTER TABLE agent_runs
    ADD COLUMN IF NOT EXISTS trace_id          TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS parent_run_id     TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS source            TEXT NOT NULL DEFAULT 'ui_chat',
    ADD COLUMN IF NOT EXISTS caller_type       TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS caller_id         TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS caller_name       TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS model             TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS model_config_id   TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS first_token_ms    BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS input_tokens      BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS output_tokens     BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cache_read_tokens BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cache_write_tokens BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS estimated_cost    DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cost_currency     TEXT NOT NULL DEFAULT 'CNY',
    ADD COLUMN IF NOT EXISTS tool_call_count   INT NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_agent_runs_atespace_created
    ON agent_runs (atespace, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_agent_runs_trace
    ON agent_runs (trace_id, created_at ASC)
    WHERE trace_id <> '';

CREATE INDEX IF NOT EXISTS idx_agent_runs_parent
    ON agent_runs (parent_run_id, created_at ASC)
    WHERE parent_run_id <> '';

CREATE INDEX IF NOT EXISTS idx_agent_runs_source
    ON agent_runs (atespace, source, created_at DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_agent_runs_source;
DROP INDEX IF EXISTS idx_agent_runs_parent;
DROP INDEX IF EXISTS idx_agent_runs_trace;
DROP INDEX IF EXISTS idx_agent_runs_atespace_created;

ALTER TABLE agent_runs
    DROP COLUMN IF EXISTS tool_call_count,
    DROP COLUMN IF EXISTS cost_currency,
    DROP COLUMN IF EXISTS estimated_cost,
    DROP COLUMN IF EXISTS cache_write_tokens,
    DROP COLUMN IF EXISTS cache_read_tokens,
    DROP COLUMN IF EXISTS output_tokens,
    DROP COLUMN IF EXISTS input_tokens,
    DROP COLUMN IF EXISTS first_token_ms,
    DROP COLUMN IF EXISTS model_config_id,
    DROP COLUMN IF EXISTS model,
    DROP COLUMN IF EXISTS caller_name,
    DROP COLUMN IF EXISTS caller_id,
    DROP COLUMN IF EXISTS caller_type,
    DROP COLUMN IF EXISTS source,
    DROP COLUMN IF EXISTS parent_run_id,
    DROP COLUMN IF EXISTS trace_id;

ALTER TABLE model_configs
    DROP COLUMN IF EXISTS price_currency,
    DROP COLUMN IF EXISTS output_price_per_1m,
    DROP COLUMN IF EXISTS input_price_per_1m;
