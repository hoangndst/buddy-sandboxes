INSERT INTO harnesses (id, image, entrypoint, provider, requires_workspace, model_allowlist, builtin, spec_version, enabled)
VALUES
    ('antigravity', 'ghcr.io/hoangndst/buddy-sandboxes-antigravity:latest', '/etc/buddy/agent/run.sh', '', true, '[]'::jsonb, true, 'buddy.agent/v1', true)
ON CONFLICT (id) DO NOTHING;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'agent_profiles_harness_type_check'
          AND conrelid = 'agents'::regclass
    ) THEN
        ALTER TABLE agents DROP CONSTRAINT agent_profiles_harness_type_check;
        ALTER TABLE agents
            ADD CONSTRAINT agent_profiles_harness_type_check
            CHECK (harness_type IN ('codex', 'claude', 'claude-code', 'opencode', 'hermes', 'antigravity', 'agy', 'shell', 'custom'));
    END IF;
END
$$;
