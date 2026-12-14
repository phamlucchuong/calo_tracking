package telegram

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"chuongpl/calo-tracking/internal/feature/activation"
	"chuongpl/calo-tracking/internal/feature/auth"
	"chuongpl/calo-tracking/internal/feature/identity"
	"chuongpl/calo-tracking/internal/feature/user"
	"chuongpl/calo-tracking/internal/features/profile"
	"chuongpl/calo-tracking/internal/pkg"
	"chuongpl/calo-tracking/internal/platform/cache"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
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

type userStore struct {
	mu      sync.Mutex
	byID    map[uuid.UUID]*user.User
	byEmail map[string]*user.User
}

func newUserStore() *userStore {
	return &userStore{byID: map[uuid.UUID]*user.User{}, byEmail: map[string]*user.User{}}
}

func (s *userStore) add(u *user.User) {
	s.byID[u.ID] = u
	s.byEmail[u.Email] = u
}

type fakeUserSvc struct {
	store *userStore
}

func (f *fakeUserSvc) GetByEmailAndDeletedAtIsNull(_ context.Context, email string) (*user.User, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if u, ok := f.store.byEmail[email]; ok {
		return u, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (f *fakeUserSvc) Create(_ context.Context, u *user.User) (*user.UserResponse, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if _, ok := f.store.byEmail[u.Email]; ok {
		return nil, user.ErrUserAlreadyExists
	}
	if u.ID == uuid.Nil {
		u.ID = uuid.New()
	}
	f.store.add(u)
	return &user.UserResponse{ID: u.ID, Name: u.Name, Email: u.Email, IsActive: u.IsActive, Role: u.Role}, nil
}

func (f *fakeUserSvc) GetByID(_ context.Context, id uuid.UUID) (*user.UserResponse, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if u, ok := f.store.byID[id]; ok {
		return &user.UserResponse{ID: u.ID, Name: u.Name, Email: u.Email, IsActive: u.IsActive, Role: u.Role}, nil
	}
	return nil, user.ErrUserNotFound
}

func (f *fakeUserSvc) GetAllUsers(_ context.Context, _, _ int) ([]*user.UserResponse, *pkg.PaginationMeta, error) {
	return nil, nil, errors.New("not implemented")
}

func (f *fakeUserSvc) Update(_ context.Context, id uuid.UUID, req user.UpdateUserRequest) (*user.UserResponse, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	u, ok := f.store.byID[id]
	if !ok {
		return nil, user.ErrUserNotFound
	}
	if req.Email != "" && req.Email != u.Email {
		if _, taken := f.store.byEmail[req.Email]; taken {
			return nil, user.ErrUserAlreadyExists
		}
		delete(f.store.byEmail, u.Email)
		u.Email = req.Email
		f.store.byEmail[u.Email] = u
	}
	if req.Name != "" {
		u.Name = req.Name
	}
	if req.Password != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		u.Password = string(hash)
	}
	return &user.UserResponse{ID: u.ID, Name: u.Name, Email: u.Email}, nil
}

func (f *fakeUserSvc) Delete(_ context.Context, id uuid.UUID) error {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if u, ok := f.store.byID[id]; ok {
		delete(f.store.byID, id)
		delete(f.store.byEmail, u.Email)
		return nil
	}
	return user.ErrUserNotFound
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

type fakeIdentityRepo struct {
	mu sync.Mutex
	m  map[string]*identity.Identity // provider + "\x00" + external_user_id
}

func newFakeIdentityRepo() *fakeIdentityRepo {
	return &fakeIdentityRepo{m: map[string]*identity.Identity{}}
}

func identityKey(provider identity.Provider, external string) string {
	return provider.String() + "\x00" + external
}

func (f *fakeIdentityRepo) Create(_ context.Context, idn *identity.Identity) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := identityKey(identity.Provider(idn.Provider), idn.ExternalUserID)
	if _, ok := f.m[k]; ok {
		return errors.New("duplicate key value violates unique constraint")
	}
	if idn.ID == uuid.Nil {
		idn.ID = uuid.New()
	}
	f.m[k] = idn
	return nil
}

func (f *fakeIdentityRepo) GetByProviderExternal(_ context.Context, provider identity.Provider, external string) (*identity.Identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if idn, ok := f.m[identityKey(provider, external)]; ok {
		return idn, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (f *fakeIdentityRepo) Update(_ context.Context, idn *identity.Identity) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := identityKey(identity.Provider(idn.Provider), idn.ExternalUserID)
	if _, ok := f.m[k]; !ok {
		return gorm.ErrRecordNotFound
	}
	f.m[k] = idn
	return nil
}

func (f *fakeIdentityRepo) DeleteByProviderExternal(_ context.Context, provider identity.Provider, external string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := identityKey(provider, external)
	if _, ok := f.m[k]; !ok {
		return gorm.ErrRecordNotFound
	}
	delete(f.m, k)
	return nil
}

func (f *fakeIdentityRepo) DeleteByUserIDProvider(_ context.Context, userID uuid.UUID, provider identity.Provider) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for k, idn := range f.m {
		if idn.UserID == userID && idn.Provider == provider.String() {
			delete(f.m, k)
			found = true
		}
	}
	if !found {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (f *fakeIdentityRepo) get(provider identity.Provider, external string) *identity.Identity {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.m[identityKey(provider, external)]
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
	store *userStore
}

func (f *fakeAuth) Register(_ context.Context, req auth.RegisterRequest) (*user.UserResponse, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if _, ok := f.store.byEmail[req.Email]; ok {
		return nil, user.ErrUserAlreadyExists
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	u := &user.User{ID: uuid.New(), Name: req.Name, Email: req.Email, Password: string(hash), IsActive: false, Role: "user"}
	f.store.add(u)
	return &user.UserResponse{ID: u.ID, Name: u.Name, Email: u.Email, IsActive: false, Role: "user"}, nil
}

func (f *fakeAuth) Login(_ context.Context, req auth.LoginRequest) (*auth.AuthResponse, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	u, ok := f.store.byEmail[req.Email]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.Password), []byte(req.Password)); err != nil {
		return nil, errors.New("invalid credentials")
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, auth.CustomClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: u.ID.String()},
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

type fakeActivationSvc struct {
	store *userStore
}

func (f *fakeActivationSvc) GenerateKeys(_ context.Context, createdBy uuid.UUID, count int) ([]*activation.ActivationKey, error) {
	keys := make([]*activation.ActivationKey, 0, count)
	for i := 0; i < count; i++ {
		keys = append(keys, &activation.ActivationKey{ID: uuid.New(), Code: "TEST-KEY"})
	}
	return keys, nil
}

func (f *fakeActivationSvc) Activate(_ context.Context, userID uuid.UUID, code string) error {
	switch code {
	case "BAD":
		return activation.ErrInvalidKey
	case "USED":
		return activation.ErrKeyAlreadyUsed
	}
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	u, ok := f.store.byID[userID]
	if !ok {
		return user.ErrUserNotFound
	}
	if u.IsActive {
		return activation.ErrAlreadyActive
	}
	u.IsActive = true
	return nil
}

func (f *fakeActivationSvc) ListKeys(_ context.Context, _, _ int) ([]*activation.ActivationKey, int64, error) {
	return nil, 0, nil
}

func (f *fakeActivationSvc) IsActive(_ context.Context, userID uuid.UUID) (bool, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	u, ok := f.store.byID[userID]
	if !ok {
		return false, user.ErrUserNotFound
	}
	return u.IsActive, nil
}

type fakeAssistant struct {
	related     bool
	answer      string
	classifyErr error
	answerErr   error
	answered    int
	decide      *AgentDecision
	decideErr   error
	decided     int
	exit        bool
	exitErr     error
	exitAsked   int
}

func (f *fakeAssistant) ClassifyRelated(_ context.Context, _, _ string) (bool, error) {
	return f.related, f.classifyErr
}

func (f *fakeAssistant) Answer(_ context.Context, _, _ string) (string, error) {
	f.answered++
	return f.answer, f.answerErr
}

func (f *fakeAssistant) WantsToExit(_ context.Context, _, _, _, _ string) (bool, error) {
	f.exitAsked++
	return f.exit, f.exitErr
}

func (f *fakeAssistant) Decide(_ context.Context, _, _ string) (*AgentDecision, error) {
	f.decided++
	if f.decideErr != nil {
		return nil, f.decideErr
	}
	if f.classifyErr != nil {
		return nil, f.classifyErr
	}
	if f.decide != nil {
		return f.decide, nil
	}
	// Mặc định cho test cũ: map related/answer sang decision.
	if !f.related {
		return &AgentDecision{Scope: AgentScopeOutOfScope, Tool: AgentToolChat, Reply: "out of scope"}, nil
	}
	return &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolChat, Reply: f.answer}, nil
}

func f64(v float64) *float64 { return &v }
func fi(v int) *int          { return &v }

type fakeProfileSvc struct {
	upserted  *profile.UpdateProfileRequest
	resp      *profile.ProfileResponse
	upsertErr error
}

func (f *fakeProfileSvc) Get(_ context.Context, _ uuid.UUID) (*profile.ProfileResponse, error) {
	if f.resp != nil {
		return f.resp, nil
	}
	return &profile.ProfileResponse{}, nil
}

func (f *fakeProfileSvc) Upsert(_ context.Context, userID uuid.UUID, req profile.UpdateProfileRequest) (*profile.ProfileResponse, error) {
	f.upserted = &req
	if f.upsertErr != nil {
		return nil, f.upsertErr
	}
	if f.resp != nil {
		return f.resp, nil
	}
	return &profile.ProfileResponse{UserID: userID}, nil
}

// ---------------------------------------------------------------- helpers

func setup() (*service, *fakeRepo, *fakeCache, *fakeBot, *userStore) {
	return setupWithAssistant(nil, "test")
}

func setupWithAssistant(asst Assistant, env string) (*service, *fakeRepo, *fakeCache, *fakeBot, *userStore) {
	repo := newFakeRepo()
	c := newFakeCache()
	bot := &fakeBot{}
	store := newUserStore()
	hash, err := bcrypt.GenerateFromPassword([]byte("secret123"), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
	store.add(&user.User{ID: uuid.New(), Name: "Seed", Email: "user@example.com", Password: string(hash), IsActive: true, Role: "user"})
	svc := &service{
		repo:        repo,
		cache:       c,
		auth:        &fakeAuth{store: store},
		users:       &fakeUserSvc{store: store},
		activations: &fakeActivationSvc{store: store},
		profiles:    &fakeProfileSvc{},
		env:         env,
		assistant:   asst,
		identities:  newFakeIdentityRepo(),
		log:         slog.Default(),
	}
	return svc, repo, c, bot, store
}

// linkSeed gắn telegramID vào user có sẵn email trong store.
func linkSeed(ctx context.Context, t *testing.T, repo *fakeRepo, store *userStore, tgID int64, email string) uuid.UUID {
	t.Helper()
	store.mu.Lock()
	u, ok := store.byEmail[email]
	store.mu.Unlock()
	if !ok {
		t.Fatalf("seed user %s missing", email)
	}
	if err := repo.Create(ctx, &TelegramAccount{UserID: u.ID, TelegramID: tgID, Username: "tester"}); err != nil {
		t.Fatal(err)
	}
	return u.ID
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
	svc, repo, _, bot, _ := setup()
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
	svc, repo, _, bot, _ := setup()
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
	// State đã xóa: nhắn tiếp phải rơi vào pre-gate login.
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "user@example.com")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đăng nhập") {
		t.Fatalf("state must be cleared after turn3, got %q", got)
	}
}

func TestLoginUnknownUser(t *testing.T) {
	svc, _, _, bot, _ := setup()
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
	svc, repo, _, bot, _ := setup()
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
	svc, _, _, bot, _ := setup()
	ctx := context.Background()

	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "/login"))
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/help")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "/login") || !strings.Contains(got, "/logout") {
		t.Fatalf("/help must list commands, got %q", got)
	}
	// Trạng thái login đã hủy: text thường rơi vào pre-gate login.
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "user@example.com")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đăng nhập") {
		t.Fatalf("cancelled flow must fall back to login gate, got %q", got)
	}
}

