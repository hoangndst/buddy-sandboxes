ALTER TABLE connector_tool_grants
    DROP CONSTRAINT IF EXISTS connector_tool_grants_scope_type_check;
ALTER TABLE connector_tool_grants
    ADD CONSTRAINT connector_tool_grants_scope_type_check
    CHECK (scope_type IN ('connector_tool', 'agent_tool', 'schedule'));

CREATE INDEX IF NOT EXISTS idx_connector_tool_grants_agent
    ON connector_tool_grants (scope_id)
    WHERE scope_type = 'agent_tool' AND revoked_at IS NULL;
