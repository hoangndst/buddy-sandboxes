ALTER TABLE broker_capabilities
    ADD COLUMN IF NOT EXISTS credential_id text REFERENCES service_credentials(id) ON DELETE CASCADE;

UPDATE broker_capabilities bc
SET credential_id = (
    SELECT sc.id
    FROM service_credentials sc
    WHERE sc.service = bc.service
      AND sc.target_key = bc.credential_key
      AND (
          (sc.user_id = bc.user_id AND ((sc.scope = 'sandbox' AND sc.sandbox_name = bc.sandbox_name AND (COALESCE(bc.namespace, '') = '' OR sc.namespace = bc.namespace OR sc.namespace IS NULL)) OR sc.scope = 'user'))
          OR (COALESCE(bc.namespace, '') <> '' AND sc.scope = 'namespace' AND sc.namespace = bc.namespace)
      )
    ORDER BY CASE WHEN sc.scope = 'sandbox' THEN 0 WHEN sc.scope = 'user' THEN 1 ELSE 2 END
    LIMIT 1
)
WHERE bc.credential_id IS NULL;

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
