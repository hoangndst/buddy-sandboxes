-- Allow oauth2 default_auth_type and git kind on connector_catalog templates.
DO $$
DECLARE
    constraint_name text;
BEGIN
    FOR constraint_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'connector_catalog'::regclass
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) ILIKE '%default_auth_type%'
    LOOP
        EXECUTE format('ALTER TABLE connector_catalog DROP CONSTRAINT %I', constraint_name);
    END LOOP;

    FOR constraint_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'connector_catalog'::regclass
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) ILIKE '%kind%'
    LOOP
        EXECUTE format('ALTER TABLE connector_catalog DROP CONSTRAINT %I', constraint_name);
    END LOOP;
END
$$;

ALTER TABLE connector_catalog
    ADD CONSTRAINT connector_catalog_default_auth_type_check
    CHECK (default_auth_type IN ('none', 'bearer', 'header', 'query', 'basic', 'path_token', 'oauth2'));

ALTER TABLE connector_catalog
    ADD CONSTRAINT connector_catalog_kind_check
    CHECK (kind IN ('http', 'mcp', 'git'));
