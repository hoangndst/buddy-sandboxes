-- Lazy MCP tool loading mode and cached discovered tool metadata.
ALTER TABLE connectors
    ADD COLUMN IF NOT EXISTS tool_loading_mode TEXT NOT NULL DEFAULT 'auto'
        CHECK (tool_loading_mode IN ('auto', 'direct', 'lazy')),
    ADD COLUMN IF NOT EXISTS tools_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS tools_discovered_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS connector_discovered_tools (
    connector_id   TEXT        NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    namespace      TEXT        NOT NULL,
    tool_name      TEXT        NOT NULL,
    description    TEXT        NOT NULL DEFAULT '',
    input_schema   JSONB,
    annotations    JSONB,
    schema_digest  TEXT        NOT NULL DEFAULT '',
    discovered_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (connector_id, tool_name)
);

CREATE INDEX IF NOT EXISTS connector_discovered_tools_ns_conn_idx
    ON connector_discovered_tools (namespace, connector_id);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE connector_discovered_tools TO buddy_runtime;
    END IF;
END $$;
