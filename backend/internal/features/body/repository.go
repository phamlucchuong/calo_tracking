package body

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type Repository interface {
	Create(ctx context.Context, m *BodyMeasurement) (*BodyMeasurement, error)
	// List trả các lần đo mới nhất trước, from/to nil = không lọc biên đó.
	List(ctx context.Context, userID uuid.UUID, from, to *time.Time, limit int) ([]*BodyMeasurement, error)
	GetLatest(ctx context.Context, userID uuid.UUID) (*BodyMeasurement, error)
}
