DROP INDEX IF EXISTS users_namespace_unique;

ALTER TABLE namespace_registry
    ADD COLUMN IF NOT EXISTS deleting_at timestamptz;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS deleting_at timestamptz;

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
        -- Revoke any unconsumed OAuth capabilities and idempotency links for operations
        -- whose ownership is about to be migrated to a new namespace owner.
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

            -- Keep capacity accounting intact for surviving transferred Tenants without
            -- colliding with the new owner's existing personal_tenant_slots primary key.
            UPDATE public.personal_tenant_slots s
            SET user_id = 'ns:' || op.namespace
            FROM public.personal_tenant_operations op
            WHERE s.operation_id = op.id
              AND s.operation_id = ANY(op_ids);
        END IF;

        -- Migrate provisioning ownership for namespaces retained by a new owner after ownership transfer.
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
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT EXECUTE ON FUNCTION public.buddy_cleanup_provisioning_records(text, text) TO buddy_runtime;
    END IF;
END $$;
