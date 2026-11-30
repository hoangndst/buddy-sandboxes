ALTER TABLE auth_tokens ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'api';
ALTER TABLE auth_tokens ADD COLUMN IF NOT EXISTS last_used_at timestamptz;
ALTER TABLE auth_tokens ADD COLUMN IF NOT EXISTS absolute_expires_at timestamptz;
ALTER TABLE auth_tokens ADD CONSTRAINT auth_tokens_kind_chk CHECK (kind IN ('api','session')) NOT VALID;
ALTER TABLE auth_tokens VALIDATE CONSTRAINT auth_tokens_kind_chk;
CREATE INDEX IF NOT EXISTS auth_tokens_user_kind_idx ON auth_tokens (user_id, kind) WHERE revoked_at IS NULL;
