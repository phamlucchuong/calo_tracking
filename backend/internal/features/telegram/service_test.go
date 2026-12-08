package telegram

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"chuongpl/calo-tracking/internal/feature/auth"
	"chuongpl/calo-tracking/internal/feature/user"
	"chuongpl/calo-tracking/internal/platform/cache"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ---------------------------------------------------------------- fakes

type fakeRepo struct {
	mu   sync.Mutex
	byID map[uuid.UUID]*TelegramAccount
	byTg map[int64]*TelegramAccount
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{byID: map[uuid.UUID]*TelegramAccount{}, byTg: map[int64]*TelegramAccount{}}
}

func (f *fakeRepo) Create(_ context.Context, a *TelegramAccount) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byID[a.UserID] = a
	f.byTg[a.TelegramID] = a
	return nil
}

func (f *fakeRepo) GetByUserID(_ context.Context, id uuid.UUID) (*TelegramAccount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a, ok := f.byID[id]; ok {
		return a, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (f *fakeRepo) GetByTelegramID(_ context.Context, id int64) (*TelegramAccount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a, ok := f.byTg[id]; ok {
		return a, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (f *fakeRepo) Update(_ context.Context, a *TelegramAccount) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byID[a.UserID] = a
	f.byTg[a.TelegramID] = a
	return nil
}

func (f *fakeRepo) DeleteByUserID(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.byID[id]
	if !ok {
		return gorm.ErrRecordNotFound
	}
	delete(f.byID, id)
	delete(f.byTg, a.TelegramID)
	return nil
}

func (f *fakeRepo) DeleteByTelegramID(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.byTg[id]
	if !ok {
		return gorm.ErrRecordNotFound
	}
	delete(f.byTg, id)
	delete(f.byID, a.UserID)
	return nil
}

type fakeCache struct {
	mu sync.Mutex
	m  map[string]string
}

func newFakeCache() *fakeCache { return &fakeCache{m: map[string]string{}} }

func (f *fakeCache) Get(_ context.Context, k string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.m[k]
	if !ok {
		return "", cache.ErrCacheMiss
	}
	return v, nil
}

func (f *fakeCache) Set(_ context.Context, k, v string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[k] = v
	return nil
}

func (f *fakeCache) Delete(_ context.Context, ks ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range ks {
		delete(f.m, k)
	}
	return nil
}

func (f *fakeCache) Exists(_ context.Context, k string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.m[k]
	return ok, nil
}

type fakeBot struct {
	mu   sync.Mutex
	sent []string
}

func (f *fakeBot) GetMe(_ context.Context) (int64, string, error)  { return 1, "bot", nil }
func (f *fakeBot) SetWebhook(_ context.Context, _, _ string) error { return nil }
func (f *fakeBot) DeleteWebhook(_ context.Context) error           { return nil }
func (f *fakeBot) GetWebhookInfo(_ context.Context) (*WebhookInfo, error) {
	return &WebhookInfo{}, nil
}
func (f *fakeBot) SendMessage(_ context.Context, _ int64, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, text)
	return nil
}

func (f *fakeBot) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) == 0 {
		return ""
	}
	return f.sent[len(f.sent)-1]
}

type fakeAuth struct {
	passwords map[string]string // email -> password
	ids       map[string]uuid.UUID
}

func (f *fakeAuth) Register(_ context.Context, _ auth.RegisterRequest) (*user.UserResponse, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeAuth) Login(_ context.Context, req auth.LoginRequest) (*auth.AuthResponse, error) {
	want, ok := f.passwords[req.Email]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	if req.Password != want {
		return nil, errors.New("invalid credentials")
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, auth.CustomClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: f.ids[req.Email].String()},
	}).SignedString([]byte("test"))
	if err != nil {
		return nil, err
	}
	return &auth.AuthResponse{Authenticated: true, AccessToken: tok, RefreshToken: tok}, nil
}

func (f *fakeAuth) RefreshToken(_ context.Context, _ string) (*auth.AuthResponse, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeAuth) Logout(_ context.Context, _ string, _ time.Duration) error { return nil }

// ---------------------------------------------------------------- helpers

func setup() (*service, *fakeRepo, *fakeCache, *fakeBot) {
	repo := newFakeRepo()
	c := newFakeCache()
	bot := &fakeBot{}
	uid := uuid.New()
	svc := &service{
		repo:  repo,
		cache: c,
		auth: &fakeAuth{
			passwords: map[string]string{"user@example.com": "secret123"},
			ids:       map[string]uuid.UUID{"user@example.com": uid},
		},
		log: slog.Default(),
	}
	return svc, repo, c, bot
}

