DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON public.tenant_memberships, public.namespace_invitations TO buddy_runtime;
    END IF;
END $$;
