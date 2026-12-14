UPDATE tasks t
SET credential_id = NULL
FROM service_credentials sc
WHERE sc.scope = 'sandbox'
  AND t.credential_id = sc.id;

DELETE FROM service_credentials
WHERE scope = 'sandbox';

UPDATE git_sandbox_bindings
SET scope = 'namespace'
WHERE scope <> 'namespace';

DROP INDEX IF EXISTS service_credentials_sandbox_target_idx;

ALTER TABLE service_credentials
    DROP CONSTRAINT IF EXISTS service_credentials_scope_check,
    DROP CONSTRAINT IF EXISTS service_credentials_scope_target_check,
    ADD CONSTRAINT service_credentials_scope_check CHECK (scope = 'namespace'),
    ADD CONSTRAINT service_credentials_scope_target_check CHECK (
        scope = 'namespace' AND namespace IS NOT NULL AND sandbox_name IS NULL
    );

ALTER TABLE git_sandbox_bindings
    DROP CONSTRAINT IF EXISTS git_sandbox_bindings_scope_check,
    ADD CONSTRAINT git_sandbox_bindings_scope_check CHECK (scope = 'namespace');