func update(chatID, tgID int64, text string) Update {
	return Update{UpdateID: 1, Message: &Message{
		MessageID: 1,
		From:      &User{ID: tgID, Username: "tester"},
		Chat:      Chat{ID: chatID},
		Text:      text,
	}}
}

// ---------------------------------------------------------------- tests

func TestLoginFlowSuccess(t *testing.T) {
	svc, repo, _, bot := setup()
	ctx := context.Background()

	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/login")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "username") {
		t.Fatalf("turn1 must ask username, got %q", got)
	}

	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "user@example.com")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "password") {
		t.Fatalf("turn2 must ask password, got %q", got)
	}

	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "secret123")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "thành công") {
		t.Fatalf("turn3 must report success, got %q", got)
	}
	acct, err := repo.GetByTelegramID(ctx, 42)
	if err != nil {
		t.Fatalf("link must be created: %v", err)
	}
	if acct.Username != "tester" {
		t.Fatalf("username = %q", acct.Username)
	}
}

func TestLoginFlowWrongPassword(t *testing.T) {
	svc, repo, _, bot := setup()
	ctx := context.Background()

	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "/login"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "user@example.com"))
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "wrong")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	if !strings.Contains(got, "thất bại") || !strings.Contains(got, "username hoặc password") {
		t.Fatalf("turn3 must report failure with reason, got %q", got)
	}
	if _, err := repo.GetByTelegramID(ctx, 42); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("no link must be created on failure")
	}
	// State đã xóa: nhắn tiếp phải về nhánh "chưa hiểu".
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "user@example.com")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "chưa hiểu") {
		t.Fatalf("state must be cleared after turn3, got %q", got)
	}
}

func TestLoginUnknownUser(t *testing.T) {
	svc, _, _, bot := setup()
	ctx := context.Background()

	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "/login"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "ghost@example.com"))
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "whatever")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "thất bại") {
		t.Fatalf("unknown user must fail, got %q", got)
	}
}

func TestLoginAlreadyLinked(t *testing.T) {
	svc, repo, _, bot := setup()
	ctx := context.Background()

	uid := uuid.New()
	if err := repo.Create(ctx, &TelegramAccount{UserID: uid, TelegramID: 42, Username: "tester"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/login")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đã đăng nhập") {
		t.Fatalf("must report already logged in, got %q", got)
	}
}

func TestLoginCancelledByCommand(t *testing.T) {
	svc, _, _, bot := setup()
	ctx := context.Background()

	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "/login"))
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/tools")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "/login") || !strings.Contains(got, "/logout") {
		t.Fatalf("/tools must list commands, got %q", got)
	}
	// Trạng thái login đã hủy: text thường không còn được coi là username.
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "user@example.com")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "chưa hiểu") {
		t.Fatalf("login state must be cancelled by command, got %q", got)
	}
}

func TestLogout(t *testing.T) {
	svc, repo, _, bot := setup()
	ctx := context.Background()

	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/logout")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "chưa đăng nhập") {
		t.Fatalf("logout without link must say so, got %q", got)
	}

	uid := uuid.New()
	if err := repo.Create(ctx, &TelegramAccount{UserID: uid, TelegramID: 42}); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/logout")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Đã đăng xuất") {
		t.Fatalf("logout must confirm, got %q", got)
	}
	if _, err := repo.GetByTelegramID(ctx, 42); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("link must be removed after logout")
	}
}

func TestToolsListsAllCommands(t *testing.T) {
	svc, _, _, bot := setup()
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "/tools")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	for _, cmd := range []string{"/start", "/link", "/login", "/logout", "/unlink", "/tools", "/help"} {
		if !strings.Contains(got, cmd) {
			t.Fatalf("/tools missing %s, got %q", cmd, got)
		}
	}
}

func TestPlainTextWithoutState(t *testing.T) {
	svc, _, _, bot := setup()
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "xin chào")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "chưa hiểu") {
		t.Fatalf("got %q", got)
	}
}

func TestUnknownCommand(t *testing.T) {
	svc, _, _, bot := setup()
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "/nope")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "/tools") {
		t.Fatalf("unknown command must hint /tools, got %q", got)
	}
}
