ALTER TABLE auth_tokens DROP CONSTRAINT IF EXISTS auth_tokens_kind_chk;
ALTER TABLE auth_tokens ADD CONSTRAINT auth_tokens_kind_chk CHECK (kind IN ('api','session','cli')) NOT VALID;
ALTER TABLE auth_tokens VALIDATE CONSTRAINT auth_tokens_kind_chk;
ALTER TABLE auth_tokens ADD COLUMN IF NOT EXISTS client_label text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS auth_tokens_cli_active_idx
    ON auth_tokens (user_id, created_at DESC) WHERE kind='cli' AND revoked_at IS NULL;
