CREATE TABLE IF NOT EXISTS activation_keys (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code           VARCHAR(64) NOT NULL,
    created_by     UUID,
    used_by_user_id UUID,
    used_at        TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Code là duy nhất toàn cục, tra cứu nhanh khi user nhập key.
CREATE UNIQUE INDEX IF NOT EXISTS idx_activation_keys_code_unique
ON activation_keys (code);

-- 1 key chỉ map với 1 user, và 1 user chỉ dùng 1 key để active:
-- used_by_user_id chỉ set một lần, không bao giờ xóa (kể cả khi user bị
-- xóa mềm thì key vẫn giữ nguyên trạng thái đã sử dụng).
CREATE UNIQUE INDEX IF NOT EXISTS idx_activation_keys_used_by_unique
ON activation_keys (used_by_user_id) WHERE used_by_user_id IS NOT NULL;
