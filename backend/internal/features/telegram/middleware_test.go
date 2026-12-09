package telegram

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chuongpl/calo-tracking/internal/feature/identity"
	"chuongpl/calo-tracking/internal/feature/user"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"golang.org/x/crypto/bcrypt"
)

func middlewareSetup(t *testing.T) (*fakeIdentityRepo, *fakeUserSvc, *user.User) {
	t.Helper()
	store := newUserStore()
	hash, err := bcrypt.GenerateFromPassword([]byte("secret123"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	u := &user.User{ID: uuid.New(), Name: "Seed", Email: "user@example.com", Password: string(hash)}
	store.add(u)
	if u.ID == uuid.Nil {
		t.Fatal("seed user must have id")
	}
	return newFakeIdentityRepo(), &fakeUserSvc{store: store}, u
}

func webhookCtx(body string, secret string) (*echo.Context, *httptest.ResponseRecorder) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/telegram/webhook", strings.NewReader(body))
	if secret != "" {
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
	}
	rec := httptest.NewRecorder()
	return e.NewContext(req, rec), rec
}

func nextOK(called *bool, ext, uid *string) echo.HandlerFunc {
	return func(c *echo.Context) error {
		*called = true
		if v, ok := c.Get(CtxExternalID).(string); ok {
			*ext = v
		}
		if v, ok := c.Get(CtxUserID).(string); ok {
			*uid = v
		}
		return c.JSON(http.StatusOK, map[string]bool{"ok": true})
	}
}

func updateJSON(chatID, tgID int64, text string) string {
	raw, _ := json.Marshal(update(chatID, tgID, text))
	return string(raw)
}

func TestVerifyWebhookSecretMismatch(t *testing.T) {
	c, rec := webhookCtx(`{}`, "wrong")
	var called bool
	err := VerifyWebhookSecret("s3cr3t")(func(c *echo.Context) error {
		called = true
		return nil
	})(c)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusUnauthorized || called {
		t.Fatalf("mismatch must 401 without next, got code=%d called=%v", rec.Code, called)
	}
}

func TestVerifyWebhookSecretEmptyFailsClosed(t *testing.T) {
	c, rec := webhookCtx(`{}`, "whatever")
	var called bool
	err := VerifyWebhookSecret("")(func(c *echo.Context) error {
		called = true
		return nil
	})(c)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusUnauthorized || called {
		t.Fatalf("empty secret must 401, got code=%d called=%v", rec.Code, called)
	}
}

func TestRequireIdentityPrivateWithoutIdentity(t *testing.T) {
	idRepo, users, _ := middlewareSetup(t)
	c, rec := webhookCtx(updateJSON(100, 42, "/logout"), "s3cr3t")
	var called bool
	var ext, uid string
	h := VerifyWebhookSecret("s3cr3t")(RequireIdentity(idRepo, users, slog.Default())(nextOK(&called, &ext, &uid)))
	if err := h(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusUnauthorized || called {
		t.Fatalf("private command without identity must 401, got code=%d called=%v", rec.Code, called)
	}
}

func TestRequireIdentityPublicBypass(t *testing.T) {
	idRepo, users, _ := middlewareSetup(t)
	for _, text := range []string{"/tools", "/login", "/sign-up", "/start", "/link abc123", "/help", "/readme", "xin chào"} {
		c, rec := webhookCtx(updateJSON(100, 42, text), "s3cr3t")
		var called bool
		var ext, uid string
		h := VerifyWebhookSecret("s3cr3t")(RequireIdentity(idRepo, users, slog.Default())(nextOK(&called, &ext, &uid)))
		if err := h(c); err != nil {
			t.Fatal(err)
		}
		// "xin chào" (free text, unlinked) đi qua middleware; pre-gate login
		// ở service sẽ chặn sau.
		if rec.Code != http.StatusOK || !called {
			t.Fatalf("%q must pass middleware, got code=%d called=%v", text, rec.Code, called)
		}
	}
}

func TestRequireIdentityPrivateWithIdentity(t *testing.T) {
	idRepo, users, u := middlewareSetup(t)
	ctx := context.Background()
	if err := idRepo.Create(ctx, &identity.Identity{
		UserID: u.ID, Provider: identity.ProviderTelegram.String(), ExternalUserID: "42",
	}); err != nil {
		t.Fatal(err)
	}
	c, rec := webhookCtx(updateJSON(100, 42, "/logout"), "s3cr3t")
	var called bool
	var ext, uid string
	h := VerifyWebhookSecret("s3cr3t")(RequireIdentity(idRepo, users, slog.Default())(nextOK(&called, &ext, &uid)))
	if err := h(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || !called {
		t.Fatalf("verified identity must pass, got code=%d called=%v", rec.Code, called)
	}
	if ext != "42" || uid != u.ID.String() {
		t.Fatalf("context must carry identity, got ext=%q uid=%q", ext, uid)
	}
}

func TestRequireIdentityInactiveUser(t *testing.T) {
	idRepo, users, _ := middlewareSetup(t)
	ctx := context.Background()
	if err := idRepo.Create(ctx, &identity.Identity{
		UserID: uuid.New(), Provider: identity.ProviderTelegram.String(), ExternalUserID: "42",
	}); err != nil {
		t.Fatal(err)
	}
	c, rec := webhookCtx(updateJSON(100, 42, "/logout"), "s3cr3t")
	var called bool
	var ext, uid string
	h := VerifyWebhookSecret("s3cr3t")(RequireIdentity(idRepo, users, slog.Default())(nextOK(&called, &ext, &uid)))
	if err := h(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusUnauthorized || called {
		t.Fatalf("identity of deleted user must 401, got code=%d called=%v", rec.Code, called)
	}
}

func TestRequireIdentityMissingSender(t *testing.T) {
	idRepo, users, _ := middlewareSetup(t)
	raw, _ := json.Marshal(map[string]any{
		"update_id": 1,
		"message": map[string]any{
			"message_id": 1,
			"chat":       map[string]any{"id": 100},
			"text":       "/logout",
		},
	})
	c, rec := webhookCtx(string(raw), "s3cr3t")
	var called bool
	var ext, uid string
	h := VerifyWebhookSecret("s3cr3t")(RequireIdentity(idRepo, users, slog.Default())(nextOK(&called, &ext, &uid)))
	if err := h(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusUnauthorized || called {
		t.Fatalf("missing sender must 401 for private command, got code=%d called=%v", rec.Code, called)
	}
}

func TestIdentityStoredOnSignupLoginLink(t *testing.T) {
	ctx := context.Background()

	// /sign-up lưu external id.
	svc, _, _, bot, _ := setup()
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "/sign-up"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "New User"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "newid@example.com"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "secret123"))
	idRepo := svc.identities.(*fakeIdentityRepo)
	idn := idRepo.get(identity.ProviderTelegram, "42")
	if idn == nil {
		t.Fatal("signup must store identity")
	}

	// /login lưu external id.
	svc2, _, _, bot2, store2 := setup()
	_ = svc2.HandleUpdate(ctx, bot2, update(100, 43, "/login"))
	_ = svc2.HandleUpdate(ctx, bot2, update(100, 43, "user@example.com"))
	_ = svc2.HandleUpdate(ctx, bot2, update(100, 43, "secret123"))
	idRepo2 := svc2.identities.(*fakeIdentityRepo)
	idn2 := idRepo2.get(identity.ProviderTelegram, "43")
	if idn2 == nil {
		t.Fatal("login must store identity")
	}
	u := store2.byEmail["user@example.com"]
	if idn2.UserID != u.ID {
		t.Fatal("identity must map to the logged-in user")
	}

	// /logout xóa identity.
	if err := svc2.HandleUpdate(ctx, bot2, update(100, 43, "/logout")); err != nil {
		t.Fatal(err)
	}
	if idRepo2.get(identity.ProviderTelegram, "43") != nil {
		t.Fatal("logout must delete identity")
	}
}
