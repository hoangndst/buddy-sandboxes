ALTER TABLE executions
    ADD COLUMN IF NOT EXISTS trace_id TEXT,
    ADD COLUMN IF NOT EXISTS termination_reason TEXT,
    ADD COLUMN IF NOT EXISTS termination_exit_code INTEGER,
    ADD COLUMN IF NOT EXISTS queue_to_start_ms BIGINT,
    ADD COLUMN IF NOT EXISTS sandbox_acquire_ms BIGINT,
    ADD COLUMN IF NOT EXISTS llm_total_ms BIGINT,
    ADD COLUMN IF NOT EXISTS tool_total_ms BIGINT;

CREATE INDEX IF NOT EXISTS idx_executions_trace_id
    ON executions (trace_id)
    WHERE trace_id IS NOT NULL AND trace_id <> '';
