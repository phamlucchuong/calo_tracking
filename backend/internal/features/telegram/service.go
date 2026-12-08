package telegram

// Telegram base cho calo-tracking: chỉ quản lý liên kết tài khoản
// (link-code qua Redis + webhook). Logic domain (calo/meal/...) sẽ gọi
// vào đây sau, không nằm trong gói base.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"math/big"
	"strconv"
	"strings"
	"time"

	"chuongpl/calo-tracking/internal/feature/auth"
	"chuongpl/calo-tracking/internal/platform/cache"
	"chuongpl/calo-tracking/internal/platform/db"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrTelegramNotLinked   = errors.New("telegram account is not linked")
	ErrTelegramInvalidCode = errors.New("invalid or expired link code")
)

const (
	linkCodeTTL = 10 * time.Minute
	loginTTL    = 5 * time.Minute

	linkKeyPrefix = "tg:link:"
	// loginKeyPrefix lưu trạng thái nhiều-turn của /login theo chat:
	// tg:login:<chatID> -> {"step":"username"|"password","username":"..."}.
	loginKeyPrefix = "tg:login:"
)

// commandDef là một lệnh bot: tên (sau dấu /) + mô tả hiện trong /tools.
type commandDef struct {
	name string
	desc string
}

// commands là danh sách lệnh duy nhất của bot. handleCommand dispatch theo
// bảng này; /tools liệt kê toàn bộ.
var commands = []commandDef{
	{name: "start", desc: "bắt đầu, hướng dẫn liên kết tài khoản"},
	{name: "link", desc: "/link <mã> — liên kết tài khoản (lấy mã trong app)"},
	{name: "login", desc: "/login — đăng nhập bằng username + password"},
	{name: "logout", desc: "/logout — đăng xuất tài khoản hiện tại"},
	{name: "unlink", desc: "/unlink — hủy liên kết"},
	{name: "tools", desc: "/tools — liệt kê các lệnh"},
	{name: "help", desc: "/help — xem trợ giúp"},
}

// Service là hợp đồng base của Telegram: app dùng CreateLinkCode /
// GetAccount / UnlinkByUser; Bot API gọi HandleUpdate qua webhook.
type Service interface {
	CreateLinkCode(ctx context.Context, userID uuid.UUID) (string, error)
	GetAccount(ctx context.Context, userID uuid.UUID) (*TelegramAccount, error)
	UnlinkByUser(ctx context.Context, userID uuid.UUID) error
	HandleUpdate(ctx context.Context, client BotClient, update Update) error
}

type service struct {
	repo  Repository
	cache cache.Cache
	auth  auth.Service
	log   *slog.Logger
}

func NewService(repo Repository, cache cache.Cache, authSvc auth.Service, log *slog.Logger) Service {
	return &service{
		repo:  repo,
		cache: cache,
		auth:  authSvc,
		log:   log,
	}
}

func linkKey(code string) string { return linkKeyPrefix + code }

func (s *service) CreateLinkCode(ctx context.Context, userID uuid.UUID) (string, error) {
	for i := 0; i < 5; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(900000))
		if err != nil {
			return "", err
		}
		code := strconv.FormatInt(n.Int64()+100000, 10)
		exists, err := s.cache.Exists(ctx, linkKey(code))
		if err != nil {
			return "", err
		}
		if exists {
			continue
		}
		if err := s.cache.Set(ctx, linkKey(code), userID.String(), linkCodeTTL); err != nil {
			return "", err
		}
		return code, nil
	}
	return "", errors.New("failed to generate link code")
}

func (s *service) GetAccount(ctx context.Context, userID uuid.UUID) (*TelegramAccount, error) {
	account, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTelegramNotLinked
		}
		return nil, err
	}
	return account, nil
}

func (s *service) UnlinkByUser(ctx context.Context, userID uuid.UUID) error {
	if err := s.repo.DeleteByUserID(ctx, userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrTelegramNotLinked
		}
		return err
	}
	return nil
}

