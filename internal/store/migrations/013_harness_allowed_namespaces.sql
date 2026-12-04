ALTER TABLE harnesses
    ADD COLUMN IF NOT EXISTS name text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS allowed_namespaces jsonb NOT NULL DEFAULT '[]'::jsonb;
