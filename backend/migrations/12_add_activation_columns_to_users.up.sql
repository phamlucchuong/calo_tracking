ALTER TABLE users
    ADD COLUMN IF NOT EXISTS is_active BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS role VARCHAR(20) NOT NULL DEFAULT 'user',
    ADD COLUMN IF NOT EXISTS activated_at TIMESTAMPTZ;

-- Tài khoản đã tồn tại trước tính năng active key được coi là đã active.
UPDATE users
SET is_active = TRUE,
    activated_at = COALESCE(activated_at, NOW())
WHERE deleted_at IS NULL
  AND is_active = FALSE;

-- Seed admin theo yêu cầu.
UPDATE users
SET role = 'admin'
WHERE email = 'lucchuongg@gmail.com'
  AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_users_is_active ON users (is_active) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_users_role ON users (role) WHERE deleted_at IS NULL;
