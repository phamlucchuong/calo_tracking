package body

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) Repository {
	return &repository{db: db}
}

func (r *repository) Create(ctx context.Context, m *BodyMeasurement) (*BodyMeasurement, error) {
	if err := r.db.WithContext(ctx).Create(m).Error; err != nil {
		return nil, err
	}
	return m, nil
}

func (r *repository) List(ctx context.Context, userID uuid.UUID, from, to *time.Time, limit int) ([]*BodyMeasurement, error) {
	var out []*BodyMeasurement
	q := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("measured_at DESC, id ASC")
	if from != nil {
		q = q.Where("measured_at >= ?", *from)
	}
	if to != nil {
		q = q.Where("measured_at <= ?", *to)
	}
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *repository) GetLatest(ctx context.Context, userID uuid.UUID) (*BodyMeasurement, error) {
	var m BodyMeasurement
	if err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("measured_at DESC, id ASC").
		First(&m).Error; err != nil {
		return nil, err
	}
	return &m, nil
}
