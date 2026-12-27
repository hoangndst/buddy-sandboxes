-- Add icon_key to connector_catalog and icon_key/icon_url to connectors.
ALTER TABLE connector_catalog
    ADD COLUMN IF NOT EXISTS icon_key text NOT NULL DEFAULT '';

ALTER TABLE connectors
    ADD COLUMN IF NOT EXISTS icon_key text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS icon_url text NOT NULL DEFAULT '';
