DROP INDEX IF EXISTS users_namespace_unique;

CREATE OR REPLACE FUNCTION public.buddy_cleanup_provisioning_records(target_user_id text, target_namespace text)
RETURNS void
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
DECLARE
    op_ids text[];
BEGIN
    SELECT COALESCE(array_agg(id), ARRAY[]::text[])
    INTO op_ids
    FROM public.personal_tenant_operations
    WHERE (COALESCE(target_user_id, '') <> '' AND user_id = target_user_id)
       OR (COALESCE(target_namespace, '') <> '' AND namespace = target_namespace);

    IF array_length(op_ids, 1) IS NOT NULL THEN
        DELETE FROM public.browser_handoffs WHERE operation_id = ANY(op_ids);
        DELETE FROM public.login_attempts WHERE operation_id = ANY(op_ids);
        DELETE FROM public.external_identities WHERE operation_id = ANY(op_ids);
        DELETE FROM public.personal_tenant_slots WHERE operation_id = ANY(op_ids);
        DELETE FROM public.provisioning_idempotency WHERE operation_id = ANY(op_ids);
        DELETE FROM public.personal_tenant_operations WHERE id = ANY(op_ids);
    END IF;

    IF COALESCE(target_user_id, '') <> '' THEN
        DELETE FROM public.personal_tenant_slots WHERE user_id = target_user_id;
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
