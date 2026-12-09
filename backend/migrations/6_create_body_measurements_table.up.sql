CREATE TABLE IF NOT EXISTS body_measurements (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    measured_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    weight_kg NUMERIC(5,2) NOT NULL CHECK (weight_kg >= 20 AND weight_kg <= 300),
    height_cm NUMERIC(5,2) CHECK (height_cm IS NULL OR (height_cm >= 100 AND height_cm <= 250)),
    body_fat_pct NUMERIC(4,2) CHECK (body_fat_pct IS NULL OR (body_fat_pct >= 2 AND body_fat_pct <= 70)),
    muscle_kg NUMERIC(5,2) CHECK (muscle_kg IS NULL OR (muscle_kg >= 0 AND muscle_kg <= 200)),
    waist_cm NUMERIC(5,2) CHECK (waist_cm IS NULL OR (waist_cm >= 20 AND waist_cm <= 250)),
    chest_cm NUMERIC(5,2) CHECK (chest_cm IS NULL OR (chest_cm >= 20 AND chest_cm <= 250)),
    hip_cm NUMERIC(5,2) CHECK (hip_cm IS NULL OR (hip_cm >= 20 AND hip_cm <= 250)),
    source VARCHAR(20) NOT NULL DEFAULT 'manual'
        CHECK (source IN ('manual', 'telegram', 'import')),
    note VARCHAR(500) NOT NULL DEFAULT '',
    bmi NUMERIC(4,2),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_body_measurements_user_measured
ON body_measurements (user_id, measured_at DESC);
