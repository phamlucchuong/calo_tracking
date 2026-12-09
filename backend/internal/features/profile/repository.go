package profile

import (
	"context"

	"github.com/google/uuid"
)

type Repository interface {
	GetByUserID(ctx context.Context, userID uuid.UUID) (*UserProfile, error)
	Upsert(ctx context.Context, p *UserProfile) (*UserProfile, error)
}