func (s *service) HandleUpdate(ctx context.Context, client BotClient, update Update) error {
	msg := update.Message
	if msg == nil || strings.TrimSpace(msg.Text) == "" {
		return nil
	}
	chatID := msg.Chat.ID
	text := strings.TrimSpace(msg.Text)
	telegramID := telegramIDOf(msg)
	username := usernameOf(msg)

	if strings.HasPrefix(text, "/") {
		// Lệnh luôn được ưu tiên: hủy trạng thái /login dở dang rồi dispatch.
		_ = s.clearLoginState(ctx, chatID)
		return s.handleCommand(ctx, client, chatID, telegramID, username, text)
	}
	if state, ok, err := s.getLoginState(ctx, chatID); err != nil {
		return err
	} else if ok {
		return s.handleLoginStep(ctx, client, chatID, telegramID, username, text, state)
	}
	return client.SendMessage(ctx, chatID, "Tôi chưa hiểu. Gõ /tools để xem các lệnh.")
}

func telegramIDOf(msg *Message) int64 {
	if msg.From != nil {
		return msg.From.ID
	}
	return 0
}

func usernameOf(msg *Message) string {
	if msg.From != nil {
		return msg.From.Username
	}
	return ""
}

func splitCommand(text string) (string, []string) {
	fields := strings.Fields(text)
	cmd := strings.TrimPrefix(fields[0], "/")
	if i := strings.Index(cmd, "@"); i >= 0 {
		cmd = cmd[:i]
	}
	return strings.ToLower(cmd), fields[1:]
}

func (s *service) handleCommand(ctx context.Context, client BotClient, chatID, telegramID int64, username, text string) error {
	cmd, args := splitCommand(text)
	switch cmd {
	case "start":
		if len(args) > 0 {
			return s.linkWithCode(ctx, client, chatID, telegramID, username, args[0])
		}
		return client.SendMessage(ctx, chatID, "Chào bạn! Tôi là trợ lý Calo Tracking.\nĐể liên kết tài khoản, lấy mã trong app (mục Telegram) rồi gửi:\n/link <mã>\n\nGõ /help để xem mọi lệnh.")
	case "link":
		if len(args) == 0 {
			return client.SendMessage(ctx, chatID, "Dùng: /link <mã>. Lấy mã liên kết trong app (mục Telegram, hiệu lực 10 phút).")
		}
		return s.linkWithCode(ctx, client, chatID, telegramID, username, args[0])
	case "unlink":
		if err := s.repo.DeleteByTelegramID(ctx, telegramID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return client.SendMessage(ctx, chatID, "Tài khoản Telegram này chưa liên kết với ai.")
			}
			return err
		}
		return client.SendMessage(ctx, chatID, "Đã hủy liên kết. Gõ /link <mã> để liên kết lại.")
	case "login":
		return s.startLogin(ctx, client, chatID, telegramID)
	case "logout":
		return s.logout(ctx, client, chatID, telegramID)
	case "tools":
		return client.SendMessage(ctx, chatID, toolsText())
	case "help":
		return client.SendMessage(ctx, chatID, helpText)
	default:
		return client.SendMessage(ctx, chatID, "Lệnh chưa hỗ trợ. Gõ /tools để xem danh sách lệnh.")
	}
}

// toolsText liệt kê toàn bộ lệnh từ bảng commands (single source of truth).
func toolsText() string {
	var b strings.Builder
	b.WriteString("Các lệnh khả dụng:")
	for _, c := range commands {
		b.WriteString("\n/")
		b.WriteString(c.name)
		b.WriteString(" — ")
		b.WriteString(c.desc)
	}
	return b.String()
}

