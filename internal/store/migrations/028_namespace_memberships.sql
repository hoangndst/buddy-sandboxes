ALTER TABLE namespace_registry
    ADD COLUMN IF NOT EXISTS display_name text;

CREATE TABLE IF NOT EXISTS tenant_memberships (
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (namespace, user_id)
);

CREATE INDEX IF NOT EXISTS tenant_memberships_user_idx
    ON tenant_memberships(user_id);

CREATE UNIQUE INDEX IF NOT EXISTS tenant_memberships_one_owner_idx
    ON tenant_memberships(namespace) WHERE role = 'owner';

INSERT INTO tenant_memberships (namespace, user_id, role)
SELECT DISTINCT ON (namespace) namespace, id, 'owner'
FROM users
WHERE namespace IS NOT NULL
ORDER BY namespace, CASE WHEN role = 'user' THEN 0 ELSE 1 END, created_at ASC, id ASC
ON CONFLICT (namespace, user_id) DO NOTHING;

INSERT INTO tenant_memberships (namespace, user_id, role)
SELECT namespace, id, 'admin'
FROM users
WHERE namespace IS NOT NULL
ON CONFLICT (namespace, user_id) DO NOTHING;

CREATE TABLE IF NOT EXISTS namespace_invitations (
    id text PRIMARY KEY,
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    invited_email text NOT NULL,
    token_hash bytea NOT NULL UNIQUE,
    role text NOT NULL CHECK (role IN ('admin', 'member')),
    invited_by text REFERENCES users(id) ON DELETE SET NULL,
    expires_at timestamptz NOT NULL,
    accepted_by text REFERENCES users(id) ON DELETE SET NULL,
    accepted_at timestamptz,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS namespace_invitations_ns_idx
    ON namespace_invitations(namespace);

CREATE INDEX IF NOT EXISTS namespace_invitations_pending_email_idx
    ON namespace_invitations(namespace, lower(invited_email))
    WHERE accepted_at IS NULL AND revoked_at IS NULL;

ALTER TABLE service_credentials
    ADD COLUMN IF NOT EXISTS namespace text REFERENCES namespace_registry(name) ON DELETE CASCADE;

ALTER TABLE service_credentials
    ALTER COLUMN user_id DROP NOT NULL;

ALTER TABLE service_credentials
    DROP CONSTRAINT IF EXISTS service_credentials_scope_check,
    DROP CONSTRAINT IF EXISTS service_credentials_check,
    DROP CONSTRAINT IF EXISTS service_credentials_scope_target_check,
    ADD CONSTRAINT service_credentials_scope_check CHECK (scope IN ('user', 'sandbox', 'namespace')),
    ADD CONSTRAINT service_credentials_scope_target_check CHECK (
        (scope = 'user' AND user_id IS NOT NULL AND sandbox_name IS NULL)
        OR (scope = 'sandbox' AND user_id IS NOT NULL AND sandbox_name IS NOT NULL)
        OR (scope = 'namespace' AND namespace IS NOT NULL AND sandbox_name IS NULL)
    );

CREATE UNIQUE INDEX IF NOT EXISTS service_credentials_namespace_target_idx
    ON service_credentials(namespace, service, target_key) WHERE scope = 'namespace';

UPDATE service_credentials sc
SET namespace = u.namespace
FROM users u
WHERE sc.scope = 'sandbox' AND sc.namespace IS NULL AND sc.user_id = u.id;

DROP INDEX IF EXISTS service_credentials_sandbox_target_idx;
CREATE UNIQUE INDEX IF NOT EXISTS service_credentials_sandbox_target_idx
    ON service_credentials(user_id, COALESCE(namespace, ''), service, target_key, sandbox_name) WHERE scope = 'sandbox';

ALTER TABLE git_sandbox_bindings
    ADD COLUMN IF NOT EXISTS scope text NOT NULL DEFAULT 'user';

ALTER TABLE git_sandbox_bindings
    DROP CONSTRAINT IF EXISTS git_sandbox_bindings_scope_check,
    ADD CONSTRAINT git_sandbox_bindings_scope_check CHECK (scope IN ('user', 'sandbox', 'namespace'));

ALTER TABLE ws_tickets
    ADD COLUMN IF NOT EXISTS namespace text;
