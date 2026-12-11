package activation_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"chuongpl/calo-tracking/internal/config"
	"chuongpl/calo-tracking/internal/feature/activation"
	"chuongpl/calo-tracking/internal/feature/user"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubService struct {
	activateErr  error
	activated    uuid.UUID
	activatedKey string
}

func (s *stubService) GenerateKeys(_ context.Context, _ uuid.UUID, _ int) ([]*activation.ActivationKey, error) {
	return nil, nil
}
func (s *stubService) Activate(_ context.Context, userID uuid.UUID, code string) error {
	s.activated = userID
	s.activatedKey = code
	return s.activateErr
}
func (s *stubService) ListKeys(_ context.Context, _, _ int) ([]*activation.ActivationKey, int64, error) {
	return nil, 0, nil
}
func (s *stubService) IsActive(_ context.Context, _ uuid.UUID) (bool, error) { return true, nil }

type realValidator struct{ v *validator.Validate }

func (rv *realValidator) Validate(i any) error { return rv.v.Struct(i) }

func newTestEcho(svc activation.Service, uid uuid.UUID) *echo.Echo {
	e := echo.New()
	e.Validator = &realValidator{v: validator.New()}
	cfg := &config.Config{Environment: "test"}
	h := activation.NewHandler(svc, cfg, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	e.POST("/api/v1/auth/activate", h.Activate, func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.Set("user_id", uid.String())
			return next(c)
		}
	})
	return e
}

func doPost(t *testing.T, e *echo.Echo, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/activate", bytes.NewReader(raw))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestActivateHandler_Success(t *testing.T) {
	uid := uuid.New()
	stub := &stubService{}
	e := newTestEcho(stub, uid)

	rec := doPost(t, e, map[string]string{"key": "abcd-1234"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, uid, stub.activated)
}

func TestActivateHandler_InvalidKey(t *testing.T) {
	uid := uuid.New()
	stub := &stubService{activateErr: activation.ErrInvalidKey}
	e := newTestEcho(stub, uid)

	rec := doPost(t, e, map[string]string{"key": "bad-key"})
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestActivateHandler_UsedKey(t *testing.T) {
	uid := uuid.New()
	stub := &stubService{activateErr: activation.ErrKeyAlreadyUsed}
	e := newTestEcho(stub, uid)

	rec := doPost(t, e, map[string]string{"key": "used-key"})
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestActivateHandler_AlreadyActive(t *testing.T) {
	uid := uuid.New()
	stub := &stubService{activateErr: activation.ErrAlreadyActive}
	e := newTestEcho(stub, uid)

	rec := doPost(t, e, map[string]string{"key": "some-key"})
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestActivateHandler_UserNotFound(t *testing.T) {
	uid := uuid.New()
	stub := &stubService{activateErr: user.ErrUserNotFound}
	e := newTestEcho(stub, uid)

	rec := doPost(t, e, map[string]string{"key": "some-key"})
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestActivateHandler_InternalError(t *testing.T) {
	uid := uuid.New()
	stub := &stubService{activateErr: errors.New("db down")}
	e := newTestEcho(stub, uid)

	rec := doPost(t, e, map[string]string{"key": "some-key"})
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}