func TestLogout(t *testing.T) {
	svc, repo, _, bot, _ := setup()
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

func TestHelpListsAllCommandsAndDropsTools(t *testing.T) {
	svc, _, _, bot, _ := setup()
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "/help")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	for _, cmd := range []string{"/start", "/link", "/login", "/sign-up", "/logout",
		"/change-username", "/change-email", "/change-password", "/unlink",
		"/can", "/an", "/daily-report", "/readme", "/help"} {
		if !strings.Contains(got, cmd) {
			t.Fatalf("/help missing %s, got %q", cmd, got)
		}
	}
	if strings.Contains(got, "/tools") || strings.Contains(got, "/homnay") {
		t.Fatalf("/help must not advertise removed commands, got %q", got)
	}
}

func TestPlainTextWithoutState(t *testing.T) {
	svc, _, _, bot, _ := setup()
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "xin chào")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đăng nhập") {
		t.Fatalf("unlinked free text must require login, got %q", got)
	}
}

func TestQuestionLegacyWithoutAssistant(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()
	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "1 bát phở bao nhiêu calo?")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "/help") {
		t.Fatalf("linked free text without assistant must keep legacy reply, got %q", got)
	}
}

func TestQuestionBlockedWhenUnrelated(t *testing.T) {
	asst := &fakeAssistant{decide: &AgentDecision{Scope: AgentScopeOutOfScope, Tool: AgentToolChat, Reply: agentOutOfScopeReply}}
	svc, repo, _, bot, store := setupWithAssistant(asst, "test")
	ctx := context.Background()
	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "thời tiết hôm nay thế nào?")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	if !strings.Contains(got, "đéo") && !strings.Contains(got, "cút") && !strings.Contains(got, "/help") {
		t.Fatalf("unrelated question must be blocked with persona, got %q", got)
	}
	if asst.decided != 1 {
		t.Fatal("decide must be called once")
	}
	if asst.answered != 0 {
		t.Fatal("answer must not be called for unrelated question")
	}
}

