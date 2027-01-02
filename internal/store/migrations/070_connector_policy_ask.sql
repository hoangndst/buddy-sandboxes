ALTER TABLE connector_audit_events
    DROP CONSTRAINT IF EXISTS connector_audit_events_decision_check;
ALTER TABLE connector_audit_events
    ADD CONSTRAINT connector_audit_events_decision_check
    CHECK (decision IN ('allow', 'ask', 'deny', 'error'));

ALTER TABLE platform_mcp_audit_events
    DROP CONSTRAINT IF EXISTS platform_mcp_audit_events_decision_check;
ALTER TABLE platform_mcp_audit_events
    ADD CONSTRAINT platform_mcp_audit_events_decision_check
    CHECK (decision IN ('allow', 'ask', 'deny', 'error'));

CREATE TABLE IF NOT EXISTS connector_tool_approvals (
    id                text PRIMARY KEY,
    request_id        text NOT NULL UNIQUE,
    namespace         text NOT NULL,
    execution_id      text NOT NULL REFERENCES executions(id) ON DELETE CASCADE,
    task_id           text NOT NULL,
    connector_id      text NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    connector_slug    text NOT NULL,
    tool_name         text NOT NULL,
    arguments_digest  text NOT NULL,
    arguments_preview jsonb NOT NULL DEFAULT '{}'::jsonb,
    status            text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'approved', 'denied', 'expired', 'cancelled')),
    decision_by       text NOT NULL DEFAULT '',
    decision_reason   text NOT NULL DEFAULT '',
    expires_at        timestamptz NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT NOW(),
    resolved_at       timestamptz
);

CREATE INDEX IF NOT EXISTS idx_connector_tool_approvals_ns_status_created
    ON connector_tool_approvals (namespace, status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_connector_tool_approvals_pending_expires
    ON connector_tool_approvals (expires_at)
    WHERE status = 'pending';

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE connector_tool_approvals TO buddy_runtime;
        GRANT SELECT, UPDATE ON TABLE executions TO buddy_runtime;
    END IF;
END $$;
