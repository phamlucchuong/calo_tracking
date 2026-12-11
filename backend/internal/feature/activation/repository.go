package activation

import (
	"context"
)

type Repository interface {
	Create(ctx context.Context, key *ActivationKey) error
	GetByCode(ctx context.Context, code string) (*ActivationKey, error)
	List(ctx context.Context, limit, offset int) ([]*ActivationKey, int64, error)
}
