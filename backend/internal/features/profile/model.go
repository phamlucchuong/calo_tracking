package profile

import (
	"time"

	"github.com/google/uuid"
)

// UserProfile là hồ sơ tĩnh 1-1 với users: nhân khẩu + mục tiêu.
// weight_kg là cân hiện tại để tính BMR/TDEE ở P0; từ P1 body_measurements
// sẽ là nguồn time-series và sync ngược về đây.
type UserProfile struct {
	UserID              uuid.UUID  `gorm:"type:uuid;primaryKey"`
	Sex                 *string    `gorm:"type:varchar(10)"`
	Birthdate           *time.Time `gorm:"type:date"`
	WeightKg            *float64   `gorm:"type:numeric(5,2)"`
	HeightCm            *float64   `gorm:"type:numeric(5,2)"`
	ActivityLevel       string     `gorm:"type:varchar(20);not null;default:'moderate'"`
	GoalType            string     `gorm:"type:varchar(20);not null;default:'maintain'"`
	GoalMode            string     `gorm:"type:varchar(20);not null;default:'weight_only'"`
	TargetWeightKg      *float64   `gorm:"type:numeric(5,2)"`
	GoalTargetDate      *time.Time `gorm:"type:date"`
	TrainingDaysPerWeek int        `gorm:"type:smallint;not null;default:0"`
	WeeklyRateKg        float64    `gorm:"type:numeric(3,2);not null;default:0.5"`
	OnboardedAt         *time.Time `gorm:"type:timestamptz"`
	CreatedAt           time.Time  `gorm:"type:timestamptz;not null;default:now()"`
	UpdatedAt           time.Time  `gorm:"type:timestamptz;not null;default:now()"`
}

func (UserProfile) TableName() string {
	return "user_profiles"
}

const (
	SexMale   = "male"
	SexFemale = "female"
	SexOther  = "other"

	ActivitySedentary = "sedentary"
	ActivityLight     = "light"
	ActivityModerate  = "moderate"
	ActivityActive    = "active"
	ActivityVeryActiv = "very_active"

	GoalLoseWeight = "lose_weight"
	GoalCut        = "cut"
	GoalMaintain   = "maintain"
	GoalGain       = "gain"
	GoalBulk       = "bulk"

	GoalModeWeightOnly = "weight_only"
	GoalModeTraining   = "training"
)
