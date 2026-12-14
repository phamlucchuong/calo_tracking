package telegram

import (
	"context"
	"strings"
	"testing"

	"chuongpl/calo-tracking/internal/feature/user"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// addInactiveUser tạo user chưa active trong store để kiểm tra gate.
func addInactiveUser(t *testing.T, store *userStore, email string) uuid.UUID {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("secret123"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	u := &user.User{ID: uuid.New(), Name: "Inactive", Email: email, Password: string(hash), IsActive: false, Role: "user"}
	store.mu.Lock()
	store.add(u)
	store.mu.Unlock()
	return u.ID
}

func TestActiveGate_BlocksInactive(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	uid := addInactiveUser(t, store, "inactive@example.com")
	if err := repo.Create(ctx, &TelegramAccount{UserID: uid, TelegramID: 42, Username: "tester"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/can 70.5")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "/active") {
		t.Fatalf("inactive user must be asked for key, got %q", got)
	}
}

func TestActiveCommand_SuccessThenUnblocked(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	uid := addInactiveUser(t, store, "inactive2@example.com")
	if err := repo.Create(ctx, &TelegramAccount{UserID: uid, TelegramID: 43, Username: "tester"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 43, "/active GOODKEY")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Kích hoạt thành công") {
		t.Fatalf("activate must succeed, got %q", got)
	}
	// Sau khi active, hỏi đáp thường (không assistant) phải qua gate.
	if err := svc.HandleUpdate(ctx, bot, update(100, 43, "1 bát phở bao nhiêu calo?")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); strings.Contains(got, "/active") {
		t.Fatalf("active user must not be gated, got %q", got)
	}
}

func TestActiveCommand_InvalidKey(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	uid := addInactiveUser(t, store, "inactive3@example.com")
	if err := repo.Create(ctx, &TelegramAccount{UserID: uid, TelegramID: 44, Username: "tester"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 44, "/active BAD")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "không đúng") {
		t.Fatalf("bad key must be rejected, got %q", got)
	}
}

func TestActiveCommand_UsedKey(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	uid := addInactiveUser(t, store, "inactive4@example.com")
	if err := repo.Create(ctx, &TelegramAccount{UserID: uid, TelegramID: 45, Username: "tester"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 45, "/active USED")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đã được sử dụng") {
		t.Fatalf("used key must be rejected, got %q", got)
	}
}

func TestActiveCommand_AlreadyActive(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	linkSeed(ctx, t, repo, store, 46, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 46, "/active ANYKEY")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đã được kích hoạt") {
		t.Fatalf("active user must be told so, got %q", got)
	}
}

func TestActiveCommand_RequiresLink(t *testing.T) {
	svc, _, _, bot, _ := setup()
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 47, "/active SOMEKEY")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đăng nhập") {
		t.Fatalf("unlinked user must be asked to log in, got %q", got)
	}
}

func TestSignupThenGatedUntilActive(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	_ = svc.HandleUpdate(ctx, bot, update(100, 48, "/sign-up"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 48, "New User"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 48, "fresh@example.com"))
	if err := svc.HandleUpdate(ctx, bot, update(100, 48, "secret123")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "/active") {
		t.Fatalf("signup must ask for activation key, got %q", got)
	}
	acct, err := repo.GetByTelegramID(ctx, 48)
	if err != nil {
		t.Fatalf("link must be created: %v", err)
	}
	store.mu.Lock()
	u := store.byID[acct.UserID]
	store.mu.Unlock()
	if u == nil || u.IsActive {
		t.Fatal("fresh signup must be inactive")
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 48, "/daily-report")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "/active") {
		t.Fatalf("fresh user must be gated, got %q", got)
	}
}
