-- Require normalized, case-insensitive unique email addresses on users.

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS email text;

UPDATE users
SET email = lower(id) || '@local.buddy.invalid'
WHERE email IS NULL OR btrim(email) = '';

ALTER TABLE users
    ALTER COLUMN email SET NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS users_lower_email_unique
    ON users (lower(email));

ALTER TABLE personal_tenant_operations
    ADD COLUMN IF NOT EXISTS email text;

UPDATE personal_tenant_operations
SET email = lower(user_id) || '@local.buddy.invalid'
WHERE email IS NULL OR btrim(email) = '';

ALTER TABLE personal_tenant_operations
    ALTER COLUMN email SET NOT NULL;
