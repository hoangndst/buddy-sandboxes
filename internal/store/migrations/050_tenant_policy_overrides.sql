ALTER TABLE personal_tenant_operations
    ADD COLUMN IF NOT EXISTS custom_policy_override boolean NOT NULL DEFAULT false;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT UPDATE (policy_template, custom_policy_override) ON public.personal_tenant_operations TO buddy_runtime;
    END IF;
END $$;