func TestQuestionAnsweredWhenRelated(t *testing.T) {
	asst := &fakeAssistant{related: true, answer: "1 bát phở bò khoảng 450 calo."}
	svc, repo, _, bot, store := setupWithAssistant(asst, "test")
	ctx := context.Background()
	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "1 bát phở bao nhiêu calo?")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); got != "1 bát phở bò khoảng 450 calo." {
		t.Fatalf("related question must be answered, got %q", got)
	}
}

func TestQuestionTooLong(t *testing.T) {
	asst := &fakeAssistant{related: true, answer: "x"}
	svc, repo, _, bot, store := setupWithAssistant(asst, "test")
	ctx := context.Background()
	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, strings.Repeat("a", 2001))); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "rút gọn") {
		t.Fatalf("long question must be shortened, got %q", got)
	}
	if asst.decided != 0 {
		t.Fatal("LLM must not be called for overlong question")
	}
}

func TestAssistantErrorDevShowsDetail(t *testing.T) {
	asst := &fakeAssistant{classifyErr: errors.New("boom-conn-refused")}
	svc, repo, _, bot, store := setupWithAssistant(asst, "dev")
	ctx := context.Background()
	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "1 bát phở bao nhiêu calo?")); err != nil {
		t.Fatalf("error must be swallowed after user report, got %v", err)
	}
	if got := bot.last(); !strings.Contains(got, "boom-conn-refused") {
		t.Fatalf("dev must show detail in chat, got %q", got)
	}
}

