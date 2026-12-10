package nutrition

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type Repository interface {
	// Food
	CreateFood(ctx context.Context, f *Food) (*Food, error)
	GetFoodByID(ctx context.Context, id uuid.UUID) (*Food, error)
	// ListFoods trả món hệ thống + món của user, system trước.
	ListFoods(ctx context.Context, userID uuid.UUID, search string, limit int) ([]*Food, error)
	UpdateFood(ctx context.Context, f *Food) (*Food, error)
	// DeleteFood chỉ xoá món của user, trả ErrRecordNotFound nếu không sở hữu.
	DeleteFood(ctx context.Context, userID, id uuid.UUID) error

	// Meal
	CreateMeal(ctx context.Context, m *MealLog) (*MealLog, error)
	ListMealsByDate(ctx context.Context, userID uuid.UUID, date time.Time) ([]*MealLog, error)
	DeleteMeal(ctx context.Context, userID, id uuid.UUID) error

	// Water
	CreateWater(ctx context.Context, w *WaterLog) (*WaterLog, error)
	ListWaterByDate(ctx context.Context, userID uuid.UUID, date time.Time) ([]*WaterLog, error)
	DeleteWater(ctx context.Context, userID, id uuid.UUID) error

	// Targets (override tay)
	GetTargetByDate(ctx context.Context, userID uuid.UUID, date time.Time) (*DailyTarget, error)
	UpsertTarget(ctx context.Context, t *DailyTarget) (*DailyTarget, error)
}
