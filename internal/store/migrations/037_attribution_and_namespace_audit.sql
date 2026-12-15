-- Add namespace-scoped audit events and resource attribution columns.
CREATE TABLE IF NOT EXISTS namespace_audit_events (
    id                 bigserial PRIMARY KEY,
    event_id           text NOT NULL UNIQUE,
    namespace          text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    occurred_at        timestamptz NOT NULL DEFAULT now(),
    created_at         timestamptz NOT NULL DEFAULT now(),

    actor_user_id      text REFERENCES users(id) ON DELETE SET NULL,
    actor_display_name text NOT NULL DEFAULT '',
    actor_email        text NOT NULL DEFAULT '',
    actor_type         text NOT NULL CHECK (actor_type IN ('user', 'cli', 'session', 'api_token', 'system')),

    request_id         text NOT NULL DEFAULT '',
    source_ip          text NOT NULL DEFAULT '',
    user_agent         text NOT NULL DEFAULT '',

    action             text NOT NULL,
    outcome            text NOT NULL CHECK (outcome IN ('succeeded', 'denied', 'failed')),
    status_code        integer NOT NULL DEFAULT 200,
    reason             text NOT NULL DEFAULT '',

    resource_type      text NOT NULL,
    resource_id        text NOT NULL DEFAULT '',
    resource_name      text NOT NULL DEFAULT '',

    changed_fields     text[] NOT NULL DEFAULT ARRAY[]::text[],
    metadata           jsonb NOT NULL DEFAULT '{}'::jsonb,

    CHECK (octet_length(metadata::text) <= 16384),
    CHECK (cardinality(changed_fields) <= 64)
);

CREATE INDEX IF NOT EXISTS namespace_audit_events_ns_cursor_idx
    ON namespace_audit_events(namespace, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS namespace_audit_events_ns_action_idx
    ON namespace_audit_events(namespace, action, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS namespace_audit_events_ns_resource_idx
    ON namespace_audit_events(namespace, resource_type, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS namespace_audit_events_ns_actor_idx
    ON namespace_audit_events(namespace, actor_user_id, created_at DESC, id DESC)
    WHERE actor_user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS namespace_audit_events_created_at_idx
    ON namespace_audit_events(created_at);

CREATE OR REPLACE FUNCTION public.buddy_reject_namespace_audit_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'namespace_audit_events is append-only';
END;
$$;

DROP TRIGGER IF EXISTS namespace_audit_events_no_update ON namespace_audit_events;
CREATE TRIGGER namespace_audit_events_no_update
    BEFORE UPDATE ON namespace_audit_events
    FOR EACH ROW EXECUTE FUNCTION public.buddy_reject_namespace_audit_update();

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS created_by text REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS updated_by text REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE service_credentials
    ADD COLUMN IF NOT EXISTS created_by text REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS updated_by text REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS updated_by text REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE git_sandbox_bindings
    ADD COLUMN IF NOT EXISTS created_by text REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS updated_by text REFERENCES users(id) ON DELETE SET NULL;

DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, DELETE ON public.namespace_audit_events TO buddy_runtime;
        GRANT USAGE, SELECT ON SEQUENCE public.namespace_audit_events_id_seq TO buddy_runtime;
    END IF;
END $$;
