CREATE TABLE IF NOT EXISTS foods (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID REFERENCES users(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    brand VARCHAR(255) NOT NULL DEFAULT '',
    serving_desc VARCHAR(100) NOT NULL DEFAULT '1 phần',
    kcal NUMERIC(7,1) NOT NULL CHECK (kcal >= 0 AND kcal <= 5000),
    protein_g NUMERIC(6,1) NOT NULL DEFAULT 0 CHECK (protein_g >= 0 AND protein_g <= 1000),
    carb_g NUMERIC(6,1) NOT NULL DEFAULT 0 CHECK (carb_g >= 0 AND carb_g <= 1000),
    fat_g NUMERIC(6,1) NOT NULL DEFAULT 0 CHECK (fat_g >= 0 AND fat_g <= 1000),
    fiber_g NUMERIC(6,1) CHECK (fiber_g IS NULL OR (fiber_g >= 0 AND fiber_g <= 1000)),
    sugar_g NUMERIC(6,1) CHECK (sugar_g IS NULL OR (sugar_g >= 0 AND sugar_g <= 1000)),
    sodium_mg NUMERIC(7,1) CHECK (sodium_mg IS NULL OR (sodium_mg >= 0 AND sodium_mg <= 20000)),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- user_id NULL = món hệ thống, ngược lại là món custom của user.
CREATE UNIQUE INDEX IF NOT EXISTS idx_foods_system_name
ON foods (LOWER(name)) WHERE user_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_foods_user_name
ON foods (user_id, LOWER(name)) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_foods_name ON foods (LOWER(name));
