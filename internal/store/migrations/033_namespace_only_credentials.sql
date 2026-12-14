UPDATE service_credentials sc
SET scope = 'namespace',
    namespace = chosen.namespace,
    user_id = NULL
FROM (
    SELECT DISTINCT ON (u.namespace, sc2.service, sc2.target_key)
           sc2.id, u.namespace
    FROM service_credentials sc2
    JOIN users u ON u.id = sc2.user_id
    JOIN namespace_registry nr ON nr.name = u.namespace
    WHERE sc2.scope = 'user'
      AND NOT EXISTS (
          SELECT 1 FROM service_credentials existing
          WHERE existing.scope = 'namespace'
            AND existing.namespace = u.namespace
            AND existing.service = sc2.service
            AND existing.target_key = sc2.target_key
      )
    ORDER BY u.namespace, sc2.service, sc2.target_key, sc2.updated_at DESC, sc2.id ASC
) chosen
WHERE sc.id = chosen.id;

DELETE FROM service_credentials
WHERE scope = 'user';

DROP INDEX IF EXISTS service_credentials_user_target_idx;

ALTER TABLE service_credentials
    DROP CONSTRAINT IF EXISTS service_credentials_scope_check,
    DROP CONSTRAINT IF EXISTS service_credentials_scope_target_check,
    ADD CONSTRAINT service_credentials_scope_check CHECK (scope IN ('sandbox', 'namespace')),
    ADD CONSTRAINT service_credentials_scope_target_check CHECK (
        (scope = 'sandbox' AND user_id IS NOT NULL AND sandbox_name IS NOT NULL)
        OR (scope = 'namespace' AND namespace IS NOT NULL AND sandbox_name IS NULL)
    );
