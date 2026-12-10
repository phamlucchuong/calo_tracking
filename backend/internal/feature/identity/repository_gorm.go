package identity

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) Repository {
	return &repository{db: db}
}

func (r *repository) Create(ctx context.Context, identity *Identity) error {
	return r.db.WithContext(ctx).Create(identity).Error
}

func (r *repository) GetByProviderExternal(ctx context.Context, provider Provider, externalUserID string) (*Identity, error) {
	var identity Identity
	err := r.db.WithContext(ctx).
		Where("provider = ? AND external_user_id = ?", provider.String(), externalUserID).
		First(&identity).Error
	if err != nil {
		return nil, err
	}
	return &identity, nil
}

func (r *repository) Update(ctx context.Context, identity *Identity) error {
	result := r.db.WithContext(ctx).Save(identity)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *repository) DeleteByProviderExternal(ctx context.Context, provider Provider, externalUserID string) error {
	result := r.db.WithContext(ctx).
		Where("provider = ? AND external_user_id = ?", provider.String(), externalUserID).
		Delete(&Identity{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *repository) DeleteByUserIDProvider(ctx context.Context, userID uuid.UUID, provider Provider) error {
	result := r.db.WithContext(ctx).
		Where("user_id = ? AND provider = ?", userID, provider.String()).
		Delete(&Identity{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
