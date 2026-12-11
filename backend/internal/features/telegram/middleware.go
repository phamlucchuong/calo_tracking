package telegram

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"chuongpl/calo-tracking/internal/feature/identity"
	"chuongpl/calo-tracking/internal/feature/user"
	"chuongpl/calo-tracking/internal/pkg"

	"github.com/labstack/echo/v5"
	"gorm.io/gorm"
)

// Context keys do middleware identity gắn vào sau khi xác thực.
const (
	CtxExternalID = "external_user_id"
	CtxUserID     = "identity_user_id"
)

// publicCommands bypass kiểm tra identity: đăng ký / liên kết / tra cứu
// công khai. Mọi lệnh còn lại (logout, unlink, change-*, hỏi-đáp) yêu cầu
// identity hợp lệ. /active là public để service tự gate và nhắn tin thân
// thiện khi user chưa liên kết.
var publicCommands = map[string]bool{
	"start":   true,
	"link":    true,
	"login":   true,
	"sign-up": true,
	"active":  true,
	"tools":   true,
	"help":    true,
	"readme":  true,
}

// VerifyWebhookSecret chặn request không phải từ Telegram: so sánh
// constant-time header X-Telegram-Bot-Api-Secret-Token với secret đã đăng ký
// ở setWebhook. Chạy đầu chuỗi middleware của route webhook.
func VerifyWebhookSecret(secret string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if secret == "" {
				return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
			}
			got := c.Request().Header.Get(telegramSecretHeader)
			if subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
				return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
			}
			return next(c)
		}
	}
}

// RequireIdentity chạy ngay sau VerifyWebhookSecret: trích external id từ
// payload webhook (from.id), kiểm tra có map với internal user nào đang
// active không. Không map được + lệnh không public → xác thực fail.
func RequireIdentity(idRepo identity.Repository, users user.Service, log *slog.Logger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			raw, err := io.ReadAll(c.Request().Body)
			if err != nil {
				return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid request data")
			}
			c.Request().Body = io.NopCloser(bytes.NewReader(raw))

			var update Update
			if err := json.Unmarshal(raw, &update); err != nil {
				return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid request data")
			}

			cmd := ""
			if update.Message != nil && strings.HasPrefix(strings.TrimSpace(update.Message.Text), "/") {
				cmd, _ = splitCommand(update.Message.Text)
			}

			externalID := ""
			if update.Message != nil && update.Message.From != nil && update.Message.From.ID != 0 {
				externalID = strconv.FormatInt(update.Message.From.ID, 10)
			}

			// Text tự do (không phải command) cho qua để service gate tiếp
			// (pre-gate login / hỏi-đáp); chỉ command mới cần identity.
			needsIdentity := cmd != "" && !publicCommands[cmd]
			if externalID != "" {
				if _, u, ok := resolveIdentity(c.Request().Context(), idRepo, users, externalID); ok {
					c.Set(CtxExternalID, externalID)
					c.Set(CtxUserID, u.ID.String())
				} else if needsIdentity {
					log.Warn("telegram identity check failed", slog.String("external_id", externalID), slog.String("command", cmd))
					return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
				}
			} else if needsIdentity {
				log.Warn("telegram identity check failed: missing sender", slog.String("command", cmd))
				return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
			}

			return next(c)
		}
	}
}

// resolveIdentity map (provider, externalID) → user đang active.
// active ở đây = user tồn tại và chưa xóa mềm (GetByID đã lọc deleted_at).
func resolveIdentity(ctx context.Context, idRepo identity.Repository, users user.Service, externalID string) (*identity.Identity, *user.UserResponse, bool) {
	idn, err := idRepo.GetByProviderExternal(ctx, identity.ProviderTelegram, externalID)
	if err != nil {
		return nil, nil, false
	}
	u, err := users.GetByID(ctx, idn.UserID)
	if err != nil {
		if errors.Is(err, user.ErrUserNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, false
		}
		return nil, nil, false
	}
	return idn, u, true
}
