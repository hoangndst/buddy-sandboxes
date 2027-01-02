CREATE TABLE IF NOT EXISTS connector_approval_events (
    id          bigserial PRIMARY KEY,
    approval_id text NOT NULL,
    namespace   text NOT NULL,
    status      text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_connector_approval_events_ns_id
    ON connector_approval_events (namespace, id ASC);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT ON TABLE connector_approval_events TO buddy_runtime;
        GRANT USAGE, SELECT ON SEQUENCE connector_approval_events_id_seq TO buddy_runtime;
    END IF;
END $$;
