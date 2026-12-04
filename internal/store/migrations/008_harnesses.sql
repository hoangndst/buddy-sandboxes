CREATE TABLE IF NOT EXISTS harnesses (
    id text PRIMARY KEY,
    image text NOT NULL,
    entrypoint text NOT NULL DEFAULT '/etc/buddy/agent/run.sh',
    provider text NOT NULL DEFAULT '',
    requires_workspace boolean NOT NULL DEFAULT true,
    model_allowlist jsonb NOT NULL DEFAULT '[]'::jsonb,
    builtin boolean NOT NULL DEFAULT false,
    spec_version text NOT NULL DEFAULT 'buddy.agent/v1',
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO harnesses (id, image, entrypoint, provider, requires_workspace, model_allowlist, builtin, spec_version, enabled)
VALUES
    ('codex', 'buddy-sandboxes-codex:local', '/etc/buddy/agent/run.sh', 'openai', true, '[]'::jsonb, true, 'buddy.agent/v1', true),
    ('claude-code', 'buddy-sandboxes-claude-code:local', '/etc/buddy/agent/run.sh', 'anthropic', true, '[]'::jsonb, true, 'buddy.agent/v1', true),
    ('opencode', 'buddy-sandboxes-opencode:local', '/etc/buddy/agent/run.sh', '', true, '[]'::jsonb, true, 'buddy.agent/v1', true),
    ('hermes', 'buddy-sandboxes-hermes:local', '/etc/buddy/agent/run.sh', '', true, '[]'::jsonb, true, 'buddy.agent/v1', true),
    ('shell', 'buddy-sandboxes-base:local', '/etc/buddy/agent/run.sh', '', false, '[]'::jsonb, true, 'buddy.agent/v1', true)
ON CONFLICT (id) DO NOTHING;

ALTER TABLE agent_profiles
    DROP CONSTRAINT IF EXISTS agent_profiles_harness_type_check;

ALTER TABLE agent_profiles
    ADD CONSTRAINT agent_profiles_harness_type_check
    CHECK (harness_type IN ('codex', 'claude', 'claude-code', 'opencode', 'hermes', 'shell', 'custom'));

ALTER TABLE agent_profiles
    ADD COLUMN IF NOT EXISTS harness_id text REFERENCES harnesses(id);

UPDATE agent_profiles
SET harness_id = CASE
    WHEN harness_type = 'claude' THEN 'claude-code'
    WHEN harness_type = 'custom' THEN 'shell'
    ELSE harness_type
END
WHERE harness_id IS NULL
  AND harness_type IN ('codex', 'claude', 'claude-code', 'opencode', 'hermes', 'shell', 'custom');

ALTER TABLE executions
    ADD COLUMN IF NOT EXISTS resolved_harness_id text,
    ADD COLUMN IF NOT EXISTS resolved_harness_image text;
