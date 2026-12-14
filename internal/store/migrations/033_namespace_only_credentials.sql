INSERT INTO service_credentials (
    id, user_id, namespace, service, scope, sandbox_name, target_key,
    ciphertext, key_version, options, expires_at, created_at, updated_at
)
SELECT DISTINCT ON (sc.user_id, bc.namespace, sc.service, sc.target_key, bc.sandbox_name)
    'sbx_' || substr(md5(sc.id || ':' || bc.namespace || ':' || bc.sandbox_name), 1, 24),
    sc.user_id,
    bc.namespace,
    sc.service,
    'sandbox',
    bc.sandbox_name,
    CASE
        WHEN sc.service <> 'github' AND EXISTS (
            SELECT 1 FROM service_credentials existing
            WHERE existing.scope = 'sandbox'
              AND existing.user_id = sc.user_id
              AND COALESCE(existing.namespace, '') = bc.namespace
              AND existing.service = sc.service
              AND existing.target_key = sc.target_key
              AND existing.sandbox_name = bc.sandbox_name
        ) THEN left(sc.target_key, 50) || '-' || substr(md5(sc.id || ':' || bc.namespace || ':' || bc.sandbox_name), 1, 12)
        ELSE sc.target_key
    END,
    sc.ciphertext,
    sc.key_version,
    sc.options,
    NULL,
    sc.created_at,
    sc.updated_at
FROM broker_capabilities bc
JOIN service_credentials sc ON sc.id = bc.credential_id
LEFT JOIN users u ON u.id = sc.user_id
WHERE sc.scope = 'user'
  AND bc.state IN ('pending', 'active')
  AND bc.namespace <> ''
  AND bc.namespace <> COALESCE(u.namespace, '')
ORDER BY sc.user_id, bc.namespace, sc.service, sc.target_key, bc.sandbox_name, bc.created_at DESC
ON CONFLICT DO NOTHING;

UPDATE broker_capabilities bc
SET credential_id = sbx.id,
    credential_key = sbx.target_key
FROM service_credentials sc
LEFT JOIN users u ON u.id = sc.user_id,
service_credentials sbx
WHERE bc.credential_id = sc.id
  AND sc.scope = 'user'
  AND bc.state IN ('pending', 'active')
  AND bc.namespace <> ''
  AND bc.namespace <> COALESCE(u.namespace, '')
  AND sbx.id = 'sbx_' || substr(md5(sc.id || ':' || bc.namespace || ':' || bc.sandbox_name), 1, 24)
  AND sbx.scope = 'sandbox';

INSERT INTO service_credentials (
    id, user_id, namespace, service, scope, sandbox_name, target_key,
    ciphertext, key_version, options, expires_at, created_at, updated_at
)
SELECT DISTINCT ON (sc.user_id, gsb.namespace, sc.service, sc.target_key, gsb.sandbox_name)
    'sbx_' || substr(md5(sc.id || ':' || gsb.namespace || ':' || gsb.sandbox_name), 1, 24),
    sc.user_id,
    gsb.namespace,
    sc.service,
    'sandbox',
    gsb.sandbox_name,
    sc.target_key,
    sc.ciphertext,
    sc.key_version,
    sc.options,
    gsb.expires_at,
    sc.created_at,
    sc.updated_at
FROM git_sandbox_bindings gsb
JOIN service_credentials sc ON sc.id = gsb.credential_id
LEFT JOIN users u ON u.id = sc.user_id
WHERE sc.scope = 'user'
  AND gsb.state IN ('pending', 'bound')
  AND gsb.namespace <> ''
  AND gsb.namespace <> COALESCE(u.namespace, '')
ORDER BY sc.user_id, gsb.namespace, sc.service, sc.target_key, gsb.sandbox_name, gsb.created_at DESC
ON CONFLICT DO NOTHING;

UPDATE git_sandbox_bindings gsb
SET credential_id = sbx.id,
    scope = 'sandbox'
FROM service_credentials sc
LEFT JOIN users u ON u.id = sc.user_id,
service_credentials sbx
WHERE gsb.credential_id = sc.id
  AND sc.scope = 'user'
  AND gsb.state IN ('pending', 'bound')
  AND gsb.namespace <> ''
  AND gsb.namespace <> COALESCE(u.namespace, '')
  AND sbx.scope = 'sandbox'
  AND sbx.user_id = sc.user_id
  AND COALESCE(sbx.namespace, '') = gsb.namespace
  AND sbx.service = sc.service
  AND sbx.target_key = sc.target_key
  AND sbx.sandbox_name = gsb.sandbox_name;

