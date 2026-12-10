package nutrition

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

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

// queryDate đọc ?date=YYYY-MM-DD, mặc định hôm nay (UTC).
func queryDate(c *echo.Context) (time.Time, error) {
	s := c.QueryParam("date")
	if s == "" {
		now := time.Now().UTC()
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC), nil
	}
	return time.Parse("2006-01-02", s)
}

func bindAndValidate(c *echo.Context, req interface{}) error {
	if err := c.Bind(req); err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid request data")
	}
	if err := c.Validate(req); err != nil {
		return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "invalid request data")
	}
	return nil
}

// --- Food ---

// SearchFoods tìm món hệ thống + món custom. GET /nutrition/foods?search=&limit=
func (h *Handler) SearchFoods(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	resp, err := h.svc.ListFoods(c.Request().Context(), userID, c.QueryParam("search"), pkg.ParseIntQuery(c, "limit", 20))
	if err != nil {
		h.log.Error("list foods failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}

// CreateFood tạo món custom. POST /nutrition/foods
func (h *Handler) CreateFood(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	var req CreateFoodRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}
	resp, err := h.svc.CreateFood(c.Request().Context(), userID, req)
	if err != nil {
		h.log.Error("create food failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONCreated(c, resp)
}

// UpdateFood sửa món custom của chính user. PUT /nutrition/foods/:id
func (h *Handler) UpdateFood(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid food ID")
	}

	var req CreateFoodRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}
	resp, err := h.svc.UpdateFood(c.Request().Context(), userID, id, req)
	if err != nil {
		if errors.Is(err, ErrFoodNotFound) {
			return pkg.JSONError(c, http.StatusNotFound, pkg.CodeNotFound, "food not found")
		}
		h.log.Error("update food failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}

// DeleteFood xoá món custom. DELETE /nutrition/foods/:id
func (h *Handler) DeleteFood(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid food ID")
	}

	if err := h.svc.DeleteFood(c.Request().Context(), userID, id); err != nil {
		if errors.Is(err, ErrFoodNotFound) {
			return pkg.JSONError(c, http.StatusNotFound, pkg.CodeNotFound, "food not found")
		}
		h.log.Error("delete food failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, map[string]interface{}{"message": "food deleted successfully"})
}

// --- Meal ---

// LogMeal ghi một bữa ăn (từ food hoặc quick-add). POST /nutrition/meals
func (h *Handler) LogMeal(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	var req LogMealRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}
	resp, err := h.svc.LogMeal(c.Request().Context(), userID, req)
	if err != nil {
		switch err {
		case ErrFoodNotFound:
			return pkg.JSONError(c, http.StatusNotFound, pkg.CodeNotFound, "food not found")
		case ErrMealNeedsContent:
			return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "meal needs food_id or custom_name with kcal")
		case ErrTimestampFuture:
			return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "eaten_at cannot be more than 1 day in the future")
		default:
			h.log.Error("log meal failed", slog.String("error", err.Error()))
			return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
		}
	}
	return pkg.JSONCreated(c, resp)
}

// ListMeals liệt kê bữa ăn theo ngày. GET /nutrition/meals?date=
func (h *Handler) ListMeals(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}
	date, err := queryDate(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid date (YYYY-MM-DD)")
	}

	resp, err := h.svc.ListMeals(c.Request().Context(), userID, date)
	if err != nil {
		h.log.Error("list meals failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}

// DeleteMeal xoá một bữa ăn. DELETE /nutrition/meals/:id
func (h *Handler) DeleteMeal(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid meal ID")
	}

	if err := h.svc.DeleteMeal(c.Request().Context(), userID, id); err != nil {
		if errors.Is(err, ErrMealNotFound) {
			return pkg.JSONError(c, http.StatusNotFound, pkg.CodeNotFound, "meal log not found")
		}
		h.log.Error("delete meal failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, map[string]interface{}{"message": "meal deleted successfully"})
}

// --- Water ---

// LogWater ghi một lần uống nước. POST /nutrition/water
func (h *Handler) LogWater(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	var req LogWaterRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}
	resp, err := h.svc.LogWater(c.Request().Context(), userID, req)
	if err != nil {
		if errors.Is(err, ErrTimestampFuture) {
			return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "logged_at cannot be more than 1 day in the future")
		}
		h.log.Error("log water failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONCreated(c, resp)
}

// ListWater liệt kê nước uống theo ngày. GET /nutrition/water?date=
func (h *Handler) ListWater(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}
	date, err := queryDate(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid date (YYYY-MM-DD)")
	}

	resp, err := h.svc.ListWater(c.Request().Context(), userID, date)
	if err != nil {
		h.log.Error("list water failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}

// --- Targets & summary ---

// GetTargets trả target ngày: override tay nếu có, không thì tính live từ hồ sơ.
func (h *Handler) GetTargets(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}
	date, err := queryDate(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid date (YYYY-MM-DD)")
	}

	resp, err := h.svc.Targets(c.Request().Context(), userID, date)
	if err != nil {
		h.log.Error("get targets failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}

// UpsertTarget override target tay cho một ngày. PUT /nutrition/targets
func (h *Handler) UpsertTarget(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	var req UpsertTargetRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}
	resp, err := h.svc.UpsertTarget(c.Request().Context(), userID, req)
	if err != nil {
		h.log.Error("upsert target failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}

// GetSummary dashboard ngày: đã nạp vs target vs còn lại + nước + cân mới nhất.
func (h *Handler) GetSummary(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}
	date, err := queryDate(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid date (YYYY-MM-DD)")
	}

	resp, err := h.svc.Summary(c.Request().Context(), userID, date)
	if err != nil {
		h.log.Error("get summary failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}
