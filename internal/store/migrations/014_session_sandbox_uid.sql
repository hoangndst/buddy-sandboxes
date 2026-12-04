ALTER TABLE sandbox_sessions
    ADD COLUMN IF NOT EXISTS sandbox_uid text NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS sandbox_sessions_uid_idx
    ON sandbox_sessions(namespace, sandbox_name, sandbox_uid, state);
