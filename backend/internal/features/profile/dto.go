package profile

import "github.com/google/uuid"

// UpdateProfileRequest: PUT /profiles/me, mọi field optional (upsert từng phần).
// birthdate dạng YYYY-MM-DD, service parse và check tuổi 10-100.
type UpdateProfileRequest struct {
	Sex            *string  `json:"sex" validate:"omitempty,oneof=male female other"`
	Birthdate      *string  `json:"birthdate" validate:"omitempty,datetime=2006-01-02"`
	WeightKg       *float64 `json:"weight_kg" validate:"omitempty,gte=20,lte=300"`
	HeightCm       *float64 `json:"height_cm" validate:"omitempty,gte=100,lte=250"`
	ActivityLevel  *string  `json:"activity_level" validate:"omitempty,oneof=sedentary light moderate active very_active"`
	GoalType       *string  `json:"goal_type" validate:"omitempty,oneof=cut maintain bulk"`
	TargetWeightKg *float64 `json:"target_weight_kg" validate:"omitempty,gte=20,lte=300"`
	WeeklyRateKg   *float64 `json:"weekly_rate_kg" validate:"omitempty,gte=0,lte=2"`
}

type TargetsResponse struct {
	Age           int     `json:"age"`
	BMI           float64 `json:"bmi"`
	BMR           float64 `json:"bmr"`
	TDEE          float64 `json:"tdee"`
	CalorieTarget float64 `json:"calorie_target"`
	ProteinG      float64 `json:"protein_g"`
	FatG          float64 `json:"fat_g"`
	CarbG         float64 `json:"carb_g"`
}

type ProfileResponse struct {
	UserID         uuid.UUID        `json:"user_id"`
	Sex            *string          `json:"sex"`
	Birthdate      *string          `json:"birthdate"`
	WeightKg       *float64         `json:"weight_kg"`
	HeightCm       *float64         `json:"height_cm"`
	ActivityLevel  string           `json:"activity_level"`
	GoalType       string           `json:"goal_type"`
	TargetWeightKg *float64         `json:"target_weight_kg"`
	WeeklyRateKg   float64          `json:"weekly_rate_kg"`
	Onboarded      bool             `json:"onboarded"`
	Targets        *TargetsResponse `json:"targets"`
}
