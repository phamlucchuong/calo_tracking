package body

import (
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

// LogMeasurement ghi một lần đo. POST /body/measurements
func (h *Handler) LogMeasurement(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	var req LogMeasurementRequest
	if err := c.Bind(&req); err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid request data")
	}
	if err := c.Validate(&req); err != nil {
		return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "invalid request data")
	}

	resp, err := h.svc.Log(c.Request().Context(), userID, req)
	if err != nil {
		switch {
		case err == ErrMeasuredAtFuture:
			return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "measured_at cannot be more than 1 day in the future")
		default:
			h.log.Error("log measurement failed", slog.String("error", err.Error()))
			return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
		}
	}
	return pkg.JSONCreated(c, resp)
}

// ListMeasurements liệt kê các lần đo mới nhất trước.
// GET /body/measurements?from=YYYY-MM-DD&to=YYYY-MM-DD&limit=100
func (h *Handler) ListMeasurements(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	var from, to *time.Time
	if s := c.QueryParam("from"); s != "" {
		t, err := time.Parse("2006-01-02", s)
		if err != nil {
			return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid from date (YYYY-MM-DD)")
		}
		from = &t
	}
	if s := c.QueryParam("to"); s != "" {
		t, err := time.Parse("2006-01-02", s)
		if err != nil {
			return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid to date (YYYY-MM-DD)")
		}
		// Bao trọn ngày to.
		end := time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 0, time.UTC)
		to = &end
	}
	limit := pkg.ParseIntQuery(c, "limit", 100)

	resp, err := h.svc.List(c.Request().Context(), userID, from, to, limit)
	if err != nil {
		h.log.Error("list measurements failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}

// GetLatest trả lần đo gần nhất. GET /body/latest
func (h *Handler) GetLatest(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	resp, err := h.svc.Latest(c.Request().Context(), userID)
	if err != nil {
		if err == ErrMeasurementNotFound {
			return pkg.JSONError(c, http.StatusNotFound, pkg.CodeNotFound, "no measurements yet")
		}
		h.log.Error("get latest measurement failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}

// GetTrend trả thống kê + điểm chart. GET /body/trend?days=7|30|90
func (h *Handler) GetTrend(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	days := pkg.ParseIntQuery(c, "days", 30)
	resp, err := h.svc.Trend(c.Request().Context(), userID, days)
	if err != nil {
		h.log.Error("get trend failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}
	return pkg.JSONOK(c, resp)
}
