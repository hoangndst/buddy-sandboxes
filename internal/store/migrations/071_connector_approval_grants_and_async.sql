-- Extend connector_tool_approvals for durable async pause/resume, tiered expiry,
-- reissue-on-expiry, recurring schedule superseding, and one-shot execution tracking.
ALTER TABLE connector_tool_approvals
    DROP CONSTRAINT IF EXISTS connector_tool_approvals_status_check;
ALTER TABLE connector_tool_approvals
    ADD CONSTRAINT connector_tool_approvals_status_check
    CHECK (status IN ('pending', 'approved', 'denied', 'expired', 'cancelled', 'superseded'));

ALTER TABLE connector_tool_approvals
    ADD COLUMN IF NOT EXISTS arguments_json jsonb NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS attention_mode text NOT NULL DEFAULT 'foreground'
        CHECK (attention_mode IN ('foreground', 'background')),
    ADD COLUMN IF NOT EXISTS decision text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS schedule_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS thread_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS harness_session_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS reissued_from_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS execution_state text NOT NULL DEFAULT 'none'
        CHECK (execution_state IN ('none', 'queued', 'executing', 'executed', 'failed')),
    ADD COLUMN IF NOT EXISTS result_summary jsonb,
    ADD COLUMN IF NOT EXISTS wait_active boolean NOT NULL DEFAULT true;

CREATE INDEX IF NOT EXISTS idx_connector_tool_approvals_ns_created_id
    ON connector_tool_approvals (namespace, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_connector_tool_approvals_pending_schedule
    ON connector_tool_approvals (schedule_id)
    WHERE status = 'pending' AND schedule_id <> '';

-- Durable standing grants created via "always_allow" (revocable in settings).
CREATE TABLE IF NOT EXISTS connector_tool_grants (
    id                 text PRIMARY KEY,
    namespace          text NOT NULL,
    connector_id       text NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    connector_slug     text NOT NULL,
    tool_name          text NOT NULL,
    scope_type         text NOT NULL CHECK (scope_type IN ('connector_tool', 'schedule')),
    scope_id           text NOT NULL DEFAULT '',
    granted_by         text NOT NULL,
    source_approval_id text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT NOW(),
    expires_at         timestamptz,
    revoked_at         timestamptz,
    revoked_by         text NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_connector_tool_grants_active_unique
    ON connector_tool_grants (namespace, connector_id, tool_name, scope_type, scope_id)
    WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_connector_tool_grants_ns_active
    ON connector_tool_grants (namespace, created_at DESC)
    WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_connector_tool_grants_schedule
    ON connector_tool_grants (scope_id)
    WHERE scope_type = 'schedule' AND revoked_at IS NULL;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE connector_tool_grants TO buddy_runtime;
    END IF;
END $$;
