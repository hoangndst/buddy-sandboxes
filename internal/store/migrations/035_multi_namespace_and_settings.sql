CREATE TABLE IF NOT EXISTS system_settings (
    key text PRIMARY KEY,
    value jsonb NOT NULL,
    updated_by text REFERENCES users(id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO system_settings(key, value) VALUES
    ('defaultMaxOwnedNamespaces', '3'::jsonb)
ON CONFLICT (key) DO NOTHING;

INSERT INTO system_settings(key, value)
SELECT 'provisioning.enabled', to_jsonb(enabled) FROM personal_tenant_capacity WHERE id = true
ON CONFLICT (key) DO NOTHING;

INSERT INTO system_settings(key, value)
SELECT 'provisioning.tenantLimit', to_jsonb(tenant_limit) FROM personal_tenant_capacity WHERE id = true
ON CONFLICT (key) DO NOTHING;

INSERT INTO system_settings(key, value)
SELECT 'provisioning.concurrentLimit', to_jsonb(concurrent_limit) FROM personal_tenant_capacity WHERE id = true
ON CONFLICT (key) DO NOTHING;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS max_owned_namespaces integer NULL CHECK (max_owned_namespaces >= 0);

ALTER TABLE personal_tenant_slots
    ADD COLUMN IF NOT EXISTS namespace text;

UPDATE personal_tenant_slots s
SET namespace = op.namespace
FROM personal_tenant_operations op
WHERE s.operation_id = op.id
  AND s.namespace IS NULL;

DELETE FROM personal_tenant_slots WHERE namespace IS NULL;

ALTER TABLE personal_tenant_slots
    ALTER COLUMN namespace SET NOT NULL,
    DROP CONSTRAINT IF EXISTS personal_tenant_slots_pkey,
    ADD CONSTRAINT personal_tenant_slots_pkey PRIMARY KEY (namespace);

CREATE INDEX IF NOT EXISTS personal_tenant_slots_user_idx
    ON personal_tenant_slots(user_id);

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

        -- Migrate provisioning ownership and slot attribution for namespaces retained by a new owner.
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
            ORDER BY m.namespace, u.id ASC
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
    IF to_regclass('tenant_private.signing_key') IS NOT NULL THEN
        CREATE OR REPLACE FUNCTION public.buddy_tenant_proof(operation text, snapshot text)
        RETURNS text LANGUAGE sql SECURITY DEFINER STABLE SET search_path = pg_catalog, pg_temp AS $fn$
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
        $fn$;
        REVOKE ALL ON FUNCTION public.buddy_tenant_proof(text,text) FROM PUBLIC;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
            GRANT EXECUTE ON FUNCTION public.buddy_tenant_proof(text,text) TO buddy_runtime;
        END IF;
    END IF;
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT EXECUTE ON FUNCTION public.buddy_cleanup_provisioning_records(text, text) TO buddy_runtime;
        GRANT SELECT, INSERT, UPDATE ON TABLE public.system_settings TO buddy_runtime;
    END IF;
END $$;
