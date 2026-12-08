package auth

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"chuongpl/calo-tracking/internal/config"
	"chuongpl/calo-tracking/internal/feature/user"
	"chuongpl/calo-tracking/internal/pkg"

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v5"
)

type Handler struct {
	svc Service
	cfg *config.Config
	log *slog.Logger
}

func NewHandler(svc Service, cfg *config.Config, log *slog.Logger) *Handler {
	return &Handler{
		svc: svc,
		cfg: cfg,
		log: log,
	}
}

func (h *Handler) Register(c *echo.Context) error {
	var req RegisterRequest
	if err := c.Bind(&req); err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid request data")
	}
	if err := c.Validate(&req); err != nil {
		return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "invalid request data")
	}

	resp, err := h.svc.Register(c.Request().Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, user.ErrUserAlreadyExists):
			return pkg.JSONError(c, http.StatusConflict, pkg.CodeConflict, "user already exists")
		default:
			h.log.Error("create user failed", slog.String("error", err.Error()))
			return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")

		}
	}

	return pkg.JSONCreated(c, resp)
}

func (h *Handler) Login(c *echo.Context) error {
	var req LoginRequest
	if err := c.Bind(&req); err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid request data")
	}
	if err := c.Validate(&req); err != nil {
		return pkg.JSONError(c, http.StatusUnprocessableEntity, pkg.CodeValidationError, "invalid request data")
	}

	resp, err := h.svc.Login(c.Request().Context(), req)
	if err != nil {
		// Login errors are credential-related; never leak whether the email
		// exists. Treat all failures from the service as invalid credentials
		// unless we know they indicate an internal fault (logged separately).
		h.log.Error("login failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "invalid email or password")
	}

	setAuthCookies(c, h.cfg, resp.AccessToken, resp.RefreshToken)
	if h.cfg.Environment == "production" {
		c.Response().Header().Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
	}

	return pkg.JSONOK(c, resp)
}

func (h *Handler) RefreshToken(c *echo.Context) error {
	rawrefreshToken := refreshTokenFromRequest(c)
	if rawrefreshToken == "" {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "missing refresh token")
	}

	resp, err := h.svc.RefreshToken(c.Request().Context(), rawrefreshToken)
	if err != nil {
		switch {
		case errors.Is(err, jwt.ErrTokenExpired),
			errors.Is(err, jwt.ErrTokenSignatureInvalid),
			errors.Is(err, jwt.ErrTokenMalformed),
			errors.Is(err, jwt.ErrTokenNotValidYet):
			return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "invalid or expired refresh token")
		default:
			// Includes "invalid refresh token" (wrong type / bad claims) and
			// Redis failures. Log full error server-side; return a generic
			// 401 to avoid leaking why the token was rejected.
			h.log.Error("refresh token failed", slog.String("error", err.Error()))
			return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "invalid refresh token")
		}
	}

	setAuthCookies(c, h.cfg, resp.AccessToken, resp.RefreshToken)
	return pkg.JSONOK(c, resp)
}

func (h *Handler) Logout(c *echo.Context) error {
	jti, _ := c.Get(CtxKeyJTI).(string)
	expTime, _ := c.Get(CtxKeyExp).(time.Time)
	if jti == "" {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "missing token identifier")
	}

	remainingTTL := time.Until(expTime)
	if remainingTTL > 0 {
		if err := h.svc.Logout(c.Request().Context(), jti, remainingTTL); err != nil {
			h.log.Error("logout failed", slog.String("error", err.Error()))
			return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
		}
	}

	ClearAuthCookies(c, h.cfg)
	return pkg.JSONOK(c, map[string]string{"message": "logged out successfully"})
}

func cookieAttrs(cfg *config.Config) (secure bool, sameSite http.SameSite) {
	if cfg != nil && cfg.Environment == "production" {
		return true, http.SameSiteStrictMode
	}
	return false, http.SameSiteLaxMode
}

func setAuthCookies(c *echo.Context, cfg *config.Config, accessToken, refreshToken string) {
	secure, sameSite := cookieAttrs(cfg)
	accessCookie := &http.Cookie{
		Name:     "access_token",
		Value:    accessToken,
		Path:     "/",
		Expires:  time.Now().Add(time.Duration(cfg.AccessTokenExpiration) * time.Minute),
		HttpOnly: true,
		Secure:   secure,
		SameSite: sameSite,
	}
	c.SetCookie(accessCookie)

	refreshCookie := &http.Cookie{
		Name:     "refresh_token",
		Value:    refreshToken,
		Path:     "/",
		Expires:  time.Now().Add(time.Duration(cfg.RefreshTokenExpiration) * time.Minute),
		HttpOnly: true,
		Secure:   secure,
		SameSite: sameSite,
	}
	c.SetCookie(refreshCookie)
}

func ClearAuthCookies(c *echo.Context, cfg *config.Config) {
	// Path must match setAuthCookies otherwise browsers keep the original.
	secure, sameSite := cookieAttrs(cfg)
	for _, name := range []string{"access_token", "refresh_token"} {
		c.SetCookie(&http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			Expires:  time.Unix(0, 0),
			MaxAge:   -1,
			HttpOnly: true,
			Secure:   secure,
			SameSite: sameSite,
		})
	}
}

// refreshTokenFromRequest accepts the refresh token from (in order):
// 1. refresh_token cookie (web browsers),
// 2. Authorization: Bearer <token> header (mobile/API clients),
// 3. JSON body {"refresh_token": "..."} (non-browser clients).
func refreshTokenFromRequest(c *echo.Context) string {
	if cookie, err := c.Cookie("refresh_token"); err == nil && cookie.Value != "" {
		return cookie.Value
	}
	if h := c.Request().Header.Get("Authorization"); h != "" {
		if strings.HasPrefix(strings.ToLower(h), "bearer ") && len(h) > 7 {
			if token := strings.TrimSpace(h[7:]); token != "" {
				return token
			}
		}
	}
	var body RefreshTokenRequest
	if err := c.Bind(&body); err == nil && body.RefreshToken != "" {
		return body.RefreshToken
	}
	return ""
}