INSERT INTO service_credentials (
    id, user_id, namespace, service, scope, sandbox_name, target_key,
    ciphertext, key_version, options, expires_at, created_at, updated_at
)
SELECT DISTINCT ON (t.namespace, sc.service, sc.target_key)
    'ns_' || substr(md5(sc.id || ':' || t.namespace), 1, 24),
    NULL,
    t.namespace,
    sc.service,
    'namespace',
    NULL,
    sc.target_key,
    sc.ciphertext,
    sc.key_version,
    sc.options,
    NULL,
    sc.created_at,
    sc.updated_at
FROM tasks t
JOIN namespace_registry nr ON nr.name = t.namespace
JOIN service_credentials sc ON sc.id = t.credential_id
LEFT JOIN users u ON u.id = sc.user_id
WHERE sc.scope = 'user'
  AND t.status IN ('pending', 'running')
  AND t.namespace <> ''
  AND t.namespace <> COALESCE(u.namespace, '')
  AND NOT EXISTS (
      SELECT 1 FROM service_credentials existing
      WHERE existing.scope = 'namespace'
        AND existing.namespace = t.namespace
        AND existing.service = sc.service
        AND existing.target_key = sc.target_key
  )
ORDER BY t.namespace, sc.service, sc.target_key, sc.updated_at DESC, sc.id ASC
ON CONFLICT DO NOTHING;

INSERT INTO service_credentials (
    id, user_id, namespace, service, scope, sandbox_name, target_key,
    ciphertext, key_version, options, expires_at, created_at, updated_at
)
SELECT DISTINCT ON (t.namespace, sc.id)
    'ns_' || substr(md5(sc.id || ':' || t.namespace), 1, 24),
    NULL,
    t.namespace,
    sc.service,
    'namespace',
    NULL,
    left(sc.target_key, 50) || '-' || substr(md5(sc.id || ':' || t.namespace), 1, 12),
    sc.ciphertext,
    sc.key_version,
    sc.options,
    NULL,
    sc.created_at,
    sc.updated_at
FROM tasks t
JOIN namespace_registry nr ON nr.name = t.namespace
JOIN service_credentials sc ON sc.id = t.credential_id
LEFT JOIN users u ON u.id = sc.user_id
WHERE sc.scope = 'user'
  AND sc.service <> 'github'
  AND t.status IN ('pending', 'running')
  AND t.namespace <> ''
  AND t.namespace <> COALESCE(u.namespace, '')
  AND NOT EXISTS (
      SELECT 1 FROM service_credentials existing
      WHERE existing.id = 'ns_' || substr(md5(sc.id || ':' || t.namespace), 1, 24)
  )
  AND NOT EXISTS (
      SELECT 1 FROM service_credentials existing
      WHERE existing.scope = 'namespace'
        AND existing.namespace = t.namespace
        AND existing.service = sc.service
        AND existing.target_key = left(sc.target_key, 50) || '-' || substr(md5(sc.id || ':' || t.namespace), 1, 12)
  )
ORDER BY t.namespace, sc.id
ON CONFLICT DO NOTHING;

UPDATE tasks t
SET credential_id = COALESCE(
    (
        SELECT copy.id
        FROM service_credentials copy
        WHERE copy.id = 'ns_' || substr(md5(sc.id || ':' || t.namespace), 1, 24)
          AND copy.scope = 'namespace'
          AND copy.namespace = t.namespace
        LIMIT 1
    ),
    (
        SELECT existing.id
        FROM service_credentials existing
        WHERE existing.scope = 'namespace'
          AND existing.namespace = t.namespace
          AND existing.service = sc.service
          AND existing.target_key = sc.target_key
        LIMIT 1
    )
)
FROM service_credentials sc
LEFT JOIN users u ON u.id = sc.user_id
WHERE t.credential_id = sc.id
  AND sc.scope = 'user'
  AND t.status IN ('pending', 'running')
  AND t.namespace <> ''
  AND t.namespace <> COALESCE(u.namespace, '')
  AND (
      EXISTS (
          SELECT 1 FROM service_credentials copy
          WHERE copy.id = 'ns_' || substr(md5(sc.id || ':' || t.namespace), 1, 24)
            AND copy.scope = 'namespace'
            AND copy.namespace = t.namespace
      )
      OR EXISTS (
          SELECT 1 FROM service_credentials existing
          WHERE existing.scope = 'namespace'
            AND existing.namespace = t.namespace
            AND existing.service = sc.service
            AND existing.target_key = sc.target_key
      )
  );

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
