UPDATE agents
SET owner_kind = 'namespace'
WHERE owner_kind = 'user' AND COALESCE(owner_namespace, '') <> '';

UPDATE agents
SET owner_kind = 'platform'
WHERE owner_kind = 'user' AND COALESCE(owner_namespace, '') = '';

UPDATE agents
SET credential_id = NULL
WHERE owner_kind = 'namespace'
  AND credential_id IS NOT NULL
  AND EXISTS (
      SELECT 1 FROM service_credentials sc
      WHERE sc.id = agents.credential_id AND sc.scope <> 'namespace'
  );

ALTER TABLE agents
    ALTER COLUMN owner_kind SET DEFAULT 'namespace';

ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS model_name text;
