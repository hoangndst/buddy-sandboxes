ALTER TABLE threads ADD COLUMN IF NOT EXISTS harness_session_id text NOT NULL DEFAULT '';
ALTER TABLE threads ADD COLUMN IF NOT EXISTS session_fingerprint text NOT NULL DEFAULT '';
