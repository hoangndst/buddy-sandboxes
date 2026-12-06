ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS test_oracle jsonb NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE executions
    ADD COLUMN IF NOT EXISTS tamper_detected boolean NOT NULL DEFAULT false;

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
        CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'cancelled', 'TestTamperingDetected'));

    SELECT conname INTO c_name
    FROM pg_constraint
    WHERE conrelid = 'executions'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%status%';
    IF c_name IS NOT NULL THEN
        EXECUTE format('ALTER TABLE executions DROP CONSTRAINT %I', c_name);
    END IF;
    ALTER TABLE executions
        ADD CONSTRAINT executions_status_check
        CHECK (status IN ('scheduled', 'running', 'verifying', 'succeeded', 'failed', 'cancelled', 'TestTamperingDetected'));
END $$;
