package activation

import (
	"time"

	"github.com/google/uuid"
)

// ActivationKey là key kích hoạt tài khoản.
// Một key chỉ map với 1 user: used_by_user_id set một lần duy nhất và
// không bao giờ xóa, kể cả khi user đó đã bị xóa mềm — key vẫn invalid.
// Bảng này không dùng soft-delete để đảm bảo key đã dùng không bao giờ
// "sống lại".
type ActivationKey struct {
	ID           uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	Code         string     `gorm:"type:varchar(64);not null"`
	CreatedBy    *uuid.UUID `gorm:"type:uuid;default:null"`
	UsedByUserID *uuid.UUID `gorm:"type:uuid;default:null"`
	UsedAt       *time.Time `gorm:"type:timestamptz;default:null"`
	CreatedAt    time.Time  `gorm:"type:timestamptz;not null;default:now()"`
	UpdatedAt    time.Time  `gorm:"type:timestamptz;not null;default:now()"`
}

func (ActivationKey) TableName() string {
	return "activation_keys"
}
