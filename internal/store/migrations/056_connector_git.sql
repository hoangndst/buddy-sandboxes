-- Connectors v2: Smart-HTTP Git proxy connector kind.
DO $$
DECLARE
    constraint_name text;
BEGIN
    FOR constraint_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'connectors'::regclass
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) ILIKE '%kind%'
    LOOP
        EXECUTE format('ALTER TABLE connectors DROP CONSTRAINT %I', constraint_name);
    END LOOP;
END
$$;

ALTER TABLE connectors
    ADD CONSTRAINT connectors_kind_check CHECK (kind IN ('http', 'mcp', 'git'));
