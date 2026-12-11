package activation

import (
	"github.com/google/uuid"
)

type ActivateRequest struct {
	Key string `json:"key" validate:"required,min=4,max=64"`
}

type GenerateKeysRequest struct {
	Count int `json:"count" validate:"required,min=1,max=500"`
}

type KeyResponse struct {
	ID        uuid.UUID  `json:"id"`
	Code      string     `json:"code"`
	Used      bool       `json:"used"`
	UsedBy    *uuid.UUID `json:"used_by_user_id,omitempty"`
	CreatedAt string     `json:"created_at"`
}

type ActivateResponse struct {
	Activated bool      `json:"activated"`
	UserID    uuid.UUID `json:"user_id"`
}
