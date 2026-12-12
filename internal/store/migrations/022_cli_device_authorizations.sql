CREATE TABLE cli_device_authorizations (
    id text PRIMARY KEY,
    device_secret_hash bytea NOT NULL UNIQUE,
    user_code_hash bytea NOT NULL UNIQUE,
    client_label text NOT NULL DEFAULT '',
    state text NOT NULL CHECK (state IN ('pending','approved','denied','consumed')),
    approved_user_id text REFERENCES users(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    poll_interval_seconds integer NOT NULL DEFAULT 5 CHECK (poll_interval_seconds BETWEEN 1 AND 60),
    last_polled_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    consumed_at timestamptz,
    CHECK ((state IN ('approved','consumed') AND approved_user_id IS NOT NULL) OR (state IN ('pending','denied') AND approved_user_id IS NULL))
);
CREATE INDEX cli_device_authorizations_expiry_idx ON cli_device_authorizations(expires_at);

CREATE TABLE cli_device_rate_limits (
    bucket_key text PRIMARY KEY,
    window_started_at timestamptz NOT NULL,
    attempts integer NOT NULL CHECK (attempts > 0)
);
CREATE INDEX cli_device_rate_limits_window_idx ON cli_device_rate_limits(window_started_at);
