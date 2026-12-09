package nutrition

import (
	"time"

	"github.com/google/uuid"
)

// Food: món hệ thống (user_id NULL) hoặc món custom của user.
type Food struct {
	ID          uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID      *uuid.UUID `gorm:"type:uuid;index"`
	Name        string     `gorm:"type:varchar(255);not null"`
	Brand       string     `gorm:"type:varchar(255);not null;default:''"`
	ServingDesc string     `gorm:"type:varchar(100);not null;default:'1 phần'"`
	Kcal        float64    `gorm:"type:numeric(7,1);not null"`
	ProteinG    float64    `gorm:"type:numeric(6,1);not null;default:0"`
	CarbG       float64    `gorm:"type:numeric(6,1);not null;default:0"`
	FatG        float64    `gorm:"type:numeric(6,1);not null;default:0"`
	FiberG      *float64   `gorm:"type:numeric(6,1)"`
	SugarG      *float64   `gorm:"type:numeric(6,1)"`
	SodiumMg    *float64   `gorm:"type:numeric(7,1)"`
	CreatedAt   time.Time  `gorm:"type:timestamptz;not null;default:now()"`
	UpdatedAt   time.Time  `gorm:"type:timestamptz;not null;default:now()"`
}

func (Food) TableName() string { return "foods" }

// MealLog: một lần ăn. Snapshot kcal/macro lúc log để sửa food không vỡ lịch sử.
type MealLog struct {
	ID         uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID     uuid.UUID  `gorm:"type:uuid;not null;index:idx_meal_logs_user_date,priority:1"`
	FoodID     *uuid.UUID `gorm:"type:uuid"`
	CustomName string     `gorm:"type:varchar(255);not null;default:''"`
	Quantity   float64    `gorm:"type:numeric(5,2);not null;default:1"`
	Unit       string     `gorm:"type:varchar(30);not null;default:'serving'"`
	MealType   string     `gorm:"type:varchar(20);not null"`
	EatenAt    time.Time  `gorm:"type:timestamptz;not null;default:now()"`
	LogDate    time.Time  `gorm:"type:date;not null;index:idx_meal_logs_user_date,priority:2"`
	Kcal       float64    `gorm:"type:numeric(7,1);not null"`
	ProteinG   float64    `gorm:"type:numeric(6,1);not null;default:0"`
	CarbG      float64    `gorm:"type:numeric(6,1);not null;default:0"`
	FatG       float64    `gorm:"type:numeric(6,1);not null;default:0"`
	CreatedAt  time.Time  `gorm:"type:timestamptz;not null;default:now()"`
	UpdatedAt  time.Time  `gorm:"type:timestamptz;not null;default:now()"`
}

func (MealLog) TableName() string { return "meal_logs" }

// WaterLog: một lần uống nước.
type WaterLog struct {
	ID        uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID    uuid.UUID `gorm:"type:uuid;not null;index:idx_water_logs_user_date,priority:1"`
	AmountMl  int       `gorm:"not null"`
	LoggedAt  time.Time `gorm:"type:timestamptz;not null;default:now()"`
	LogDate   time.Time `gorm:"type:date;not null;index:idx_water_logs_user_date,priority:2"`
	CreatedAt time.Time `gorm:"type:timestamptz;not null;default:now()"`
}

func (WaterLog) TableName() string { return "water_logs" }

// DailyTarget: chỉ lưu override tay. Chưa có row thì targets tính live từ hồ sơ.
type DailyTarget struct {
	ID            uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID        uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_daily_targets_user_date,priority:1"`
	LogDate       time.Time `gorm:"type:date;not null;uniqueIndex:idx_daily_targets_user_date,priority:2"`
	KcalTarget    float64   `gorm:"type:numeric(7,1);not null"`
	ProteinG      float64   `gorm:"type:numeric(6,1);not null;default:0"`
	CarbG         float64   `gorm:"type:numeric(6,1);not null;default:0"`
	FatG          float64   `gorm:"type:numeric(6,1);not null;default:0"`
	WaterMlTarget int       `gorm:"not null;default:2000"`
	CreatedAt     time.Time `gorm:"type:timestamptz;not null;default:now()"`
	UpdatedAt     time.Time `gorm:"type:timestamptz;not null;default:now()"`
}

func (DailyTarget) TableName() string { return "daily_targets" }

const (
	MealBreakfast = "breakfast"
	MealLunch     = "lunch"
	MealDinner    = "dinner"
	MealSnack     = "snack"
)
