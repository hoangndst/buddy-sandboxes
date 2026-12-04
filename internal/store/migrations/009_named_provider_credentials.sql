ALTER TABLE broker_capabilities
    ADD COLUMN IF NOT EXISTS credential_key text NOT NULL DEFAULT '';
