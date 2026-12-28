-- Add single-use first-party launch ticket columns on connector_oauth_states so
-- OAuth browser-binding cookies are set on a top-level gateway navigation rather
-- than on cross-origin or proxied POST /oauth/start responses.
ALTER TABLE connector_oauth_states
    ADD COLUMN IF NOT EXISTS launch_ticket_hash BYTEA,
    ADD COLUMN IF NOT EXISTS launch_consumed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS authorization_url_ciphertext BYTEA,
    ADD COLUMN IF NOT EXISTS authorization_url_key_version INTEGER NOT NULL DEFAULT 0;

CREATE UNIQUE INDEX IF NOT EXISTS connector_oauth_states_launch_ticket_hash_idx
    ON connector_oauth_states (launch_ticket_hash)
    WHERE launch_ticket_hash IS NOT NULL;
