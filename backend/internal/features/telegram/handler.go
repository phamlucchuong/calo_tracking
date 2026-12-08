package telegram

import (
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"

	"chuongpl/calo-tracking/internal/config"
	"chuongpl/calo-tracking/internal/pkg"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
)

// userIDContextKey must match auth.CtxKeyUserID ("user_id") set by the
// JWT middleware. It is duplicated here as a plain string to avoid an
// import cycle.
const userIDContextKey = "user_id"

// telegramSecretHeader is set by Telegram on every webhook delivery when
// secret_token was provided at setWebhook time.
const telegramSecretHeader = "X-Telegram-Bot-Api-Secret-Token"

type Handler struct {
	svc    Service
	client BotClient
	cfg    *config.Config
	log    *slog.Logger
}

func NewHandler(svc Service, client BotClient, cfg *config.Config, log *slog.Logger) *Handler {
	return &Handler{
		svc:    svc,
		client: client,
		cfg:    cfg,
		log:    log,
	}
}

func currentUserID(c *echo.Context) (uuid.UUID, error) {
	raw, _ := c.Get(userIDContextKey).(string)
	if raw == "" {
		return uuid.Nil, pkg.ErrUnauthorized
	}
	return uuid.Parse(raw)
}

type linkCodeResponse struct {
	Code      string `json:"code"`
	ExpiresIn int64  `json:"expires_in_seconds"`
}

type accountResponse struct {
	Linked     bool   `json:"linked"`
	TelegramID int64  `json:"telegram_id,omitempty"`
	Username   string `json:"username,omitempty"`
}

// CreateLinkCode issues a short-lived code the user types to the bot.
// POST /api/v1/telegram/link-code
func (h *Handler) CreateLinkCode(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	code, err := h.svc.CreateLinkCode(c.Request().Context(), userID)
	if err != nil {
		h.log.Error("create telegram link code failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}

	return pkg.JSONCreated(c, linkCodeResponse{Code: code, ExpiresIn: int64(linkCodeTTL.Seconds())})
}

// GetAccount reports whether the user linked a Telegram account.
// GET /api/v1/telegram/account
func (h *Handler) GetAccount(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	account, err := h.svc.GetAccount(c.Request().Context(), userID)
	if err != nil {
		if errors.Is(err, ErrTelegramNotLinked) {
			return pkg.JSONOK(c, accountResponse{Linked: false})
		}
		h.log.Error("get telegram account failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}

	return pkg.JSONOK(c, accountResponse{Linked: true, TelegramID: account.TelegramID, Username: account.Username})
}

// Webhook receives Bot API updates POSTed by Telegram. It is intentionally
// public (no JWT): the caller is Telegram, not the user, and authenticity
// comes from the secret-token header registered at setWebhook time.
// POST /api/v1/telegram/webhook
func (h *Handler) Webhook(c *echo.Context) error {
	if secret := h.cfg.TelegramWebhookSecret; secret != "" {
		got := c.Request().Header.Get(telegramSecretHeader)
		if subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
			return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
		}
	}

	var update Update
	if err := c.Bind(&update); err != nil {
		return pkg.JSONError(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid request data")
	}

	if err := h.svc.HandleUpdate(c.Request().Context(), h.client, update); err != nil {
		h.log.Error("telegram webhook handle failed", slog.Int64("update_id", update.UpdateID), slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}

	return pkg.JSONOK(c, map[string]any{"ok": true})
}

// Unlink removes the Telegram link for the current user.
// DELETE /api/v1/telegram/account
func (h *Handler) Unlink(c *echo.Context) error {
	userID, err := currentUserID(c)
	if err != nil {
		return pkg.JSONError(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "unauthorized")
	}

	if err := h.svc.UnlinkByUser(c.Request().Context(), userID); err != nil {
		if errors.Is(err, ErrTelegramNotLinked) {
			return pkg.JSONError(c, http.StatusNotFound, pkg.CodeNotFound, "telegram account is not linked")
		}
		h.log.Error("unlink telegram failed", slog.String("error", err.Error()))
		return pkg.JSONError(c, http.StatusInternalServerError, pkg.CodeInternalServerError, "internal server error")
	}

	return pkg.JSONOK(c, map[string]interface{}{"message": "telegram unlinked successfully"})
}
