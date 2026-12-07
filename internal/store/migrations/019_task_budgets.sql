ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS max_total_tokens bigint,
    ADD COLUMN IF NOT EXISTS max_cost_microcents bigint,
    ADD COLUMN IF NOT EXISTS max_turns integer,
    ADD COLUMN IF NOT EXISTS used_input_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS used_output_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS used_cached_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS used_turns integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS used_cost_microcents bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS reserved_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS reserved_turns integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS reserved_cost_microcents bigint NOT NULL DEFAULT 0;

ALTER TABLE executions
    ADD COLUMN IF NOT EXISTS used_input_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS used_output_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS used_cached_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS used_turns integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS used_cost_microcents bigint NOT NULL DEFAULT 0;

ALTER TABLE broker_capabilities
    ADD COLUMN IF NOT EXISTS task_id text,
    ADD COLUMN IF NOT EXISTS execution_id text;

CREATE INDEX IF NOT EXISTS broker_capabilities_task_idx
    ON broker_capabilities(task_id)
    WHERE task_id IS NOT NULL;

DO $$
DECLARE
    c_name text;
BEGIN
    SELECT conname INTO c_name
    FROM pg_constraint
    WHERE conrelid = 'tasks'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%status%';
    IF c_name IS NOT NULL THEN
        EXECUTE format('ALTER TABLE tasks DROP CONSTRAINT %I', c_name);
    END IF;
    ALTER TABLE tasks
        ADD CONSTRAINT tasks_status_check
        CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'cancelled', 'TestTamperingDetected', 'BudgetExceeded'));

    SELECT conname INTO c_name
    FROM pg_constraint
    WHERE conrelid = 'executions'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%status%';
    IF c_name IS NOT NULL THEN
        EXECUTE format('ALTER TABLE executions DROP CONSTRAINT %I', c_name);
    END IF;
    ALTER TABLE executions
        ADD CONSTRAINT executions_status_check
        CHECK (status IN ('scheduled', 'running', 'verifying', 'succeeded', 'failed', 'cancelled', 'TestTamperingDetected', 'BudgetExceeded'));
END $$;
