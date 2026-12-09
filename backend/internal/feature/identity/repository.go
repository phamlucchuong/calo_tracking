package identity

import (
	"context"

	"github.com/google/uuid"
)

//go:generate mockery
type Repository interface {
	Create(ctx context.Context, identity *Identity) error
	GetByProviderExternal(ctx context.Context, provider Provider, externalUserID string) (*Identity, error)
	Update(ctx context.Context, identity *Identity) error
	DeleteByProviderExternal(ctx context.Context, provider Provider, externalUserID string) error
	DeleteByUserIDProvider(ctx context.Context, userID uuid.UUID, provider Provider) error
}
