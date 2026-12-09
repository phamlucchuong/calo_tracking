CREATE TABLE IF NOT EXISTS meal_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    food_id UUID REFERENCES foods(id) ON DELETE SET NULL,
    custom_name VARCHAR(255) NOT NULL DEFAULT '',
    quantity NUMERIC(5,2) NOT NULL DEFAULT 1 CHECK (quantity > 0 AND quantity <= 20),
    unit VARCHAR(30) NOT NULL DEFAULT 'serving',
    meal_type VARCHAR(20) NOT NULL CHECK (meal_type IN ('breakfast', 'lunch', 'dinner', 'snack')),
    eaten_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    log_date DATE NOT NULL,
    kcal NUMERIC(7,1) NOT NULL CHECK (kcal >= 0 AND kcal <= 20000),
    protein_g NUMERIC(6,1) NOT NULL DEFAULT 0,
    carb_g NUMERIC(6,1) NOT NULL DEFAULT 0,
    fat_g NUMERIC(6,1) NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_meal_logs_user_date
ON meal_logs (user_id, log_date);
