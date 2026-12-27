-- OAuth 2.1 + PKCE support for remote MCP connectors.
DO $$
DECLARE
    constraint_name text;
BEGIN
    FOR constraint_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'connector_credentials'::regclass
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) ILIKE '%auth_type%'
    LOOP
        EXECUTE format('ALTER TABLE connector_credentials DROP CONSTRAINT %I', constraint_name);
    END LOOP;
END
$$;

ALTER TABLE connector_credentials
    ADD CONSTRAINT connector_credentials_auth_type_check
    CHECK (auth_type IN ('bearer', 'header', 'query', 'basic', 'path_token', 'oauth2'));

CREATE TABLE IF NOT EXISTS connector_oauth_states (
    state_hash bytea PRIMARY KEY,
    namespace text NOT NULL,
    user_id text NOT NULL,
    connector_id text NOT NULL,
    credential_id text NOT NULL,
    code_verifier_ciphertext bytea NOT NULL,
    code_verifier_key_version integer NOT NULL,
    authorization_endpoint text NOT NULL,
    token_endpoint text NOT NULL,
    resource text NOT NULL DEFAULT '',
    client_id text NOT NULL,
    client_secret_ciphertext bytea,
    client_secret_key_version integer NOT NULL DEFAULT 0,
    redirect_uri text NOT NULL,
    scope text NOT NULL DEFAULT '',
    return_to text NOT NULL DEFAULT '',
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (namespace, connector_id)
        REFERENCES connectors(namespace, id)
        ON DELETE CASCADE,
    FOREIGN KEY (namespace, credential_id)
        REFERENCES connector_credentials(namespace, id)
        ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS connector_oauth_states_expires_idx
    ON connector_oauth_states (expires_at);

CREATE TABLE IF NOT EXISTS connector_oauth_tokens (
    credential_id text PRIMARY KEY,
    namespace text NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'connected', 'expired', 'disconnected')),
    token_endpoint text NOT NULL DEFAULT '',
    client_id text NOT NULL DEFAULT '',
    client_secret_ciphertext bytea,
    client_secret_key_version integer NOT NULL DEFAULT 0,
    access_token_ciphertext bytea,
    access_token_key_version integer NOT NULL DEFAULT 0,
    refresh_token_ciphertext bytea,
    refresh_token_key_version integer NOT NULL DEFAULT 0,
    token_type text NOT NULL DEFAULT 'Bearer',
    scope text NOT NULL DEFAULT '',
    expires_at timestamptz,
    last_refreshed_at timestamptz,
    refresh_error text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (namespace, credential_id),
    FOREIGN KEY (namespace, credential_id)
        REFERENCES connector_credentials(namespace, id)
        ON DELETE CASCADE
);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE
            connector_oauth_states,
            connector_oauth_tokens
        TO buddy_runtime;
    END IF;
END
$$;
