-- Generalize OAuth/provisioning tables for multi-provider OIDC and deferred identity linking.

ALTER TABLE browser_handoffs
    ADD COLUMN IF NOT EXISTS link_issuer text,
    ADD COLUMN IF NOT EXISTS link_subject text,
    ADD COLUMN IF NOT EXISTS link_provider_login text;

ALTER TABLE external_identities
    ADD COLUMN IF NOT EXISTS email text,
    ADD COLUMN IF NOT EXISTS email_verified boolean NOT NULL DEFAULT false;

ALTER TABLE github_oauth_transactions
    ADD COLUMN IF NOT EXISTS provider_id text NOT NULL DEFAULT 'github',
    ADD COLUMN IF NOT EXISTS issuer text NOT NULL DEFAULT 'https://github.com',
    ADD COLUMN IF NOT EXISTS nonce text,
    ADD COLUMN IF NOT EXISTS redirect_uri text;

ALTER TABLE personal_tenant_operations
    DROP CONSTRAINT IF EXISTS personal_tenant_operations_source_check,
    DROP CONSTRAINT IF EXISTS personal_tenant_operations_action_check;

ALTER TABLE personal_tenant_operations
    ADD CONSTRAINT personal_tenant_operations_source_check
        CHECK (char_length(source) BETWEEN 1 AND 64),
    ADD CONSTRAINT personal_tenant_operations_action_check
        CHECK (char_length(action) BETWEEN 1 AND 64);
