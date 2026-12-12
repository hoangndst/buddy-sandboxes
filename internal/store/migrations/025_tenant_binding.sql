ALTER TABLE personal_tenant_operations
    ADD COLUMN IF NOT EXISTS tenant_uid text,
    ADD COLUMN IF NOT EXISTS namespace_uid text;
ALTER TABLE namespace_registry ADD COLUMN IF NOT EXISTS verified_until timestamptz;
