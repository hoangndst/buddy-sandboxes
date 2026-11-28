CREATE TABLE IF NOT EXISTS ws_tickets (
    id text PRIMARY KEY,
    ticket_hash bytea NOT NULL UNIQUE,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_id text NOT NULL REFERENCES auth_tokens(id) ON DELETE CASCADE,
    purpose text NOT NULL CHECK (purpose IN ('pty','port-forward','session-stream')),
    target_id text NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz,
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS ws_tickets_expires_idx ON ws_tickets (expires_at);