func (s *service) linkWithCode(ctx context.Context, client BotClient, chatID, telegramID int64, username, code string) error {
	if telegramID == 0 {
		return client.SendMessage(ctx, chatID, "Không xác định được tài khoản Telegram của bạn, thử lại sau.")
	}
	code = strings.TrimSpace(code)
	rawUserID, err := s.cache.Get(ctx, linkKey(code))
	if err != nil {
		if errors.Is(err, cache.ErrCacheMiss) {
			return client.SendMessage(ctx, chatID, "Mã không đúng hoặc đã hết hạn (10 phút). Lấy mã mới trong app rồi thử lại.")
		}
		return err
	}
	userID, err := uuid.Parse(rawUserID)
	if err != nil {
		return err
	}
	_ = s.cache.Delete(ctx, linkKey(code))

	if err := s.upsertLink(ctx, userID, telegramID, username); err != nil {
		if errors.Is(err, errLinkRace) {
			return client.SendMessage(ctx, chatID, "Tài khoản này vừa được liên kết ở nơi khác, thử lại.")
		}
		return err
	}

	return client.SendMessage(ctx, chatID, "Liên kết thành công! Gõ /tools để xem các lệnh khả dụng.")
}

// errLinkRace: upsert chạm unique violation vì tài khoản vừa được liên kết
// ở nơi khác — caller trả message thân thiện thay vì 500.
var errLinkRace = errors.New("tài khoản này vừa được liên kết ở nơi khác, thử lại")