func TestAssistantErrorProdHidesDetail(t *testing.T) {
	asst := &fakeAssistant{classifyErr: errors.New("boom-conn-refused")}
	svc, repo, _, bot, store := setupWithAssistant(asst, "production")
	ctx := context.Background()
	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "1 bát phở bao nhiêu calo?")); err != nil {
		t.Fatalf("error must be swallowed after user report, got %v", err)
	}
	got := bot.last()
	if !strings.Contains(got, "thử lại sau") {
		t.Fatalf("prod must show generic error, got %q", got)
	}
	if strings.Contains(got, "boom-conn-refused") {
		t.Fatalf("prod must not leak detail, got %q", got)
	}
}

func TestReadmeShowsBusinessGuideOnly(t *testing.T) {
	svc, _, _, bot, _ := setup()
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "/readme")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	for _, want := range []string{"Calo Tracking", "/login", "/sign-up", "/daily-report", "/help", "/logout"} {
		if !strings.Contains(got, want) {
			t.Fatalf("/readme missing %q, got %q", want, got)
		}
	}
	for _, leak := range []string{"Redis", "JWT", "webhook", "API", "ENVIRONMENT"} {
		if strings.Contains(got, leak) {
			t.Fatalf("/readme must not leak internals (%q), got %q", leak, got)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	// Pre-gate: "/nope" không khớp command nào → fall back sang nhánh agent,
	// mà agent gate yêu cầu đăng nhập trước.
	svc, _, _, bot, _ := setup()
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "/nope")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đăng nhập") {
		t.Fatalf("unknown command must fall back to agent (login gate), got %q", got)
	}
}

