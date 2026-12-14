package body

import (
	"time"

	"github.com/google/uuid"
)

// BodyMeasurement là một lần đo chỉ số cơ thể. Cân là bắt buộc, còn lại
// optional. height_cm là override cho lần đo đó (để tính BMI lịch sử đúng);
// khi log không kèm height, service fallback về chiều cao trong hồ sơ.
type BodyMeasurement struct {
	ID          uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID      uuid.UUID `gorm:"type:uuid;not null;index:idx_body_measurements_user_measured,priority:1"`
	MeasuredAt  time.Time `gorm:"type:timestamptz;not null;default:now();index:idx_body_measurements_user_measured,priority:2"`
	WeightKg    float64   `gorm:"type:numeric(5,2);not null"`
	HeightCm    *float64  `gorm:"type:numeric(5,2)"`
	BodyFatPct  *float64  `gorm:"type:numeric(4,2)"`
	MuscleKg    *float64  `gorm:"type:numeric(5,2)"`
	WaistCm     *float64  `gorm:"type:numeric(5,2)"`
	ChestCm     *float64  `gorm:"type:numeric(5,2)"`
	HipCm       *float64  `gorm:"type:numeric(5,2)"`
	NeckCm      *float64  `gorm:"type:numeric(5,2)"`
	ThighCm     *float64  `gorm:"type:numeric(5,2)"`
	BicepCm     *float64  `gorm:"type:numeric(5,2)"`
	CalfCm      *float64  `gorm:"type:numeric(5,2)"`
	ForearmCm   *float64  `gorm:"type:numeric(5,2)"`
	Source      string    `gorm:"type:varchar(20);not null;default:'manual'"`
	Note        string    `gorm:"type:varchar(500);not null;default:''"`
	BMISnapshot *float64  `gorm:"type:numeric(4,2);column:bmi"`
	CreatedAt   time.Time `gorm:"type:timestamptz;not null;default:now()"`
	UpdatedAt   time.Time `gorm:"type:timestamptz;not null;default:now()"`
}

func (BodyMeasurement) TableName() string {
	return "body_measurements"
}

const (
	SourceManual   = "manual"
	SourceTelegram = "telegram"
	SourceImport   = "import"
)
