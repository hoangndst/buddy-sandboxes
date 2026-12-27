-- Connectors v2: remote MCP connector kind, tool allow/deny policies, and session ownership.
ALTER TABLE connectors
    ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'http'
        CHECK (kind IN ('http', 'mcp')),
    ADD COLUMN IF NOT EXISTS allowed_tools jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(allowed_tools) = 'array');

ALTER TABLE connector_bindings
    ADD COLUMN IF NOT EXISTS allowed_tools jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(allowed_tools) = 'array');

CREATE TABLE IF NOT EXISTS connector_mcp_sessions (
    connector_id text NOT NULL,
    session_id_hash bytea NOT NULL,
    execution_key text NOT NULL,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    PRIMARY KEY (connector_id, session_id_hash),
    FOREIGN KEY (namespace, connector_id)
        REFERENCES connectors(namespace, id)
        ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS connector_mcp_sessions_expires_idx
    ON connector_mcp_sessions (expires_at)
    WHERE revoked_at IS NULL;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE connector_mcp_sessions TO buddy_runtime;
    END IF;
END
$$;