func TestPreGateKnownCommands(t *testing.T) {
	for _, tc := range []struct{ text string }{{"/can 70"}, {"/an phở bò"}, {"/daily-report"}, {"/help"}, {"/login"}} {
		if !isKnownCommand(tc.text) {
			t.Fatalf("%q must be known command", tc.text)
		}
	}
	for _, tc := range []string{"xin chào", "tao 70kg", "/nope", "/lạ", "/homnay", "/tools"} {
		if isKnownCommand(tc) {
			t.Fatalf("%q must fall back to agent", tc)
		}
	}
}

func TestSignupFlowSuccess(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/sign-up")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "tên") {
		t.Fatalf("turn1 must ask name, got %q", got)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "Nguyen Van A")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "email") {
		t.Fatalf("turn2 must ask email, got %q", got)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "new@example.com")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "password") {
		t.Fatalf("turn3 must ask password, got %q", got)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "secret123")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "thành công") {
		t.Fatalf("turn4 must report success, got %q", got)
	}
	store.mu.Lock()
	u := store.byEmail["new@example.com"]
	store.mu.Unlock()
	if u == nil || u.Name != "Nguyen Van A" {
		t.Fatalf("user must be created with name, got %+v", u)
	}
	acct, err := repo.GetByTelegramID(ctx, 42)
	if err != nil {
		t.Fatalf("link must be created: %v", err)
	}
	if acct.UserID != u.ID {
		t.Fatal("link must point to the new user")
	}
}

func TestSignupDuplicateEmail(t *testing.T) {
	svc, repo, _, bot, _ := setup()
	ctx := context.Background()

	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "/sign-up"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "Someone"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "user@example.com"))
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "secret123")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "email đã được dùng") {
		t.Fatalf("duplicate email must fail, got %q", got)
	}
	if _, err := repo.GetByTelegramID(ctx, 42); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("no link must be created on failure")
	}
}

func TestSignupInvalidEmailAndShortPassword(t *testing.T) {
	svc, _, _, bot, _ := setup()
	ctx := context.Background()

	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "/sign-up"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "Someone"))
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "not-an-email")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Sai rồi (1/3)") || !strings.Contains(got, "email") {
		t.Fatalf("bad email must be retried, got %q", got)
	}
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "ok@example.com"))
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "short")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Sai rồi (1/3)") || !strings.Contains(got, "password") {
		t.Fatalf("short password must be retried, got %q", got)
	}
}

func TestSignupRetryAbortsAfterThreeFails(t *testing.T) {
	svc, _, _, bot, _ := setup()
	ctx := context.Background()

	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "/sign-up"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "Someone"))
	for i := 1; i <= 3; i++ {
		if err := svc.HandleUpdate(ctx, bot, update(100, 42, "không phải email")); err != nil {
			t.Fatal(err)
		}
		if i < 3 {
			if got := bot.last(); !strings.Contains(got, strconv.Itoa(i)+"/3") {
				t.Fatalf("turn %d must show retry count, got %q", i, got)
			}
		}
	}
	if got := bot.last(); !strings.Contains(got, "dẹp") {
		t.Fatalf("3rd fail must abort the flow, got %q", got)
	}
	if _, ok, _ := svc.getFlowState(ctx, 100); ok {
		t.Fatal("flow state must be cleared after 3 fails")
	}
}

