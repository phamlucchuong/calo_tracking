package nutrition

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) Repository {
	return &repository{db: db}
}

func (r *repository) CreateFood(ctx context.Context, f *Food) (*Food, error) {
	if err := r.db.WithContext(ctx).Create(f).Error; err != nil {
		return nil, err
	}
	return f, nil
}

func (r *repository) GetFoodByID(ctx context.Context, id uuid.UUID) (*Food, error) {
	var f Food
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&f).Error; err != nil {
		return nil, err
	}
	return &f, nil
}

func (r *repository) ListFoods(ctx context.Context, userID uuid.UUID, search string, limit int) ([]*Food, error) {
	var out []*Food
	q := r.db.WithContext(ctx).
		Where("user_id IS NULL OR user_id = ?", userID).
		Order("user_id IS NOT NULL, name ASC")
	if search != "" {
		like := "%" + search + "%"
		q = q.Where("name ILIKE ? OR brand ILIKE ?", like, like)
	}
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *repository) UpdateFood(ctx context.Context, f *Food) (*Food, error) {
	if err := r.db.WithContext(ctx).Save(f).Error; err != nil {
		return nil, err
	}
	return f, nil
}

func (r *repository) DeleteFood(ctx context.Context, userID, id uuid.UUID) error {
	res := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", id, userID).
		Delete(&Food{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *repository) CreateMeal(ctx context.Context, m *MealLog) (*MealLog, error) {
	if err := r.db.WithContext(ctx).Create(m).Error; err != nil {
		return nil, err
	}
	return m, nil
}

func (r *repository) ListMealsByDate(ctx context.Context, userID uuid.UUID, date time.Time) ([]*MealLog, error) {
	var out []*MealLog
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND log_date = ?", userID, date.Format("2006-01-02")).
		Order("eaten_at ASC, id ASC").
		Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *repository) DeleteMeal(ctx context.Context, userID, id uuid.UUID) error {
	res := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", id, userID).
		Delete(&MealLog{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *repository) CreateWater(ctx context.Context, w *WaterLog) (*WaterLog, error) {
	if err := r.db.WithContext(ctx).Create(w).Error; err != nil {
		return nil, err
	}
	return w, nil
}

func (r *repository) ListWaterByDate(ctx context.Context, userID uuid.UUID, date time.Time) ([]*WaterLog, error) {
	var out []*WaterLog
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND log_date = ?", userID, date.Format("2006-01-02")).
		Order("logged_at ASC, id ASC").
		Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *repository) DeleteWater(ctx context.Context, userID, id uuid.UUID) error {
	res := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", id, userID).
		Delete(&WaterLog{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *repository) GetTargetByDate(ctx context.Context, userID uuid.UUID, date time.Time) (*DailyTarget, error) {
	var t DailyTarget
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND log_date = ?", userID, date.Format("2006-01-02")).
		First(&t).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *repository) UpsertTarget(ctx context.Context, t *DailyTarget) (*DailyTarget, error) {
	if err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "log_date"}},
		UpdateAll: true,
	}).Create(t).Error; err != nil {
		return nil, err
	}
	return t, nil
}
