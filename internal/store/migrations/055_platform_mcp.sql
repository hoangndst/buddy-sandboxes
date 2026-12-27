-- Internal Platform MCP capability tokens and append-only audit log.
CREATE TABLE IF NOT EXISTS platform_mcp_capabilities (
    id text PRIMARY KEY,
    token_hash bytea NOT NULL UNIQUE,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    execution_id text NOT NULL,
    task_id text NOT NULL,
    agent_id text NOT NULL DEFAULT '',
    thread_id text NOT NULL DEFAULT '',
    parent_schedule_id text NOT NULL DEFAULT '',
    sandbox_name text NOT NULL,
    creation_id text NOT NULL,
    sandbox_uid text NOT NULL DEFAULT '',
    scopes text[] NOT NULL DEFAULT ARRAY[]::text[],
    mutation_count integer NOT NULL DEFAULT 0 CHECK (mutation_count >= 0),
    max_mutations integer NOT NULL DEFAULT 0 CHECK (max_mutations >= 0),
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'active', 'revoked', 'expired')),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (namespace, id)
);

CREATE INDEX IF NOT EXISTS platform_mcp_capabilities_state_expires_idx
    ON platform_mcp_capabilities (state, expires_at);

CREATE INDEX IF NOT EXISTS platform_mcp_capabilities_sandbox_idx
    ON platform_mcp_capabilities (namespace, sandbox_name, creation_id);

CREATE INDEX IF NOT EXISTS platform_mcp_capabilities_execution_idx
    ON platform_mcp_capabilities (execution_id)
    WHERE state IN ('pending', 'active');

CREATE TABLE IF NOT EXISTS platform_mcp_audit_events (
    id bigserial PRIMARY KEY,
    event_id text NOT NULL UNIQUE,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    capability_id text NOT NULL DEFAULT '',
    user_id text NOT NULL DEFAULT '',
    execution_id text NOT NULL DEFAULT '',
    task_id text NOT NULL DEFAULT '',
    agent_id text NOT NULL DEFAULT '',
    thread_id text NOT NULL DEFAULT '',
    parent_schedule_id text NOT NULL DEFAULT '',
    sandbox_name text NOT NULL DEFAULT '',
    tool_name text NOT NULL,
    target_id text NOT NULL DEFAULT '',
    decision text NOT NULL CHECK (decision IN ('allow', 'deny', 'error')),
    reason text NOT NULL DEFAULT '',
    latency_ms integer NOT NULL DEFAULT 0,
    request_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS platform_mcp_audit_events_ns_cursor_idx
    ON platform_mcp_audit_events (namespace, created_at DESC, id DESC);

CREATE OR REPLACE FUNCTION public.buddy_reject_platform_mcp_audit_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'platform_mcp_audit_events is append-only';
END;
$$;

DROP TRIGGER IF EXISTS platform_mcp_audit_events_no_update ON platform_mcp_audit_events;
CREATE TRIGGER platform_mcp_audit_events_no_update
    BEFORE UPDATE ON platform_mcp_audit_events
    FOR EACH ROW EXECUTE FUNCTION public.buddy_reject_platform_mcp_audit_update();

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE platform_mcp_capabilities TO buddy_runtime;
        GRANT SELECT, INSERT ON TABLE platform_mcp_audit_events TO buddy_runtime;
        GRANT USAGE, SELECT ON SEQUENCE platform_mcp_audit_events_id_seq TO buddy_runtime;
    END IF;
END
$$;
