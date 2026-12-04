DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM information_schema.tables
        WHERE table_schema = current_schema() AND table_name = 'agent_profiles'
    ) AND NOT EXISTS (
        SELECT 1 FROM information_schema.tables
        WHERE table_schema = current_schema() AND table_name = 'agents'
    ) THEN
        ALTER TABLE agent_profiles RENAME TO agents;
    END IF;
END $$;

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS harness_id text REFERENCES harnesses(id);

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema() AND table_name = 'agents' AND column_name = 'harness_type'
    ) THEN
        UPDATE agents
        SET harness_id = CASE
            WHEN harness_type IN ('claude', 'claude-code') THEN 'claude-code'
            WHEN harness_type = 'custom' THEN 'shell'
            WHEN harness_type IN ('codex', 'opencode', 'hermes', 'shell') THEN harness_type
            ELSE 'shell'
        END
        WHERE harness_id IS NULL;

        ALTER TABLE agents DROP COLUMN harness_type;
    END IF;
END $$;

UPDATE agents SET harness_id = 'shell' WHERE harness_id IS NULL;

ALTER TABLE agents
    ALTER COLUMN harness_id SET NOT NULL;

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS owner_kind text NOT NULL DEFAULT 'user',
    ADD COLUMN IF NOT EXISTS owner_namespace text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS enabled boolean NOT NULL DEFAULT true;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema() AND table_name = 'tasks' AND column_name = 'agent_profile_id'
    ) AND NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema() AND table_name = 'tasks' AND column_name = 'agent_id'
    ) THEN
        ALTER TABLE tasks RENAME COLUMN agent_profile_id TO agent_id;
    END IF;
END $$;

ALTER TABLE executions
    ADD COLUMN IF NOT EXISTS resolved_agent_id text,
    ADD COLUMN IF NOT EXISTS resolved_harness_id text,
    ADD COLUMN IF NOT EXISTS resolved_image text,
    ADD COLUMN IF NOT EXISTS resolved_model text,
    ADD COLUMN IF NOT EXISTS resolved_credential_key text,
    ADD COLUMN IF NOT EXISTS resolved_workspace text,
    ADD COLUMN IF NOT EXISTS resolved_base_ref text;
