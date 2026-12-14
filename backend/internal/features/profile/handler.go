package profile

import (
	"errors"
	"log/slog"
	"net/http"

	"chuongpl/calo-tracking/internal/config"
	"chuongpl/calo-tracking/internal/pkg"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
)

type Handler struct {
	svc Service
	cfg *config.Config
	log *slog.Logger
}

func NewHandler(svc Service, cfg *config.Config, log *slog.Logger) *Handler {
	return &Handler{svc: svc, cfg: cfg, log: log}
}

func currentUserID(c *echo.Context) (uuid.UUID, error) {
	raw, _ := c.Get("user_id").(string)
	if raw == "" {
		return uuid.Nil, pkg.ErrUnauthorized
	}
	return uuid.Parse(raw)
}

// GetMe trả hồ sơ + targets của chính user. Chưa có → 404 để client biết cần onboard.
func (h *Handler) GetMe(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	resp, err := h.svc.Get(c.Request().Context(), userID)
	if err != nil {
		if errors.Is(err, ErrProfileNotFound) {
			return pkg.JSONError(c, http.StatusNotFound, pkg.CodeNotFound, "profile not found")
		}
		h.log.Error("get profile failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}

// UpdateMe upsert từng phần hồ sơ của chính user.
func (h *Handler) UpdateMe(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	var req UpdateProfileRequest
	if err := c.Bind(&req); err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid request data")
	}
	if err := c.Validate(&req); err != nil {
		return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "invalid request data")
	}

	resp, err := h.svc.Upsert(c.Request().Context(), userID, req)
	if err != nil {
		if errors.Is(err, ErrInvalidBirthdate) {
			return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "invalid birthdate (age must be 10-100)")
		}
		if errors.Is(err, ErrInvalidTargetDate) {
			return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "invalid goal_target_date (YYYY-MM-DD, today or later)")
		}
		h.log.Error("upsert profile failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}
