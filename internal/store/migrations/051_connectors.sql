-- Declarative Connector Gateway v1 schema.
CREATE TABLE IF NOT EXISTS connector_credentials (
    id text PRIMARY KEY,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    name text NOT NULL,
    auth_type text NOT NULL CHECK (auth_type IN ('bearer', 'header', 'query', 'basic')),
    header_name text NOT NULL DEFAULT '',
    query_param text NOT NULL DEFAULT '',
    username text NOT NULL DEFAULT '',
    ciphertext bytea NOT NULL,
    key_version integer NOT NULL,
    last_used_at timestamptz,
    created_by text REFERENCES users(id) ON DELETE SET NULL,
    updated_by text REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (namespace, name),
    UNIQUE (namespace, id)
);

CREATE TABLE IF NOT EXISTS connectors (
    id text PRIMARY KEY,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    slug text NOT NULL,
    display_name text NOT NULL DEFAULT '',
    description text NOT NULL DEFAULT '',
    upstream_url text NOT NULL,
    credential_id text,
    enabled boolean NOT NULL DEFAULT true,
    rules jsonb NOT NULL DEFAULT '[]'::jsonb,
    rate_limit_rps integer NOT NULL DEFAULT 0 CHECK (rate_limit_rps >= 0),
    created_by text REFERENCES users(id) ON DELETE SET NULL,
    updated_by text REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (namespace, slug),
    UNIQUE (namespace, id),
    FOREIGN KEY (namespace, credential_id)
        REFERENCES connector_credentials(namespace, id)
        ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS connector_bindings (
    id text PRIMARY KEY,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    connector_id text NOT NULL,
    target_type text NOT NULL CHECK (target_type IN ('agent', 'task', 'sandbox', 'thread')),
    target_id text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    rules jsonb NOT NULL DEFAULT '[]'::jsonb,
    created_by text REFERENCES users(id) ON DELETE SET NULL,
    updated_by text REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (namespace, connector_id, target_type, target_id),
    FOREIGN KEY (namespace, connector_id)
        REFERENCES connectors(namespace, id)
        ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS connector_bindings_target_idx
    ON connector_bindings (namespace, target_type, target_id);

CREATE TABLE IF NOT EXISTS connector_capabilities (
    id text PRIMARY KEY,
    token_hash bytea NOT NULL UNIQUE,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    sandbox_name text NOT NULL,
    sandbox_uid text NOT NULL DEFAULT '',
    creation_id text NOT NULL,
    task_id text,
    execution_id text,
    agent_id text,
    thread_id text,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'active', 'revoked', 'expired')),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (namespace, id)
);

CREATE INDEX IF NOT EXISTS connector_capabilities_state_expires_idx
    ON connector_capabilities (state, expires_at);

CREATE INDEX IF NOT EXISTS connector_capabilities_sandbox_idx
    ON connector_capabilities (namespace, sandbox_name, creation_id);

CREATE TABLE IF NOT EXISTS connector_capability_bindings (
    namespace text NOT NULL,
    capability_id text NOT NULL,
    connector_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (capability_id, connector_id),
    FOREIGN KEY (namespace, capability_id)
        REFERENCES connector_capabilities(namespace, id)
        ON DELETE CASCADE,
    FOREIGN KEY (namespace, connector_id)
        REFERENCES connectors(namespace, id)
        ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS connector_audit_events (
    id bigserial PRIMARY KEY,
    event_id text NOT NULL UNIQUE,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    connector_id text NOT NULL DEFAULT '',
    connector_slug text NOT NULL DEFAULT '',
    capability_id text NOT NULL DEFAULT '',
    task_id text NOT NULL DEFAULT '',
    execution_id text NOT NULL DEFAULT '',
    sandbox_name text NOT NULL DEFAULT '',
    method text NOT NULL,
    path text NOT NULL,
    decision text NOT NULL CHECK (decision IN ('allow', 'deny', 'error')),
    status_code integer NOT NULL DEFAULT 0,
    reason text NOT NULL DEFAULT '',
    latency_ms integer NOT NULL DEFAULT 0,
    bytes_in bigint NOT NULL DEFAULT 0,
    bytes_out bigint NOT NULL DEFAULT 0,
    request_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS connector_audit_events_ns_cursor_idx
    ON connector_audit_events (namespace, created_at DESC, id DESC);

CREATE OR REPLACE FUNCTION public.buddy_reject_connector_audit_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'connector_audit_events is append-only';
END;
$$;

DROP TRIGGER IF EXISTS connector_audit_events_no_update ON connector_audit_events;
CREATE TRIGGER connector_audit_events_no_update
    BEFORE UPDATE ON connector_audit_events
    FOR EACH ROW EXECUTE FUNCTION public.buddy_reject_connector_audit_update();

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE
            connector_credentials,
            connectors,
            connector_bindings,
            connector_capabilities,
            connector_capability_bindings
        TO buddy_runtime;
        GRANT SELECT, INSERT ON TABLE connector_audit_events TO buddy_runtime;
        GRANT USAGE, SELECT ON SEQUENCE connector_audit_events_id_seq TO buddy_runtime;
    END IF;
END
$$;
