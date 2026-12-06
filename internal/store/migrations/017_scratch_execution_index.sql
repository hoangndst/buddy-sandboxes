DROP INDEX IF EXISTS executions_active_workspace_idx;

CREATE UNIQUE INDEX IF NOT EXISTS executions_active_workspace_idx
    ON executions(namespace, workspace_name)
    WHERE status IN ('scheduled', 'running', 'verifying') AND workspace_name <> '';

ALTER TABLE agent_memories
    ADD COLUMN IF NOT EXISTS namespace text NOT NULL DEFAULT 'default';

ALTER TABLE agent_memories
    DROP CONSTRAINT IF EXISTS agent_memories_agent_id_workspace_name_memory_key_key;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'agent_memories_agent_id_namespace_workspace_memory_key_key'
    ) THEN
        ALTER TABLE agent_memories
            ADD CONSTRAINT agent_memories_agent_id_namespace_workspace_memory_key_key
            UNIQUE (agent_id, namespace, workspace_name, memory_key);
    END IF;
END $$;

DROP INDEX IF EXISTS idx_agent_memories_agent_ws;

CREATE INDEX IF NOT EXISTS idx_agent_memories_agent_ns_ws
    ON agent_memories (agent_id, namespace, workspace_name, updated_at DESC);
