package activation

import (
	"errors"
	"log/slog"
	"net/http"

	"chuongpl/calo-tracking/internal/config"
	"chuongpl/calo-tracking/internal/feature/user"
	"chuongpl/calo-tracking/internal/pkg"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"gorm.io/gorm"
)

const userIDContextKey = "user_id"

type Handler struct {
	svc Service
	cfg *config.Config
	log *slog.Logger
}

func NewHandler(svc Service, cfg *config.Config, log *slog.Logger) *Handler {
	return &Handler{svc: svc, cfg: cfg, log: log}
}

func currentUserID(c *echo.Context) (uuid.UUID, error) {
	raw, _ := c.Get(userIDContextKey).(string)
	if raw == "" {
		return uuid.Nil, pkg.ErrUnauthorized
	}
	return uuid.Parse(raw)
}

func toKeyResponse(k *ActivationKey) KeyResponse {
	used := k.UsedByUserID != nil || k.UsedAt != nil
	return KeyResponse{
		ID:        k.ID,
		Code:      k.Code,
		Used:      used,
		UsedBy:    k.UsedByUserID,
		CreatedAt: k.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}

// Activate kích hoạt tài khoản bằng key. Cần JWT (user đăng nhập sau khi
// register), key chỉ dùng được một lần duy nhất.
// POST /api/v1/auth/activate
func (h *Handler) Activate(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}
	var req ActivateRequest
	if err := c.Bind(&req); err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid request data")
	}
	if err := c.Validate(&req); err != nil {
		return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "invalid request data")
	}
	if err := h.svc.Activate(c.Request().Context(), userID, req.Key); err != nil {
		switch {
		case errors.Is(err, ErrInvalidKey):
			return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid activation key")
		case errors.Is(err, ErrKeyAlreadyUsed):
			return pkg.JSONError(c, http.StatusConflict, pkg.CodeConflict, "activation key already used")
		case errors.Is(err, ErrAlreadyActive):
			return pkg.JSONError(c, http.StatusConflict, pkg.CodeConflict, "account already activated")
		case errors.Is(err, user.ErrUserNotFound):
			return pkg.JSONError(c, http.StatusNotFound, pkg.CodeNotFound, "user not found")
		default:
			h.log.Error("activate failed", slog.String("error", err.Error()))
			return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
		}
	}
	return pkg.JSONOK(c, ActivateResponse{Activated: true, UserID: userID})
}

// GenerateKeys tạo key hàng loạt — chỉ admin.
// POST /api/v1/admin/activation-keys
func (h *Handler) GenerateKeys(c *echo.Context) error {
	adminID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}
	var req GenerateKeysRequest
	if err := c.Bind(&req); err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid request data")
	}
	if err := c.Validate(&req); err != nil {
		return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "invalid request data")
	}
	keys, err := h.svc.GenerateKeys(c.Request().Context(), adminID, req.Count)
	if err != nil {
		h.log.Error("generate keys failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	resp := make([]KeyResponse, 0, len(keys))
	for _, k := range keys {
		resp = append(resp, toKeyResponse(k))
	}
	return pkg.JSONCreated(c, resp)
}

// ListKeys liệt kê key kèm trạng thái đã dùng — chỉ admin.
// GET /api/v1/admin/activation-keys
func (h *Handler) ListKeys(c *echo.Context) error {
	if _, err := currentUserID(c); err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}
	page := pkg.ParseIntQuery(c, "page", 1)
	pageSize := pkg.ParseIntQuery(c, "page_size", 50)
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	keys, total, err := h.svc.ListKeys(c.Request().Context(), pageSize, (page-1)*pageSize)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return pkg.JSONOK(c, []*KeyResponse{})
		}
		h.log.Error("list keys failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	resp := make([]KeyResponse, 0, len(keys))
	for _, k := range keys {
		kr := toKeyResponse(k)
		resp = append(resp, kr)
	}
	totalPages := 0
	if total > 0 {
		totalPages = int((total + int64(pageSize) - 1) / int64(pageSize))
	}
	return pkg.JSONList(c, resp, pkg.PaginationMeta{
		Page:       page,
		PageSize:   pageSize,
		TotalItems: int(total),
		TotalPages: totalPages,
	})
}
