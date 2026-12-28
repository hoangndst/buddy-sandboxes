-- Partial indexes for catalog delete checks and active connector capability lookups.
CREATE INDEX IF NOT EXISTS connectors_catalog_slug_idx
    ON connectors (catalog_slug)
    WHERE catalog_slug IS NOT NULL;

CREATE INDEX IF NOT EXISTS connector_capabilities_execution_idx
    ON connector_capabilities (execution_id)
    WHERE execution_id IS NOT NULL AND state IN ('pending', 'active');
