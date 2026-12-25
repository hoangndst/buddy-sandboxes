CREATE TABLE IF NOT EXISTS agent_schedules (
    id text PRIMARY KEY,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    user_id text REFERENCES users(id) ON DELETE SET NULL,
    name text NOT NULL,
    cron_expr text NOT NULL,
    timezone text NOT NULL DEFAULT 'UTC',
    agent_id text NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    thread_id text REFERENCES threads(id) ON DELETE SET NULL,
    workspace_name text NOT NULL DEFAULT '',
    prompt text NOT NULL,
    concurrency_policy text NOT NULL DEFAULT 'Forbid' CHECK (concurrency_policy IN ('Allow', 'Forbid', 'Replace')),
    starting_deadline_seconds integer CHECK (starting_deadline_seconds IS NULL OR starting_deadline_seconds > 0),
    pre_wake_seconds integer NOT NULL DEFAULT 45 CHECK (pre_wake_seconds >= 0 AND pre_wake_seconds <= 600),
    suspended boolean NOT NULL DEFAULT false,
    next_run_at timestamptz NOT NULL,
    pre_wake_at timestamptz GENERATED ALWAYS AS (next_run_at - make_interval(secs => pre_wake_seconds)) STORED,
    pre_woken_for_run_at timestamptz,
    last_run_at timestamptz,
    last_task_id text REFERENCES tasks(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (namespace, name)
);

CREATE INDEX IF NOT EXISTS agent_schedules_prewake_idx
    ON agent_schedules (pre_wake_at)
    WHERE NOT suspended AND pre_wake_seconds > 0;

CREATE INDEX IF NOT EXISTS agent_schedules_due_idx
    ON agent_schedules (next_run_at)
    WHERE NOT suspended;

ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS schedule_id text REFERENCES agent_schedules(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS tasks_schedule_status_idx
    ON tasks (schedule_id, status)
    WHERE schedule_id IS NOT NULL;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE agent_schedules TO buddy_runtime;
    END IF;
END
$$;
