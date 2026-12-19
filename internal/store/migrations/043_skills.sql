CREATE TABLE IF NOT EXISTS skills (
    id text PRIMARY KEY,
    name text NOT NULL,
    namespace text NOT NULL,
    description text NOT NULL DEFAULT '',
    content text NOT NULL DEFAULT '',
    enabled boolean NOT NULL DEFAULT true,
    created_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT NOW(),
    updated_at timestamptz NOT NULL DEFAULT NOW(),
    UNIQUE (namespace, name)
);

CREATE INDEX IF NOT EXISTS skills_namespace_idx ON skills (namespace);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE skills TO buddy_runtime;
    END IF;
END
$$;
