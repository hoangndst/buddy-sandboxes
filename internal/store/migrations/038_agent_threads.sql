CREATE TABLE IF NOT EXISTS threads (
    id text PRIMARY KEY,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    user_id text REFERENCES users(id) ON DELETE SET NULL,
    agent_id text REFERENCES agents(id) ON DELETE SET NULL,
    workspace_name text NOT NULL DEFAULT '',
    title text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    last_task_at timestamptz
);

CREATE INDEX IF NOT EXISTS threads_ns_updated_idx
    ON threads(namespace, updated_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS threads_ns_user_updated_idx
    ON threads(namespace, user_id, updated_at DESC, id DESC);

ALTER TABLE tasks ADD COLUMN IF NOT EXISTS thread_id text REFERENCES threads(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS tasks_thread_created_idx
    ON tasks(thread_id, created_at ASC, id ASC)
    WHERE thread_id IS NOT NULL;

ALTER TABLE executions ADD COLUMN IF NOT EXISTS thread_id text REFERENCES threads(id) ON DELETE SET NULL;

CREATE UNIQUE INDEX IF NOT EXISTS executions_active_thread_idx
    ON executions(thread_id)
    WHERE thread_id IS NOT NULL AND status IN ('running', 'verifying');

CREATE INDEX IF NOT EXISTS executions_scheduled_thread_idx
    ON executions(thread_id, created_at ASC)
    WHERE thread_id IS NOT NULL AND status = 'scheduled';

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE threads TO buddy_runtime;
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE agent_memories TO buddy_runtime;
    END IF;
END
$$;
