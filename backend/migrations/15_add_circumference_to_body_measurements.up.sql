-- Bổ sung vòng đo phục vụ theo dõi quá trình tập luyện / kiểm soát cân nặng.
ALTER TABLE body_measurements
    ADD COLUMN IF NOT EXISTS neck_cm NUMERIC(5,2)
        CHECK (neck_cm IS NULL OR (neck_cm >= 10 AND neck_cm <= 100)),
    ADD COLUMN IF NOT EXISTS thigh_cm NUMERIC(5,2)
        CHECK (thigh_cm IS NULL OR (thigh_cm >= 20 AND thigh_cm <= 150)),
    ADD COLUMN IF NOT EXISTS bicep_cm NUMERIC(5,2)
        CHECK (bicep_cm IS NULL OR (bicep_cm >= 10 AND bicep_cm <= 100)),
    ADD COLUMN IF NOT EXISTS calf_cm NUMERIC(5,2)
        CHECK (calf_cm IS NULL OR (calf_cm >= 15 AND calf_cm <= 100)),
    ADD COLUMN IF NOT EXISTS forearm_cm NUMERIC(5,2)
        CHECK (forearm_cm IS NULL OR (forearm_cm >= 10 AND forearm_cm <= 80));
