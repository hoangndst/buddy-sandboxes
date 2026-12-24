ALTER TABLE service_credentials
    ADD COLUMN IF NOT EXISTS last_used_at timestamptz;
