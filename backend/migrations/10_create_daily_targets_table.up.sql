-- Chỉ lưu override tay của user. Khi chưa có row, targets được tính
-- live từ hồ sơ (profile) nên không cần cron sinh targets mỗi ngày.
CREATE TABLE IF NOT EXISTS daily_targets (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    log_date DATE NOT NULL,
    kcal_target NUMERIC(7,1) NOT NULL CHECK (kcal_target >= 500 AND kcal_target <= 10000),
    protein_g NUMERIC(6,1) NOT NULL DEFAULT 0 CHECK (protein_g >= 0 AND protein_g <= 1000),
    carb_g NUMERIC(6,1) NOT NULL DEFAULT 0 CHECK (carb_g >= 0 AND carb_g <= 1000),
    fat_g NUMERIC(6,1) NOT NULL DEFAULT 0 CHECK (fat_g >= 0 AND fat_g <= 1000),
    water_ml_target INTEGER NOT NULL DEFAULT 2000 CHECK (water_ml_target >= 0 AND water_ml_target <= 10000),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, log_date)
);