// upsertLink gắn telegramID vào userID: cập nhật bản ghi đã có theo
// telegramID hoặc userID, nếu chưa có thì tạo mới.
func (s *service) upsertLink(ctx context.Context, userID uuid.UUID, telegramID int64, username string) error {
	now := time.Now()
	if existing, err := s.repo.GetByTelegramID(ctx, telegramID); err == nil {
		existing.UserID = userID
		existing.Username = username
		existing.LinkedAt = now
		return s.repo.Update(ctx, existing)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	} else if mine, err := s.repo.GetByUserID(ctx, userID); err == nil {
		mine.TelegramID = telegramID
		mine.Username = username
		mine.LinkedAt = now
		if err := s.repo.Update(ctx, mine); err != nil {
			if db.IsUniqueViolation(err) {
				_ = s.repo.DeleteByTelegramID(ctx, telegramID)
				mine.TelegramID = telegramID
				return s.repo.Update(ctx, mine)
			}
			return err
		}
		return nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if err := s.repo.Create(ctx, &TelegramAccount{
		UserID:     userID,
		TelegramID: telegramID,
		Username:   username,
		LinkedAt:   now,
	}); err != nil {
		if db.IsUniqueViolation(err) {
			return errLinkRace
		}
		return err
	}
	return nil
}

const helpText = `Lệnh hỗ trợ:
/link <mã> — liên kết tài khoản (lấy mã trong app)
/login — đăng nhập bằng username + password
/logout — đăng xuất tài khoản hiện tại
/unlink — hủy liên kết
/tools — liệt kê các lệnh
/help — xem trợ giúp`

// loginState là trạng thái nhiều-turn của /login, lưu trong Redis theo chat.
type loginState struct {
	Step     string `json:"step"` // "username" | "password"
	Username string `json:"username,omitempty"`
}

func loginKey(chatID int64) string { return loginKeyPrefix + strconv.FormatInt(chatID, 10) }

func (s *service) getLoginState(ctx context.Context, chatID int64) (loginState, bool, error) {
	var st loginState
	raw, err := s.cache.Get(ctx, loginKey(chatID))
	if err != nil {
		if errors.Is(err, cache.ErrCacheMiss) {
			return st, false, nil
		}
		return st, false, err
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return st, false, err
	}
	return st, true, nil
}

func (s *service) setLoginState(ctx context.Context, chatID int64, st loginState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return s.cache.Set(ctx, loginKey(chatID), string(raw), loginTTL)
}

func (s *service) clearLoginState(ctx context.Context, chatID int64) error {
	return s.cache.Delete(ctx, loginKey(chatID))
}

// startLogin (turn 1 của /login): nếu chat đã gắn tài khoản thì báo đã đăng
// nhập, ngược lại mở trạng thái chờ username và hỏi turn 2.
func (s *service) startLogin(ctx context.Context, client BotClient, chatID, telegramID int64) error {
	if telegramID != 0 {
		if acct, err := s.repo.GetByTelegramID(ctx, telegramID); err == nil {
			name := acct.Username
			if name == "" {
				name = "hiện tại"
			}
			return client.SendMessage(ctx, chatID, "Bạn đã đăng nhập ("+name+"). Muốn đổi tài khoản, /logout trước.")
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}
	if err := s.setLoginState(ctx, chatID, loginState{Step: "username"}); err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, "Vui lòng nhập username (email đăng ký):")
}

// handleLoginStep xử lý turn 2 (username) và turn 3 (password) của /login.
func (s *service) handleLoginStep(ctx context.Context, client BotClient, chatID, telegramID int64, username, text string, st loginState) error {
	switch st.Step {
	case "username":
		name := strings.TrimSpace(text)
		if name == "" {
			return client.SendMessage(ctx, chatID, "Username không được để trống, vui lòng nhập lại:")
		}
		if err := s.setLoginState(ctx, chatID, loginState{Step: "password", Username: name}); err != nil {
			return err
		}
		return client.SendMessage(ctx, chatID, "Vui lòng nhập password:")
	case "password":
		if strings.TrimSpace(text) == "" {
			return client.SendMessage(ctx, chatID, "Password không được để trống, vui lòng nhập lại:")
		}
		_ = s.clearLoginState(ctx, chatID)
		return s.finishLogin(ctx, client, chatID, telegramID, username, st.Username, text)
	default:
		_ = s.clearLoginState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Phiên đăng nhập đã hết hạn, gõ /login để bắt đầu lại.")
	}
}

// finishLogin (turn 3 của /login): xác thực qua auth service rồi gắn
// telegramID vào user, trả kết quả thành công / thất bại kèm lỗi.
func (s *service) finishLogin(ctx context.Context, client BotClient, chatID, telegramID int64, username, loginName, password string) error {
	if telegramID == 0 {
		return client.SendMessage(ctx, chatID, "Không xác định được tài khoản Telegram của bạn, thử lại sau.")
	}
	resp, err := s.auth.Login(ctx, auth.LoginRequest{Email: loginName, Password: password})
	if err != nil {
		if isInvalidCredentials(err) {
			return client.SendMessage(ctx, chatID, "Đăng nhập thất bại: sai username hoặc password.")
		}
		s.log.Error("telegram login failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đăng nhập thất bại: lỗi hệ thống, thử lại sau.")
	}
	// Access token vừa được auth service mint trong cùng tiến trình nên
	// chỉ cần đọc sub (userID), không cần verify chữ ký ở đây.
	var claims auth.CustomClaims
	if _, _, err := new(jwt.Parser).ParseUnverified(resp.AccessToken, &claims); err != nil {
		s.log.Error("telegram login bad token", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đăng nhập thất bại: lỗi hệ thống, thử lại sau.")
	}
	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		s.log.Error("telegram login bad user id", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đăng nhập thất bại: lỗi hệ thống, thử lại sau.")
	}
	if err := s.upsertLink(ctx, userID, telegramID, username); err != nil {
		if errors.Is(err, errLinkRace) {
			return client.SendMessage(ctx, chatID, "Tài khoản này vừa được liên kết ở nơi khác, thử lại.")
		}
		return err
	}
	return client.SendMessage(ctx, chatID, "Đăng nhập thành công! Tài khoản Telegram này đã được liên kết. Gõ /tools để xem các lệnh.")
}

func isInvalidCredentials(err error) bool {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true
	}
	return strings.Contains(err.Error(), "invalid credentials")
}

// logout (/logout): hủy gắn kết của Telegram hiện tại (= đăng xuất).
func (s *service) logout(ctx context.Context, client BotClient, chatID, telegramID int64) error {
	_ = s.clearLoginState(ctx, chatID)
	if err := s.repo.DeleteByTelegramID(ctx, telegramID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return client.SendMessage(ctx, chatID, "Bạn chưa đăng nhập tài khoản nào. Gõ /login để bắt đầu.")
		}
		return err
	}
	return client.SendMessage(ctx, chatID, "Đã đăng xuất. Gõ /login để đăng nhập lại.")
}
