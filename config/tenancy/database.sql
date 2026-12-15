-- Run as the migration owner after applying the schema. Never run as the API role.
BEGIN;
CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public;
CREATE SCHEMA IF NOT EXISTS tenant_private;
REVOKE ALL ON SCHEMA tenant_private FROM PUBLIC;
CREATE TABLE IF NOT EXISTS tenant_private.signing_key (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    secret bytea NOT NULL DEFAULT public.gen_random_bytes(32)
);
INSERT INTO tenant_private.signing_key(singleton) VALUES(true) ON CONFLICT DO NOTHING;

CREATE OR REPLACE FUNCTION public.buddy_tenant_proof(operation text, snapshot text)
RETURNS text LANGUAGE sql SECURITY DEFINER STABLE SET search_path = pg_catalog, pg_temp AS $$
    SELECT encode(public.hmac(convert_to('buddy-tenant-v1|buddy-sandboxes-system|' ||
        o.namespace || '|' || o.id || '|' || o.user_id || '|' || o.policy_version || '|' || encode(sha256(convert_to(snapshot,'UTF8')),'hex'),'UTF8'),
        k.secret,'sha256'),'hex')
    FROM public.personal_tenant_operations o
    JOIN public.personal_tenant_slots s ON s.operation_id=o.id AND s.user_id=o.user_id
    CROSS JOIN tenant_private.signing_key k
    WHERE snapshot::jsonb=o.policy_template AND o.id=operation AND o.status IN ('pending','retry_backoff','ready','repair_required')
      AND o.policy_version ~ '^[a-zA-Z0-9][-_.a-zA-Z0-9]{0,62}$'
      AND o.namespace ~ '^buddy-[a-z2-7]{26}$'
      AND o.id ~ '^op_[a-z2-7]{26}$' AND o.user_id ~ '^[A-Za-z0-9_-]{16,64}$'
$$;
REVOKE ALL ON FUNCTION public.buddy_tenant_proof(text,text) FROM PUBLIC;
CREATE OR REPLACE FUNCTION public.buddy_release_failed_tenant_slot(operation text)
RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    DELETE FROM public.personal_tenant_slots s
    USING public.personal_tenant_operations o
    WHERE s.operation_id = o.id
      AND s.user_id = o.user_id
      AND o.id = operation
      AND o.status = 'conflict'
$$;
REVOKE ALL ON FUNCTION public.buddy_release_failed_tenant_slot(text) FROM PUBLIC;
CREATE OR REPLACE FUNCTION public.buddy_cleanup_provisioning_records(target_user_id text, target_namespace text)
RETURNS void
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
DECLARE
    op_ids text[];
