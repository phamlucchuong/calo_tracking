CREATE TABLE IF NOT EXISTS user_profiles (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    sex VARCHAR(10) CHECK (sex IN ('male', 'female', 'other')),
    birthdate DATE,
    weight_kg NUMERIC(5,2) CHECK (weight_kg IS NULL OR (weight_kg >= 20 AND weight_kg <= 300)),
    height_cm NUMERIC(5,2) CHECK (height_cm IS NULL OR (height_cm >= 100 AND height_cm <= 250)),
    activity_level VARCHAR(20) NOT NULL DEFAULT 'moderate'
        CHECK (activity_level IN ('sedentary', 'light', 'moderate', 'active', 'very_active')),
    goal_type VARCHAR(20) NOT NULL DEFAULT 'maintain'
        CHECK (goal_type IN ('cut', 'maintain', 'bulk')),
    target_weight_kg NUMERIC(5,2)
        CHECK (target_weight_kg IS NULL OR (target_weight_kg >= 20 AND target_weight_kg <= 300)),
    weekly_rate_kg NUMERIC(3,2) NOT NULL DEFAULT 0.5
        CHECK (weekly_rate_kg >= 0 AND weekly_rate_kg <= 2),
    onboarded_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
