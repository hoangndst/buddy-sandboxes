-- Add optimistic refresh lease columns on connector_oauth_tokens (avoids holding FOR UPDATE
-- across outbound HTTPS refresh calls) and browser-binding cookie hash on connector_oauth_states
-- (prevents OAuth account-link CSRF on unauthenticated callbacks).
ALTER TABLE connector_oauth_tokens
    ADD COLUMN IF NOT EXISTS refresh_in_progress_until TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS refresh_lease_owner TEXT NOT NULL DEFAULT '';

ALTER TABLE connector_oauth_states
    ADD COLUMN IF NOT EXISTS binding_cookie_hash BYTEA;
