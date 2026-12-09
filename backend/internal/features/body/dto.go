package body

import "github.com/google/uuid"

// LogMeasurementRequest: POST /body/measurements.
// measured_at RFC3339, bỏ trống = giờ hiện tại. Cho phép backfill quá khứ,
// không cho tương lai quá 1 ngày (check ở service).
type LogMeasurementRequest struct {
	MeasuredAt *string  `json:"measured_at"`
	WeightKg   float64  `json:"weight_kg" validate:"required,gte=20,lte=300"`
	HeightCm   *float64 `json:"height_cm" validate:"omitempty,gte=100,lte=250"`
	BodyFatPct *float64 `json:"body_fat_pct" validate:"omitempty,gte=2,lte=70"`
	MuscleKg   *float64 `json:"muscle_kg" validate:"omitempty,gte=0,lte=200"`
	WaistCm    *float64 `json:"waist_cm" validate:"omitempty,gte=20,lte=250"`
	ChestCm    *float64 `json:"chest_cm" validate:"omitempty,gte=20,lte=250"`
	HipCm      *float64 `json:"hip_cm" validate:"omitempty,gte=20,lte=250"`
	Source     *string  `json:"source" validate:"omitempty,oneof=manual telegram import"`
	Note       *string  `json:"note" validate:"omitempty,max=500"`
}

type MeasurementResponse struct {
	ID         uuid.UUID `json:"id"`
	MeasuredAt string    `json:"measured_at"`
	WeightKg   float64   `json:"weight_kg"`
	HeightCm   *float64  `json:"height_cm"`
	BodyFatPct *float64  `json:"body_fat_pct"`
	MuscleKg   *float64  `json:"muscle_kg"`
	WaistCm    *float64  `json:"waist_cm"`
	ChestCm    *float64  `json:"chest_cm"`
	HipCm      *float64  `json:"hip_cm"`
	Source     string    `json:"source"`
	Note       string    `json:"note"`
	BMI        *float64  `json:"bmi"`
}

type TrendPoint struct {
	MeasuredAt string   `json:"measured_at"`
	WeightKg   float64  `json:"weight_kg"`
	BMI        *float64 `json:"bmi"`
}

type TrendResponse struct {
	Days      int          `json:"days"`
	Count     int          `json:"count"`
	MinWeight *float64     `json:"min_weight_kg"`
	MaxWeight *float64     `json:"max_weight_kg"`
	AvgWeight *float64     `json:"avg_weight_kg"`
	Change    *float64     `json:"change_kg"`
	Points    []TrendPoint `json:"points"`
}
