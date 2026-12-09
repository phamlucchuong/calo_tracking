package nutrition

import "github.com/google/uuid"

// --- Food ---

type CreateFoodRequest struct {
	Name        string   `json:"name" validate:"required,max=255"`
	Brand       string   `json:"brand" validate:"max=255"`
	ServingDesc string   `json:"serving_desc" validate:"max=100"`
	Kcal        float64  `json:"kcal" validate:"gte=0,lte=5000"`
	ProteinG    float64  `json:"protein_g" validate:"gte=0,lte=1000"`
	CarbG       float64  `json:"carb_g" validate:"gte=0,lte=1000"`
	FatG        float64  `json:"fat_g" validate:"gte=0,lte=1000"`
	FiberG      *float64 `json:"fiber_g" validate:"omitempty,gte=0,lte=1000"`
	SugarG      *float64 `json:"sugar_g" validate:"omitempty,gte=0,lte=1000"`
	SodiumMg    *float64 `json:"sodium_mg" validate:"omitempty,gte=0,lte=20000"`
}

type FoodResponse struct {
	ID          uuid.UUID `json:"id"`
	System      bool      `json:"system"`
	Name        string    `json:"name"`
	Brand       string    `json:"brand"`
	ServingDesc string    `json:"serving_desc"`
	Kcal        float64   `json:"kcal"`
	ProteinG    float64   `json:"protein_g"`
	CarbG       float64   `json:"carb_g"`
	FatG        float64   `json:"fat_g"`
	FiberG      *float64  `json:"fiber_g"`
	SugarG      *float64  `json:"sugar_g"`
	SodiumMg    *float64  `json:"sodium_mg"`
}

// --- Meal ---

// LogMealRequest: food_id XOR quick-add (custom_name + kcal).
// quantity = số suất theo serving của food.
type LogMealRequest struct {
	FoodID     *uuid.UUID `json:"food_id"`
	CustomName string     `json:"custom_name" validate:"max=255"`
	Quantity   float64    `json:"quantity" validate:"omitempty,gt=0,lte=20"`
	Unit       string     `json:"unit" validate:"max=30"`
	MealType   string     `json:"meal_type" validate:"required,oneof=breakfast lunch dinner snack"`
	EatenAt    *string    `json:"eaten_at"`
	Kcal       *float64   `json:"kcal" validate:"omitempty,gte=0,lte=20000"`
	ProteinG   *float64   `json:"protein_g" validate:"omitempty,gte=0,lte=5000"`
	CarbG      *float64   `json:"carb_g" validate:"omitempty,gte=0,lte=5000"`
	FatG       *float64   `json:"fat_g" validate:"omitempty,gte=0,lte=5000"`
}

type MealResponse struct {
	ID       uuid.UUID  `json:"id"`
	FoodID   *uuid.UUID `json:"food_id"`
	Name     string     `json:"name"`
	Quantity float64    `json:"quantity"`
	Unit     string     `json:"unit"`
	MealType string     `json:"meal_type"`
	EatenAt  string     `json:"eaten_at"`
	Kcal     float64    `json:"kcal"`
	ProteinG float64    `json:"protein_g"`
	CarbG    float64    `json:"carb_g"`
	FatG     float64    `json:"fat_g"`
}

// --- Water ---

type LogWaterRequest struct {
	AmountMl int     `json:"amount_ml" validate:"required,gte=10,lte=3000"`
	LoggedAt *string `json:"logged_at"`
}

type WaterResponse struct {
	ID       uuid.UUID `json:"id"`
	AmountMl int       `json:"amount_ml"`
	LoggedAt string    `json:"logged_at"`
}

// --- Targets & summary ---

type UpsertTargetRequest struct {
	Date          string  `json:"date" validate:"omitempty,datetime=2006-01-02"`
	KcalTarget    float64 `json:"kcal_target" validate:"required,gte=500,lte=10000"`
	ProteinG      float64 `json:"protein_g" validate:"gte=0,lte=1000"`
	CarbG         float64 `json:"carb_g" validate:"gte=0,lte=1000"`
	FatG          float64 `json:"fat_g" validate:"gte=0,lte=1000"`
	WaterMlTarget int     `json:"water_ml_target" validate:"gte=0,lte=10000"`
}

type TargetsResponse struct {
	Custom        bool    `json:"custom"`
	KcalTarget    float64 `json:"kcal_target"`
	ProteinG      float64 `json:"protein_g"`
	CarbG         float64 `json:"carb_g"`
	FatG          float64 `json:"fat_g"`
	WaterMlTarget int     `json:"water_ml_target"`
}

type SummaryResponse struct {
	Date       string          `json:"date"`
	Targets    TargetsResponse `json:"targets"`
	Meals      int             `json:"meals"`
	Kcal       float64         `json:"kcal"`
	ProteinG   float64         `json:"protein_g"`
	CarbG      float64         `json:"carb_g"`
	FatG       float64         `json:"fat_g"`
	WaterMl    int             `json:"water_ml"`
	RemainKcal float64         `json:"remain_kcal"`
	WeightKg   *float64        `json:"weight_kg"`
}
