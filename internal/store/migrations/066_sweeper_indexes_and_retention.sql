-- Partial indexes for capability expiration/pruning sweeps and execution_events retention.
CREATE INDEX IF NOT EXISTS connector_capabilities_active_expires_idx
    ON connector_capabilities (expires_at)
    WHERE state IN ('pending', 'active');

CREATE INDEX IF NOT EXISTS connector_capabilities_prunable_idx
    ON connector_capabilities (updated_at)
    WHERE state IN ('expired', 'revoked');

CREATE INDEX IF NOT EXISTS platform_mcp_capabilities_active_expires_idx
    ON platform_mcp_capabilities (expires_at)
    WHERE state IN ('pending', 'active');

CREATE INDEX IF NOT EXISTS platform_mcp_capabilities_prunable_idx
    ON platform_mcp_capabilities (updated_at)
    WHERE state IN ('expired', 'revoked');

CREATE INDEX IF NOT EXISTS execution_events_created_at_idx
    ON execution_events (created_at);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT DELETE ON TABLE execution_events TO buddy_runtime;
    END IF;
END
$$;
