-- Mục tiêu chi tiết nằm ngay trong hồ sơ (1-1 với user) vì nó lái trực tiếp
-- calorie/macro targets. Số đo cơ thể (time-series) vẫn ở body_measurements.

-- Mở rộng goal_type: giảm cân/tăng cân thường vs siết/bulking.
ALTER TABLE user_profiles DROP CONSTRAINT IF EXISTS user_profiles_goal_type_check;
ALTER TABLE user_profiles
    ADD CONSTRAINT user_profiles_goal_type_check
    CHECK (goal_type IN ('lose_weight', 'cut', 'maintain', 'gain', 'bulk'));

-- weight_only = chỉ thay đổi cân nặng; training = có kèm tập luyện.
ALTER TABLE user_profiles
    ADD COLUMN IF NOT EXISTS goal_mode VARCHAR(20) NOT NULL DEFAULT 'weight_only';
ALTER TABLE user_profiles DROP CONSTRAINT IF EXISTS user_profiles_goal_mode_check;
ALTER TABLE user_profiles
    ADD CONSTRAINT user_profiles_goal_mode_check
    CHECK (goal_mode IN ('weight_only', 'training'));

-- Ngày dự kiến hoàn thành mục tiêu.
ALTER TABLE user_profiles
    ADD COLUMN IF NOT EXISTS goal_target_date DATE;

-- Số buổi tập mỗi tuần khi goal_mode = training (0 = chưa khai báo).
ALTER TABLE user_profiles
    ADD COLUMN IF NOT EXISTS training_days_per_week SMALLINT NOT NULL DEFAULT 0;
ALTER TABLE user_profiles DROP CONSTRAINT IF EXISTS user_profiles_training_days_check;
ALTER TABLE user_profiles
    ADD CONSTRAINT user_profiles_training_days_check
    CHECK (training_days_per_week BETWEEN 0 AND 7);
