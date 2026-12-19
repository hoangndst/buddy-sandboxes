ALTER TABLE executions
    ADD COLUMN IF NOT EXISTS pending_input_request_id text NOT NULL DEFAULT '';

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'executions_status_check'
          AND conrelid = 'executions'::regclass
    ) THEN
        ALTER TABLE executions DROP CONSTRAINT executions_status_check;
    END IF;
    ALTER TABLE executions
        ADD CONSTRAINT executions_status_check
        CHECK (status IN (
            'scheduled',
            'running',
            'verifying',
            'waiting_for_input',
            'succeeded',
            'failed',
            'cancelled',
            'TestTamperingDetected',
            'BudgetExceeded'
        ));
END
$$;

DROP INDEX IF EXISTS executions_active_thread_idx;
CREATE UNIQUE INDEX executions_active_thread_idx
    ON executions(thread_id)
    WHERE thread_id IS NOT NULL AND status IN ('running', 'verifying', 'waiting_for_input');

DROP INDEX IF EXISTS executions_active_workspace_idx;
CREATE UNIQUE INDEX IF NOT EXISTS executions_active_workspace_idx
    ON executions(namespace, workspace_name)
    WHERE workspace_name <> '' AND status IN ('scheduled', 'running', 'verifying', 'waiting_for_input');
