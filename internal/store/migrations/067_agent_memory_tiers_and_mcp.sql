-- Two-tier agent memory fields and workspace/memory-budget tracking on platform_mcp_capabilities.
ALTER TABLE agent_memories
    ADD COLUMN IF NOT EXISTS pinned boolean NOT NULL DEFAULT true;

ALTER TABLE agent_memories
    ALTER COLUMN pinned SET DEFAULT false;

ALTER TABLE agent_memories
    ADD COLUMN IF NOT EXISTS summary text NOT NULL DEFAULT '';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'agent_memories_content_len_chk'
    ) THEN
        ALTER TABLE agent_memories
            ADD CONSTRAINT agent_memories_content_len_chk
            CHECK (octet_length(content) <= 16384) NOT VALID;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'agent_memories_summary_len_chk'
    ) THEN
        ALTER TABLE agent_memories
            ADD CONSTRAINT agent_memories_summary_len_chk
            CHECK (octet_length(summary) <= 640) NOT VALID;
    END IF;
END
$$;

ALTER TABLE platform_mcp_capabilities
    ADD COLUMN IF NOT EXISTS workspace_name text NOT NULL DEFAULT '';

ALTER TABLE platform_mcp_capabilities
    ADD COLUMN IF NOT EXISTS memory_mutation_count integer NOT NULL DEFAULT 0;

ALTER TABLE platform_mcp_capabilities
    ADD COLUMN IF NOT EXISTS max_memory_mutations integer NOT NULL DEFAULT 0;
