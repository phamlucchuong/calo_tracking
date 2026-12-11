package activation

import (
	"context"

	"gorm.io/gorm"
)

type repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) Repository {
	return &repository{db: db}
}

func (r *repository) Create(ctx context.Context, key *ActivationKey) error {
	return r.db.WithContext(ctx).Create(key).Error
}

func (r *repository) GetByCode(ctx context.Context, code string) (*ActivationKey, error) {
	var key ActivationKey
	if err := r.db.WithContext(ctx).Where("code = ?", code).First(&key).Error; err != nil {
		return nil, err
	}
	return &key, nil
}

func (r *repository) List(ctx context.Context, limit, offset int) ([]*ActivationKey, int64, error) {
	var keys []*ActivationKey
	var total int64
	if err := r.db.WithContext(ctx).Model(&ActivationKey{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := r.db.WithContext(ctx).Order("created_at DESC").Limit(limit).Offset(offset).Find(&keys).Error; err != nil {
		return nil, 0, err
	}
	return keys, total, nil
}
