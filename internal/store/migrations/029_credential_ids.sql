UPDATE service_credentials
SET target_key = 'default-' || substr(id, 1, 12)
WHERE target_key = '';

DROP TRIGGER IF EXISTS provider_credentials_to_service_credentials ON provider_credentials;
DROP FUNCTION IF EXISTS sync_legacy_provider_credential();
DROP TABLE IF EXISTS provider_credentials;

ALTER TABLE service_credentials
    DROP CONSTRAINT IF EXISTS service_credentials_target_key_nonempty_check,
    ADD CONSTRAINT service_credentials_target_key_nonempty_check CHECK (target_key <> '');

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS credential_id text REFERENCES service_credentials(id) ON DELETE SET NULL;

ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS credential_id text;

ALTER TABLE executions
    ADD COLUMN IF NOT EXISTS resolved_credential_id text;

ALTER TABLE broker_capabilities
    ADD COLUMN IF NOT EXISTS credential_id text REFERENCES service_credentials(id) ON DELETE CASCADE;
