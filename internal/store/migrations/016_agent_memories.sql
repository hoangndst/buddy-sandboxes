CREATE TABLE IF NOT EXISTS agent_memories (
    id text PRIMARY KEY,
    agent_id text NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    namespace text NOT NULL DEFAULT 'default',
    workspace_name text NOT NULL DEFAULT '',
    memory_key text NOT NULL,
    content text NOT NULL,
    source_task_id text,
    source_execution_id text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (agent_id, namespace, workspace_name, memory_key)
);

CREATE INDEX IF NOT EXISTS idx_agent_memories_agent_ns_ws
    ON agent_memories (agent_id, namespace, workspace_name, updated_at DESC);