func TestFlowExitByKeyword(t *testing.T) {
	svc, _, _, bot, _ := setup()
	ctx := context.Background()

	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "/sign-up"))
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "thôi")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "dẹp") {
		t.Fatalf("exit keyword must abort the flow, got %q", got)
	}
	if _, ok, _ := svc.getFlowState(ctx, 100); ok {
		t.Fatal("flow state must be cleared on exit")
	}
}

func TestFlowExitByAssistant(t *testing.T) {
	asst := &fakeAssistant{exit: true}
	svc, _, _, bot, _ := setupWithAssistant(asst, "test")
	ctx := context.Background()

	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "/sign-up"))
	_ = svc.HandleUpdate(ctx, bot, update(100, 42, "Someone"))
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "câu này đéo phải email")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "dẹp") {
		t.Fatalf("assistant exit intent must abort the flow, got %q", got)
	}
	if asst.exitAsked == 0 {
		t.Fatal("assistant must be asked to classify exit intent")
	}
}

func TestSignupAlreadyLinked(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/sign-up")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đã đăng nhập") {
		t.Fatalf("must report already logged in, got %q", got)
	}
}

func TestChangeUsernameInlineAndAsk(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/change-username")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "chưa đăng nhập") {
		t.Fatalf("unlinked user must be told to log in, got %q", got)
	}

	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/change-username Tran Thi B")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Tran Thi B") {
		t.Fatalf("inline rename must confirm, got %q", got)
	}

	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/change-username")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "tên hiển thị mới") {
		t.Fatalf("must ask new name, got %q", got)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "Le Van C")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Le Van C") {
		t.Fatalf("ask flow must confirm, got %q", got)
	}
	store.mu.Lock()
	u := store.byEmail["user@example.com"]
	store.mu.Unlock()
	if u.Name != "Le Van C" {
		t.Fatalf("name must be updated, got %q", u.Name)
	}
}

func TestChangeEmailDuplicate(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/change-email new@example.com")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "new@example.com") {
		t.Fatalf("email change must confirm, got %q", got)
	}

	// Tạo user thứ hai chiếm new2@example.com qua /sign-up trên chat khác.
	_ = svc.HandleUpdate(ctx, bot, update(200, 43, "/sign-up"))
	_ = svc.HandleUpdate(ctx, bot, update(200, 43, "Other"))
	_ = svc.HandleUpdate(ctx, bot, update(200, 43, "other@example.com"))
	_ = svc.HandleUpdate(ctx, bot, update(200, 43, "secret123"))

	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/change-email other@example.com")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đã được dùng") {
		t.Fatalf("taken email must fail, got %q", got)
	}
}

func TestChangePasswordSuccess(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/change-password")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "hiện tại") {
		t.Fatalf("turn1 must ask current password, got %q", got)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "secret123")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "mới") {
		t.Fatalf("turn2 must ask new password, got %q", got)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "newsecret1")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "thành công") {
		t.Fatalf("turn3 must report success, got %q", got)
	}
	// Mật khẩu mới phải đăng nhập được, mật khẩu cũ thì không.
	fa := &fakeAuth{store: store}
	if _, err := fa.Login(ctx, auth.LoginRequest{Email: "user@example.com", Password: "newsecret1"}); err != nil {
		t.Fatalf("login with new password must work: %v", err)
	}
	if _, err := fa.Login(ctx, auth.LoginRequest{Email: "user@example.com", Password: "secret123"}); err == nil {
		t.Fatal("old password must no longer work")
	}
}

func TestChangePasswordWrongCurrent(t *testing.T) {
	svc, repo, _, bot, store := setup()
	ctx := context.Background()

	linkSeed(ctx, t, repo, store, 42, "user@example.com")
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "/change-password")); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "wrongpass")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Sai rồi (1/3)") {
		t.Fatalf("wrong current password must be retried, got %q", got)
	}
	// Vẫn còn trong flow để nhập lại mật khẩu hiện tại.
	if _, ok, _ := svc.getFlowState(ctx, 100); !ok {
		t.Fatal("wrong current password must keep the flow alive")
	}
}
