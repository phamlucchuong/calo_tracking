package telegram

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) Repository {
	return &repository{
		db: db,
	}
}

func (r *repository) Create(ctx context.Context, account *TelegramAccount) error {
	return r.db.WithContext(ctx).Create(account).Error
}

func (r *repository) GetByUserID(ctx context.Context, userID uuid.UUID) (*TelegramAccount, error) {
	var account TelegramAccount
	err := r.db.WithContext(ctx).Where("user_id = ? AND deleted_at IS NULL", userID).First(&account).Error
	if err != nil {
		return nil, err
	}

	return &account, nil
}

func (r *repository) GetByTelegramID(ctx context.Context, telegramID int64) (*TelegramAccount, error) {
	var account TelegramAccount
	err := r.db.WithContext(ctx).Where("telegram_id = ? AND deleted_at IS NULL", telegramID).First(&account).Error
	if err != nil {
		return nil, err
	}

	return &account, nil
}

func (r *repository) Update(ctx context.Context, account *TelegramAccount) error {
	result := r.db.WithContext(ctx).
		Model(&TelegramAccount{}).
		Where("id = ? AND deleted_at IS NULL", account.ID).
		Select("*").
		Updates(account)
	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

func (r *repository) DeleteByUserID(ctx context.Context, userID uuid.UUID) error {
	result := r.db.WithContext(ctx).
		Where("user_id = ? AND deleted_at IS NULL", userID).
		Delete(&TelegramAccount{})
	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

func (r *repository) DeleteByTelegramID(ctx context.Context, telegramID int64) error {
	result := r.db.WithContext(ctx).
		Where("telegram_id = ? AND deleted_at IS NULL", telegramID).
		Delete(&TelegramAccount{})
	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}

	return nil
}
