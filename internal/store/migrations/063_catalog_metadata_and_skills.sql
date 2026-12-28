-- Add plugin metadata fields and persisted skill summaries to connector_catalog.
ALTER TABLE connector_catalog
    ADD COLUMN IF NOT EXISTS author_name text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS author_url text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS homepage_url text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS license text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS skills_summary jsonb NOT NULL DEFAULT '[]'::jsonb;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint c
        WHERE c.conrelid = 'connector_catalog'::regclass
          AND c.conname = 'connector_catalog_skills_summary_array_check'
    ) THEN
        ALTER TABLE connector_catalog
            ADD CONSTRAINT connector_catalog_skills_summary_array_check
            CHECK (jsonb_typeof(skills_summary) = 'array');
    END IF;
END
$$;
