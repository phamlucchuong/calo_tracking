DROP INDEX IF EXISTS idx_users_role;
DROP INDEX IF EXISTS idx_users_is_active;

ALTER TABLE users
    DROP COLUMN IF EXISTS activated_at,
    DROP COLUMN IF EXISTS role,
    DROP COLUMN IF EXISTS is_active;