BEGIN
    IF COALESCE(target_user_id, '') <> '' THEN
        SELECT COALESCE(array_agg(op.id), ARRAY[]::text[])
        INTO op_ids
        FROM public.personal_tenant_operations op
        JOIN public.tenant_memberships m
          ON m.namespace = op.namespace AND m.role = 'owner' AND m.user_id <> target_user_id
        WHERE op.user_id = target_user_id;

        IF array_length(op_ids, 1) IS NOT NULL THEN
            DELETE FROM public.browser_handoffs WHERE operation_id = ANY(op_ids);
            DELETE FROM public.login_attempts WHERE operation_id = ANY(op_ids);
            DELETE FROM public.external_identities WHERE operation_id = ANY(op_ids);
            DELETE FROM public.provisioning_idempotency WHERE operation_id = ANY(op_ids);
        END IF;

        UPDATE public.personal_tenant_slots s
        SET user_id = owner_info.user_id
        FROM public.personal_tenant_operations op
        JOIN (
            SELECT DISTINCT ON (m.namespace) m.namespace, u.id AS user_id
            FROM public.tenant_memberships m
            JOIN public.users u ON u.id = m.user_id
            WHERE m.role = 'owner'
              AND m.user_id <> target_user_id
            ORDER BY m.namespace, u.id ASC
        ) owner_info ON owner_info.namespace = op.namespace
        WHERE s.operation_id = op.id
          AND op.user_id = target_user_id;

        UPDATE public.personal_tenant_operations op
        SET user_id = owner_info.user_id,
            email = owner_info.email,
            display_name = owner_info.display_name,
            issuer = NULL,
            subject = NULL,
            updated_at = now()
        FROM (
            SELECT DISTINCT ON (m.namespace) m.namespace, u.id AS user_id, u.email, u.display_name
            FROM public.tenant_memberships m
            JOIN public.users u ON u.id = m.user_id
            WHERE m.role = 'owner'
              AND m.user_id <> target_user_id
        ) owner_info
        WHERE op.user_id = target_user_id
          AND op.namespace = owner_info.namespace;

        DELETE FROM public.personal_tenant_slots WHERE user_id = target_user_id;
    END IF;

    SELECT COALESCE(array_agg(op.id), ARRAY[]::text[])
    INTO op_ids
    FROM public.personal_tenant_operations op
    WHERE (
        COALESCE(target_user_id, '') <> ''
        AND op.user_id = target_user_id
        AND NOT EXISTS (
            SELECT 1 FROM public.tenant_memberships m
            WHERE m.namespace = op.namespace AND m.user_id <> target_user_id
        )
    ) OR (COALESCE(target_namespace, '') <> '' AND op.namespace = target_namespace);

    IF array_length(op_ids, 1) IS NOT NULL THEN
        DELETE FROM public.browser_handoffs WHERE operation_id = ANY(op_ids);
        DELETE FROM public.login_attempts WHERE operation_id = ANY(op_ids);
        DELETE FROM public.external_identities WHERE operation_id = ANY(op_ids);
        DELETE FROM public.personal_tenant_slots WHERE operation_id = ANY(op_ids);
        DELETE FROM public.provisioning_idempotency WHERE operation_id = ANY(op_ids);
        DELETE FROM public.personal_tenant_operations WHERE id = ANY(op_ids);
    END IF;
END;
$$;
REVOKE ALL ON FUNCTION public.buddy_cleanup_provisioning_records(text, text) FROM PUBLIC;
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='buddy_runtime') THEN
        CREATE ROLE buddy_runtime NOLOGIN;
    END IF;
END $$;
GRANT USAGE ON SCHEMA public TO buddy_runtime;
GRANT SELECT ON public.schema_migrations, public.personal_tenant_slots, public.personal_tenant_operations,
    public.provisioning_idempotency TO buddy_runtime;
GRANT SELECT,INSERT,UPDATE,DELETE ON public.users, public.auth_tokens,
    public.namespace_registry, public.broker_capabilities, public.service_credentials, public.ws_tickets,
    public.git_sandbox_bindings, public.executions, public.git_clone_claims, public.agent_memories,
    public.harnesses, public.sandbox_sessions, public.cli_device_rate_limits, public.tasks,
    public.cli_device_authorizations, public.agents, public.external_identities,
    public.github_oauth_transactions, public.browser_handoffs, public.login_attempts,
    public.tenant_memberships, public.namespace_invitations TO buddy_runtime;
GRANT SELECT,INSERT,UPDATE ON public.system_settings TO buddy_runtime;
GRANT SELECT,UPDATE ON public.personal_tenant_capacity TO buddy_runtime;
GRANT SELECT,INSERT ON public.audit_events TO buddy_runtime;
GRANT SELECT,INSERT,DELETE ON public.namespace_audit_events TO buddy_runtime;
GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO buddy_runtime;
REVOKE INSERT,UPDATE,DELETE ON public.schema_migrations,public.personal_tenant_slots,
    public.personal_tenant_operations,public.provisioning_idempotency FROM buddy_runtime;
GRANT INSERT ON public.personal_tenant_slots,public.personal_tenant_operations,public.provisioning_idempotency TO buddy_runtime;
GRANT UPDATE(status,stage,attempts,retry_at,lease_owner,lease_id,lease_generation,lease_expires_at,
    failure_code,updated_at,tenant_uid,namespace_uid) ON public.personal_tenant_operations TO buddy_runtime;
GRANT EXECUTE ON FUNCTION public.buddy_tenant_proof(text,text), public.buddy_release_failed_tenant_slot(text), public.buddy_cleanup_provisioning_records(text,text) TO buddy_runtime;
COMMIT;
