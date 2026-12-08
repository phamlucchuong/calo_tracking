package telegram

import (
	"context"

	"github.com/google/uuid"
)

//go:generate mockery
type Repository interface {
	Create(ctx context.Context, account *TelegramAccount) error
	GetByUserID(ctx context.Context, userID uuid.UUID) (*TelegramAccount, error)
	GetByTelegramID(ctx context.Context, telegramID int64) (*TelegramAccount, error)
	Update(ctx context.Context, account *TelegramAccount) error
	DeleteByUserID(ctx context.Context, userID uuid.UUID) error
	DeleteByTelegramID(ctx context.Context, telegramID int64) error
}
