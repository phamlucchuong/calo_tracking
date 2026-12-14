ALTER TABLE user_profiles DROP CONSTRAINT IF EXISTS user_profiles_training_days_check;
ALTER TABLE user_profiles DROP CONSTRAINT IF EXISTS user_profiles_goal_mode_check;
ALTER TABLE user_profiles DROP CONSTRAINT IF EXISTS user_profiles_goal_type_check;

ALTER TABLE user_profiles DROP COLUMN IF EXISTS training_days_per_week;
ALTER TABLE user_profiles DROP COLUMN IF EXISTS goal_target_date;
ALTER TABLE user_profiles DROP COLUMN IF EXISTS goal_mode;

-- Về lại tập giá trị cũ. Nếu có row mang goal mới thì map về cut/bulk để
-- down migration không fail.
UPDATE user_profiles SET goal_type = 'cut' WHERE goal_type = 'lose_weight';
UPDATE user_profiles SET goal_type = 'bulk' WHERE goal_type = 'gain';

ALTER TABLE user_profiles
    ADD CONSTRAINT user_profiles_goal_type_check
    CHECK (goal_type IN ('cut', 'maintain', 'bulk'));
