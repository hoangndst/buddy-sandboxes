ALTER TABLE namespace_registry
    ADD COLUMN IF NOT EXISTS ready boolean NOT NULL DEFAULT true;

CREATE INDEX IF NOT EXISTS namespace_registry_ready_idx ON namespace_registry(name) WHERE ready=true;

CREATE TABLE IF NOT EXISTS personal_tenant_capacity (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    enabled boolean NOT NULL DEFAULT false,
    tenant_limit integer NOT NULL DEFAULT 0 CHECK (tenant_limit >= 0),
    concurrent_limit integer NOT NULL DEFAULT 0 CHECK (concurrent_limit >= 0),
    policy_version text NOT NULL DEFAULT 'v1',
    updated_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO personal_tenant_capacity(id) VALUES (true) ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS personal_tenant_operations (
    id text PRIMARY KEY,
    user_id text NOT NULL,
    namespace text NOT NULL UNIQUE,
    display_name text NOT NULL,
    source text NOT NULL CHECK (source IN ('admin', 'github')),
    actor_user_id text,
    issuer text,
    subject text,
    action text NOT NULL CHECK (action IN ('create_user', 'github_login', 'link_github')),
    idempotency_key_hash bytea NOT NULL,
    payload_hash bytea NOT NULL,
    policy_version text NOT NULL,
    status text NOT NULL CHECK (status IN ('pending', 'retry_backoff', 'ready', 'conflict', 'repair_required', 'cancelled')),
    stage text NOT NULL DEFAULT 'reserved',
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    retry_at timestamptz,
    lease_owner text,
    lease_id text,
    lease_generation bigint NOT NULL DEFAULT 0 CHECK (lease_generation >= 0),
    lease_expires_at timestamptz,
    failure_code text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((issuer IS NULL) = (subject IS NULL)),
    CHECK ((lease_owner IS NULL) = (lease_id IS NULL)),
    CHECK ((lease_owner IS NULL) = (lease_expires_at IS NULL))
);

CREATE INDEX IF NOT EXISTS personal_tenant_operations_claim_idx
    ON personal_tenant_operations(status, retry_at, lease_expires_at, created_at)
    WHERE status IN ('pending', 'retry_backoff');
CREATE INDEX IF NOT EXISTS personal_tenant_operations_user_idx
    ON personal_tenant_operations(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS personal_tenant_slots (
    user_id text PRIMARY KEY,
    operation_id text NOT NULL UNIQUE REFERENCES personal_tenant_operations(id),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS external_identities (
    issuer text NOT NULL,
    subject text NOT NULL,
    user_id text NOT NULL,
    operation_id text REFERENCES personal_tenant_operations(id),
    provider_login text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('pending', 'active', 'disabled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (issuer, subject),
    CHECK ((status = 'pending') = (operation_id IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS external_identities_user_idx ON external_identities(user_id);

CREATE TABLE IF NOT EXISTS provisioning_idempotency (
    idempotency_key_hash bytea PRIMARY KEY,
    actor_user_id text,
    source text NOT NULL,
    action text NOT NULL,
    payload_hash bytea NOT NULL,
    operation_id text NOT NULL UNIQUE REFERENCES personal_tenant_operations(id),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS github_oauth_transactions (
    id text PRIMARY KEY,
    state_hash bytea NOT NULL UNIQUE,
    pkce_verifier_ciphertext bytea NOT NULL,
    pkce_key_version integer NOT NULL CHECK (pkce_key_version > 0),
    handoff_challenge text NOT NULL,
    intent text NOT NULL CHECK (intent IN ('login', 'link')),
    link_user_id text,
    ui_callback text NOT NULL,
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    result_code text,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((intent = 'link') = (link_user_id IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS github_oauth_transactions_expiry_idx ON github_oauth_transactions(expires_at);

CREATE TABLE IF NOT EXISTS browser_handoffs (
    id text PRIMARY KEY,
    code_hash bytea NOT NULL UNIQUE,
    verifier_challenge text NOT NULL,
    user_id text,
    operation_id text REFERENCES personal_tenant_operations(id),
    intent text NOT NULL CHECK (intent IN ('login', 'link')),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((user_id IS NULL) = (operation_id IS NOT NULL))
);

CREATE TABLE IF NOT EXISTS login_attempts (
    id text PRIMARY KEY,
    capability_hash bytea NOT NULL UNIQUE,
    operation_id text NOT NULL REFERENCES personal_tenant_operations(id),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
