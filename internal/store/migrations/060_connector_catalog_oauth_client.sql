-- Add optional platform-level default OAuth 2.1 client credentials on connector_catalog
-- so all namespaces can use 1-click OAuth for providers that restrict dynamic client registration.
ALTER TABLE connector_catalog
    ADD COLUMN IF NOT EXISTS default_oauth_client_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS default_oauth_client_secret_ciphertext BYTEA,
    ADD COLUMN IF NOT EXISTS default_oauth_client_secret_key_version INTEGER,
    ADD COLUMN IF NOT EXISTS default_oauth_scope TEXT NOT NULL DEFAULT '';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint c
        WHERE c.conrelid = 'connector_catalog'::regclass
          AND c.conname = 'connector_catalog_oauth_secret_pair_check'
    ) THEN
        ALTER TABLE connector_catalog
            ADD CONSTRAINT connector_catalog_oauth_secret_pair_check
            CHECK (
                (default_oauth_client_secret_ciphertext IS NULL AND default_oauth_client_secret_key_version IS NULL)
                OR
                (default_oauth_client_secret_ciphertext IS NOT NULL AND default_oauth_client_secret_key_version IS NOT NULL)
            );
    END IF;
END
$$;
