package user

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type User struct {
	ID          uuid.UUID      `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	Name        string         `gorm:"type:varchar(255);not null"`
	Email       string         `gorm:"type:varchar(255);not null"`
	Password    string         `gorm:"type:varchar(72);not null"`
	IsActive    bool           `gorm:"type:boolean;not null;default:false"`
	Role        string         `gorm:"type:varchar(20);not null;default:'user'"`
	ActivatedAt *time.Time     `gorm:"type:timestamptz;default:null"`
	CreatedAt   time.Time      `gorm:"type:timestamptz;autoCreateTime;not null;default:now()"`
	UpdatedAt   time.Time      `gorm:"type:timestamptz;autoUpdateTime;not null;default:now()"`
	DeletedAt   gorm.DeletedAt `gorm:"index;type:timestamptz;default:null"`
}

func (User) TableName() string {
	return "users"
}
