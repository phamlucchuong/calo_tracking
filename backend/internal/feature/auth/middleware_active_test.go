package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"chuongpl/calo-tracking/internal/feature/auth"
	"chuongpl/calo-tracking/internal/feature/user"
	usermocks "chuongpl/calo-tracking/internal/feature/user/mocks"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// withUserID injects CtxKeyUserID before the middleware under test, simulating
// a request that already passed JWTAuth.
func withUserID(uid string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.Set(auth.CtxKeyUserID, uid)
			return next(c)
		}
	}
}

func TestRequireActive_AllowsActiveUser(t *testing.T) {
	uid := uuid.New()
	userMock := usermocks.NewMockService(t)
	userMock.EXPECT().GetByID(mock.Anything, uid).Return(&user.UserResponse{ID: uid, IsActive: true, Role: "user"}, nil).Maybe()

	var reached bool
	e := echo.New()
	e.GET("/p", protectedHandler(&reached), withUserID(uid.String()), auth.RequireActive(userMock, nopLogger()))

	req := httptest.NewRequest(http.MethodGet, "/p", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, reached)
}

func TestRequireActive_BlocksInactiveUser(t *testing.T) {
	uid := uuid.New()
	userMock := usermocks.NewMockService(t)
	userMock.EXPECT().GetByID(mock.Anything, uid).Return(&user.UserResponse{ID: uid, IsActive: false, Role: "user"}, nil).Maybe()

	var reached bool
	e := echo.New()
	e.GET("/p", protectedHandler(&reached), withUserID(uid.String()), auth.RequireActive(userMock, nopLogger()))

	req := httptest.NewRequest(http.MethodGet, "/p", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.False(t, reached)
}

func TestRequireAdmin_AllowsAdmin(t *testing.T) {
	uid := uuid.New()
	userMock := usermocks.NewMockService(t)
	userMock.EXPECT().GetByID(mock.Anything, uid).Return(&user.UserResponse{ID: uid, IsActive: true, Role: "admin"}, nil).Maybe()

	var reached bool
	e := echo.New()
	e.GET("/p", protectedHandler(&reached), withUserID(uid.String()), auth.RequireAdmin(userMock, nopLogger()))

	req := httptest.NewRequest(http.MethodGet, "/p", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, reached)
}

func TestRequireAdmin_BlocksNonAdmin(t *testing.T) {
	uid := uuid.New()
	userMock := usermocks.NewMockService(t)
	userMock.EXPECT().GetByID(mock.Anything, uid).Return(&user.UserResponse{ID: uid, IsActive: true, Role: "user"}, nil).Maybe()

	var reached bool
	e := echo.New()
	e.GET("/p", protectedHandler(&reached), withUserID(uid.String()), auth.RequireAdmin(userMock, nopLogger()))

	req := httptest.NewRequest(http.MethodGet, "/p", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.False(t, reached)
}
