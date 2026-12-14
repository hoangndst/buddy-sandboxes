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

UPDATE service_credentials sc
SET scope = 'namespace',
    namespace = u.namespace,
    user_id = NULL,
    target_key = left(sc.target_key, 50) || '-' || substr(sc.id, 1, 12)
FROM users u
JOIN namespace_registry nr ON nr.name = u.namespace
WHERE sc.scope = 'user'
  AND sc.service <> 'github'
  AND u.id = sc.user_id
  AND NOT EXISTS (
      SELECT 1 FROM service_credentials existing
      WHERE existing.scope = 'namespace'
        AND existing.namespace = u.namespace
        AND existing.service = sc.service
        AND existing.target_key = left(sc.target_key, 50) || '-' || substr(sc.id, 1, 12)
  );

UPDATE broker_capabilities bc
SET credential_key = sc.target_key
FROM service_credentials sc
WHERE bc.credential_id = sc.id
  AND bc.credential_key <> sc.target_key;

UPDATE git_sandbox_bindings gsb
SET credential_id = winner.id,
    scope = 'namespace'
FROM service_credentials loser
JOIN users u ON u.id = loser.user_id
JOIN service_credentials winner
  ON winner.scope = 'namespace'
 AND winner.namespace = u.namespace
 AND winner.service = loser.service
 AND winner.target_key = loser.target_key
WHERE loser.scope = 'user'
  AND gsb.credential_id = loser.id;

UPDATE broker_capabilities bc
SET credential_id = winner.id
FROM service_credentials loser
JOIN users u ON u.id = loser.user_id
JOIN service_credentials winner
  ON winner.scope = 'namespace'
 AND winner.namespace = u.namespace
 AND winner.service = loser.service
 AND winner.target_key = loser.target_key
WHERE loser.scope = 'user'
  AND bc.credential_id = loser.id;

UPDATE tasks t
SET credential_id = winner.id
FROM service_credentials loser
JOIN users u ON u.id = loser.user_id
JOIN service_credentials winner
  ON winner.scope = 'namespace'
 AND winner.namespace = u.namespace
 AND winner.service = loser.service
 AND winner.target_key = loser.target_key
WHERE loser.scope = 'user'
  AND t.credential_id = loser.id;

UPDATE tasks t
SET credential_id = NULL
FROM service_credentials loser
WHERE loser.scope = 'user'
  AND t.credential_id = loser.id;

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
