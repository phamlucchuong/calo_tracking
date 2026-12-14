ALTER TABLE body_measurements
    DROP COLUMN IF EXISTS forearm_cm,
    DROP COLUMN IF EXISTS calf_cm,
    DROP COLUMN IF EXISTS bicep_cm,
    DROP COLUMN IF EXISTS thigh_cm,
    DROP COLUMN IF EXISTS neck_cm;
