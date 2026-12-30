-- Platform instructions setting support uses the existing system_settings table.
-- This migration adds agent identity, agent_memories kind and actor tracking,
-- idempotent legacy row backfills, integrity constraints, and a kind filter index.

DO $$
DECLARE
    had_kind boolean;
    had_updated_by boolean;
BEGIN
    SELECT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'agent_memories'
          AND column_name = 'kind'
    ) INTO had_kind;

    SELECT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'agent_memories'
          AND column_name = 'updated_by'
    ) INTO had_updated_by;

    ALTER TABLE agents
        ADD COLUMN IF NOT EXISTS identity text NOT NULL DEFAULT '';

    ALTER TABLE agent_memories
        ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'topic';

    ALTER TABLE agent_memories
        ADD COLUMN IF NOT EXISTS updated_by text NOT NULL DEFAULT 'agent';

    IF NOT had_kind THEN
        UPDATE agent_memories
        SET kind = CASE WHEN pinned THEN 'fact' ELSE 'topic' END;
    END IF;

    IF NOT had_updated_by THEN
        UPDATE agent_memories
        SET updated_by = CASE
            WHEN source_task_id IS NULL AND source_execution_id IS NULL THEN 'user'
            ELSE 'agent'
        END;
    END IF;
END
$$;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'agent_memories_kind_chk'
    ) THEN
        ALTER TABLE agent_memories
            ADD CONSTRAINT agent_memories_kind_chk
            CHECK (kind IN ('user', 'convention', 'tool_note', 'fact', 'preference', 'topic'));
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'agent_memories_updated_by_chk'
    ) THEN
        ALTER TABLE agent_memories
            ADD CONSTRAINT agent_memories_updated_by_chk
            CHECK (updated_by IN ('user', 'agent'));
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'agent_memories_topic_unpinned_chk'
    ) THEN
        ALTER TABLE agent_memories
            ADD CONSTRAINT agent_memories_topic_unpinned_chk
            CHECK (kind <> 'topic' OR pinned = false);
    END IF;
END
$$;

CREATE INDEX IF NOT EXISTS agent_memories_scope_kind_idx
    ON agent_memories (agent_id, namespace, workspace_name, kind);
