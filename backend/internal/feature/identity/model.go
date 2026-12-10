package identity

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Identity map external_user_id của một platform (vd. Telegram user id)
// với internal user id của hệ thống.
type Identity struct {
	ID             uuid.UUID      `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID         uuid.UUID      `gorm:"type:uuid;not null"`
	Provider       string         `gorm:"type:varchar(50);not null"`
	ExternalUserID string         `gorm:"type:varchar(255);not null"`
	CreatedAt      time.Time      `gorm:"type:timestamptz;not null;default:now()"`
	UpdatedAt      time.Time      `gorm:"type:timestamptz;not null;default:now()"`
	DeletedAt      gorm.DeletedAt `gorm:"type:timestamptz;default:null"`
}

func (Identity) TableName() string {
	return "identities"
}
