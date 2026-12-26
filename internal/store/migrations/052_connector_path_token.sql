-- Extend connector_credentials.auth_type to allow path_token credentials.
ALTER TABLE connector_credentials
    DROP CONSTRAINT IF EXISTS connector_credentials_auth_type_check;

ALTER TABLE connector_credentials
    ADD CONSTRAINT connector_credentials_auth_type_check
    CHECK (auth_type IN ('bearer', 'header', 'query', 'basic', 'path_token'));
