ALTER TABLE personal_tenant_operations
    ADD COLUMN IF NOT EXISTS policy_template jsonb NOT NULL DEFAULT '{}'::jsonb;
