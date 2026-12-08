package telegram

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type TelegramAccount struct {
	ID         uuid.UUID      `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID     uuid.UUID      `gorm:"type:uuid;not null"`
	TelegramID int64          `gorm:"type:bigint;not null"`
	Username   string         `gorm:"type:varchar(255);not null;default:''"`
	LinkedAt   time.Time      `gorm:"type:timestamptz;not null;default:now()"`
	CreatedAt  time.Time      `gorm:"type:timestamptz;not null;default:now()"`
	UpdatedAt  time.Time      `gorm:"type:timestamptz;not null;default:now()"`
	DeletedAt  gorm.DeletedAt `gorm:"type:timestamptz;default:null"`
}

func (TelegramAccount) TableName() string {
	return "telegram_accounts"
}
