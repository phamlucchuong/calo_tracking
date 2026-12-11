package telegram

// Telegram cho calo-tracking: liên kết tài khoản (link-code qua Redis +
// webhook) và ghi nhận nhanh /can, /an, /homnay qua body/nutrition service.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"math/big"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"chuongpl/calo-tracking/internal/feature/activation"
	"chuongpl/calo-tracking/internal/feature/auth"
	"chuongpl/calo-tracking/internal/feature/identity"
	"chuongpl/calo-tracking/internal/feature/user"
	"chuongpl/calo-tracking/internal/features/body"
	"chuongpl/calo-tracking/internal/features/nutrition"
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
	flowTTL     = 5 * time.Minute

	linkKeyPrefix = "tg:link:"
	// flowKeyPrefix lưu trạng thái nhiều-turn của các lệnh tương tác
	// (/login, /sign-up, /change-*) theo chat:
	// tg:flow:<chatID> -> {"flow":...,"step":...}.
	flowKeyPrefix = "tg:flow:"

	minPasswordLength = 8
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
	{name: "sign-up", desc: "/sign-up — tạo tài khoản mới và liên kết luôn"},
	{name: "active", desc: "/active <key> — kích hoạt tài khoản bằng key được cấp"},
	{name: "logout", desc: "/logout — đăng xuất tài khoản hiện tại"},
	{name: "change-username", desc: "/change-username [tên mới] — đổi tên hiển thị"},
	{name: "change-email", desc: "/change-email [email mới] — đổi email đăng nhập"},
	{name: "change-password", desc: "/change-password — đổi mật khẩu"},
	{name: "unlink", desc: "/unlink — hủy liên kết"},
	{name: "can", desc: "/can <kg> — ghi cân nặng. Ví dụ: /can 70.5"},
	{name: "an", desc: "/an <tên món> [số lượng] — ghi món ăn. Ví dụ: /an phở bò 1"},
	{name: "homnay", desc: "/homnay — báo cáo calo/nước/cân hôm nay"},
	{name: "readme", desc: "/readme — giới thiệu app và hướng dẫn sử dụng"},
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
	repo        Repository
	cache       cache.Cache
	auth        auth.Service
	users       user.Service
	activations activation.Service
	body        body.Service
	meals       nutrition.Service
	env         string
	assistant   Assistant // nil = tắt hỏi-đáp AI, text lạ giữ behavior cũ
	identities  identity.Repository
	log         *slog.Logger
}

func NewService(repo Repository, cache cache.Cache, authSvc auth.Service, userSvc user.Service, activations activation.Service, bodySvc body.Service, nutritionSvc nutrition.Service, env string, assistant Assistant, identities identity.Repository, log *slog.Logger) Service {
	return &service{
		repo:        repo,
		cache:       cache,
		auth:        authSvc,
		users:       userSvc,
		activations: activations,
		body:        bodySvc,
		meals:       nutritionSvc,
		env:         env,
		assistant:   assistant,
		identities:  identities,
		log:         log,
	}
}

// isDevEnv cho phép bot nhắn chi tiết lỗi vào chat ở môi trường phát triển.
func (s *service) isDevEnv() bool {
	return s.env == "dev" || s.env == "local"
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
	// Xóa luôn identity mapping của provider này (không còn thì bỏ qua).
	if err := s.identities.DeleteByUserIDProvider(ctx, userID, identity.ProviderTelegram); err != nil &&
		!errors.Is(err, gorm.ErrRecordNotFound) {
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
		// Lệnh luôn được ưu tiên: hủy flow dở dang rồi dispatch.
		_ = s.clearFlowState(ctx, chatID)
		return s.runAndReport(ctx, client, chatID, func() error {
			return s.handleCommand(ctx, client, chatID, telegramID, username, text)
		})
	}
	if st, ok, err := s.getFlowState(ctx, chatID); err != nil {
		return s.reportError(ctx, client, chatID, err)
	} else if ok {
		return s.runAndReport(ctx, client, chatID, func() error {
			return s.handleFlowStep(ctx, client, chatID, telegramID, username, text, st)
		})
	}
	return s.runAndReport(ctx, client, chatID, func() error {
		return s.handleQuestion(ctx, client, chatID, telegramID, text)
	})
}

// runAndReport chạy fn; lỗi hạ tầng thì log chi tiết và báo cho user một
// tin nhắn (kèm detail khi ENVIRONMENT=dev), rồi nuốt lỗi để Telegram
// không retry ồ ạt cùng một update.
func (s *service) runAndReport(ctx context.Context, client BotClient, chatID int64, fn func() error) error {
	if err := fn(); err != nil {
		return s.reportError(ctx, client, chatID, err)
	}
	return nil
}

func (s *service) reportError(ctx context.Context, client BotClient, chatID int64, err error) error {
	s.log.Error("telegram update failed", slog.String("error", err.Error()))
	msg := "Đã có lỗi xảy ra, vui lòng thử lại sau."
	if s.isDevEnv() {
		msg = "Đã có lỗi xảy ra (dev): " + err.Error()
	}
	if sendErr := client.SendMessage(ctx, chatID, msg); sendErr != nil {
		return sendErr
	}
	return nil
}

// handleQuestion xử lý text tự do:
//  1. pre-gate: chưa đăng nhập thì yêu cầu login trước;
//  2. gate active: chưa kích hoạt thì yêu cầu /active <key> trước;
//  3. LLM phân loại mức liên quan, chặn câu không liên quan;
//  4. câu liên quan được LLM trả lời.
func (s *service) handleQuestion(ctx context.Context, client BotClient, chatID, telegramID int64, text string) error {
	if _, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID); err != nil || !ok {
		return err
	}
	if s.assistant == nil {
		return client.SendMessage(ctx, chatID, "Tôi chưa hiểu. Gõ /tools để xem các lệnh.")
	}
	if n := len([]rune(text)); n > maxQuestionRunes {
		return client.SendMessage(ctx, chatID, "Câu hỏi hơi dài, bạn rút gọn lại giúp mình nhé.")
	}
	sessionID := "tg:" + strconv.FormatInt(telegramID, 10)
	related, err := s.assistant.ClassifyRelated(ctx, sessionID, text)
	if err != nil {
		return err
	}
	if !related {
		return client.SendMessage(ctx, chatID, "Câu này chưa liên quan đến theo dõi calo. Bạn hỏi về món ăn, bữa ăn, cân nặng, dinh dưỡng hoặc cách dùng app nhé.")
	}
	answer, err := s.assistant.Answer(ctx, sessionID, text)
	if err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, answer)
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
		if err := s.unlinkTelegramID(ctx, telegramID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return client.SendMessage(ctx, chatID, "Tài khoản Telegram này chưa liên kết với ai.")
			}
			return err
		}
		return client.SendMessage(ctx, chatID, "Đã hủy liên kết. Gõ /link <mã> để liên kết lại.")
	case "login":
		return s.startLogin(ctx, client, chatID, telegramID)
	case "sign-up":
		return s.startSignup(ctx, client, chatID, telegramID)
	case "active":
		return s.activateWithKey(ctx, client, chatID, telegramID, args)
	case "logout":
		return s.logout(ctx, client, chatID, telegramID)
	case "change-username":
		return s.changeUsername(ctx, client, chatID, telegramID, args)
	case "change-email":
		return s.changeEmail(ctx, client, chatID, telegramID, args)
	case "change-password":
		return s.startChangePassword(ctx, client, chatID, telegramID)
	case "can":
		return s.logWeight(ctx, client, chatID, telegramID, args)
	case "an":
		return s.logMeal(ctx, client, chatID, telegramID, args)
	case "homnay":
		return s.todaySummary(ctx, client, chatID, telegramID)
	case "tools":
		return client.SendMessage(ctx, chatID, toolsText())
	case "readme":
		return client.SendMessage(ctx, chatID, readmeText)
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

	if u, err := s.users.GetByID(ctx, userID); err == nil && !u.IsActive {
		return client.SendMessage(ctx, chatID, "Liên kết thành công! Tài khoản chưa được kích hoạt — nhập key bằng lệnh /active <key> để mở khóa.")
	}

	return client.SendMessage(ctx, chatID, "Liên kết thành công! Gõ /tools để xem các lệnh khả dụng.")
}

// errLinkRace: upsert chạm unique violation vì tài khoản vừa được liên kết
// ở nơi khác — caller trả message thân thiện thay vì 500.
var errLinkRace = errors.New("tài khoản này vừa được liên kết ở nơi khác, thử lại")

// upsertLink gắn telegramID vào user rồi lưu external id vào bảng identities
// (đăng ký/liên kết qua bot). Dùng chung cho /link, /login, /sign-up.
func (s *service) upsertLink(ctx context.Context, userID uuid.UUID, telegramID int64, username string) error {
	if err := s.upsertTelegramLink(ctx, userID, telegramID, username); err != nil {
		return err
	}
	return s.ensureIdentity(ctx, userID, telegramID)
}

// ensureIdentity lưu external id khi liên kết qua bot: chưa có thì tạo,
// có rồi khác user thì chuyển sang user mới (đổi chủ tài khoản Telegram).
func (s *service) ensureIdentity(ctx context.Context, userID uuid.UUID, telegramID int64) error {
	ext := extID(telegramID)
	existing, err := s.identities.GetByProviderExternal(ctx, identity.ProviderTelegram, ext)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return s.identities.Create(ctx, &identity.Identity{
			UserID:         userID,
			Provider:       identity.ProviderTelegram.String(),
			ExternalUserID: ext,
		})
	}
	if existing.UserID == userID {
		return nil
	}
	existing.UserID = userID
	return s.identities.Update(ctx, existing)
}

func extID(telegramID int64) string { return strconv.FormatInt(telegramID, 10) }

// unlinkTelegramID xóa liên kết Telegram + identity mapping (best-effort:
// identity thiếu thì bỏ qua, telegram row thiếu thì báo RecordNotFound).
func (s *service) unlinkTelegramID(ctx context.Context, telegramID int64) error {
	if err := s.repo.DeleteByTelegramID(ctx, telegramID); err != nil {
		return err
	}
	if err := s.identities.DeleteByProviderExternal(ctx, identity.ProviderTelegram, extID(telegramID)); err != nil &&
		!errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return nil
}

// upsertTelegramLink gắn telegramID vào userID: cập nhật bản ghi đã có theo
// telegramID hoặc userID, nếu chưa có thì tạo mới.
func (s *service) upsertTelegramLink(ctx context.Context, userID uuid.UUID, telegramID int64, username string) error {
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
/sign-up — tạo tài khoản mới và liên kết luôn
/active <key> — kích hoạt tài khoản bằng key được cấp
/logout — đăng xuất tài khoản hiện tại
/change-username [tên mới] — đổi tên hiển thị
/change-email [email mới] — đổi email đăng nhập
/change-password — đổi mật khẩu
/unlink — hủy liên kết
/can <kg> — ghi cân nặng
/an <tên món> [số lượng] — ghi món ăn
/homnay — báo cáo calo/nước/cân hôm nay
/readme — giới thiệu app và hướng dẫn sử dụng
/tools — liệt kê các lệnh
/help — xem trợ giúp`

// readmeText chỉ mô tả nghiệp vụ cho người dùng, không nhắc gì về cách
// bot xử lý bên trong.
const readmeText = `Calo Tracking — trợ lý theo dõi calo qua Telegram.

App giúp bạn ghi nhận món ăn theo bữa, tổng hợp calo nạp vào mỗi ngày và theo dõi cân nặng, từ đó điều chỉnh ăn uống hợp lý hơn.

Cách dùng bot:
1. Bắt đầu với /start. Liên kết tài khoản bằng 1 trong 3 cách: /login (đã có tài khoản), /sign-up (tạo mới), /link <mã> (lấy mã trong app).
2. Kích hoạt tài khoản bằng key được cấp: /active <key>. Tài khoản chưa active không dùng được các tính năng ghi nhận/hỏi-đáp.
3. Nhắn câu hỏi tự do về món ăn, calo, bữa ăn, cân nặng, dinh dưỡng — bot trả lời sau khi bạn đã đăng nhập và kích hoạt.
4. Ghi nhanh mỗi ngày: /can <kg> để log cân, /an <tên món> [số lượng] để log bữa ăn, /homnay để xem báo cáo calo/nước/cân hôm nay.
5. Đổi thông tin khi cần: /change-username, /change-email, /change-password.
6. Xong việc: /logout để đăng xuất.
7. Xem lại lệnh bất cứ lúc nào: /tools. Trợ giúp nhanh: /help.

Lưu ý: hãy chat 1-1 với bot, không chia sẻ mật khẩu cho ai. Mỗi phiên nhập liệu chỉ hiệu lực vài phút, hết hạn thì gõ lại lệnh từ đầu.`

// flowState là trạng thái nhiều-turn của các lệnh tương tác, lưu trong
// Redis theo chat. Flow/step xác định handler tiếp theo trong handleFlowStep.
type flowState struct {
	Flow     string `json:"flow"` // "login" | "signup" | "change-username" | "change-email" | "change-password"
	Step     string `json:"step"`
	Username string `json:"username,omitempty"` // login: email; change-password: email hiện tại
	Name     string `json:"name,omitempty"`     // signup: tên
	Email    string `json:"email,omitempty"`    // signup: email
}

func flowKey(chatID int64) string { return flowKeyPrefix + strconv.FormatInt(chatID, 10) }

func (s *service) getFlowState(ctx context.Context, chatID int64) (flowState, bool, error) {
	var st flowState
	raw, err := s.cache.Get(ctx, flowKey(chatID))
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

func (s *service) setFlowState(ctx context.Context, chatID int64, st flowState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return s.cache.Set(ctx, flowKey(chatID), string(raw), flowTTL)
}

func (s *service) clearFlowState(ctx context.Context, chatID int64) error {
	return s.cache.Delete(ctx, flowKey(chatID))
}

// handleFlowStep điều phối input thường (không phải command) theo flow
// đang dở dang của chat.
func (s *service) handleFlowStep(ctx context.Context, client BotClient, chatID, telegramID int64, username, text string, st flowState) error {
	switch st.Flow {
	case "login":
		return s.handleLoginStep(ctx, client, chatID, telegramID, username, text, st)
	case "signup":
		return s.handleSignupStep(ctx, client, chatID, telegramID, username, text, st)
	case "change-username":
		return s.finishChangeUsername(ctx, client, chatID, telegramID, text)
	case "change-email":
		return s.finishChangeEmail(ctx, client, chatID, telegramID, text)
	case "change-password":
		return s.handleChangePasswordStep(ctx, client, chatID, telegramID, text, st)
	default:
		_ = s.clearFlowState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Phiên làm việc đã hết hạn, gõ /tools để bắt đầu lại.")
	}
}

// startLogin (turn 1 của /login): nếu chat đã gắn tài khoản thì báo đã đăng
// nhập, ngược lại mở trạng thái chờ username và hỏi turn 2.
func (s *service) startLogin(ctx context.Context, client BotClient, chatID, telegramID int64) error {
	if done, err := s.alreadyLinked(ctx, client, chatID, telegramID); err != nil || done {
		return err
	}
	if err := s.setFlowState(ctx, chatID, flowState{Flow: "login", Step: "username"}); err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, "Vui lòng nhập username (email đăng ký):")
}

// handleLoginStep xử lý turn 2 (username) và turn 3 (password) của /login.
func (s *service) handleLoginStep(ctx context.Context, client BotClient, chatID, telegramID int64, username, text string, st flowState) error {
	switch st.Step {
	case "username":
		name := strings.TrimSpace(text)
		if name == "" {
			return client.SendMessage(ctx, chatID, "Username không được để trống, vui lòng nhập lại:")
		}
		if err := s.setFlowState(ctx, chatID, flowState{Flow: "login", Step: "password", Username: name}); err != nil {
			return err
		}
		return client.SendMessage(ctx, chatID, "Vui lòng nhập password:")
	case "password":
		if strings.TrimSpace(text) == "" {
			return client.SendMessage(ctx, chatID, "Password không được để trống, vui lòng nhập lại:")
		}
		_ = s.clearFlowState(ctx, chatID)
		return s.finishLogin(ctx, client, chatID, telegramID, username, st.Username, text)
	default:
		_ = s.clearFlowState(ctx, chatID)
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
	if u, err := s.users.GetByID(ctx, userID); err == nil && !u.IsActive {
		return client.SendMessage(ctx, chatID, "Đăng nhập thành công! Tài khoản chưa được kích hoạt — nhập key bằng lệnh /active <key> để mở khóa.")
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
	_ = s.clearFlowState(ctx, chatID)
	if err := s.unlinkTelegramID(ctx, telegramID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return client.SendMessage(ctx, chatID, "Bạn chưa đăng nhập tài khoản nào. Gõ /login để bắt đầu.")
		}
		return err
	}
	return client.SendMessage(ctx, chatID, "Đã đăng xuất. Gõ /login để đăng nhập lại.")
}

// requireLinked trả về userID của tài khoản đang gắn với telegramID.
// Chưa liên kết thì báo cho user và trả ok=false (không phải lỗi hệ thống).
func (s *service) requireLinked(ctx context.Context, client BotClient, chatID, telegramID int64) (uuid.UUID, bool, error) {
	acct, err := s.repo.GetByTelegramID(ctx, telegramID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			_ = client.SendMessage(ctx, chatID, "Bạn chưa đăng nhập tài khoản nào. Gõ /login hoặc /sign-up để bắt đầu.")
			return uuid.Nil, false, nil
		}
		return uuid.Nil, false, err
	}
	return acct.UserID, true, nil
}

// requireActiveLinked như requireLinked, cộng thêm gate active key:
// user chưa kích hoạt thì chặn request và nhắn tin yêu cầu cung cấp key trước.
func (s *service) requireActiveLinked(ctx context.Context, client BotClient, chatID, telegramID int64) (uuid.UUID, bool, error) {
	userID, ok, err := s.requireLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return userID, ok, err
	}
	if s.users == nil {
		return userID, true, nil
	}
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, user.ErrUserNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
			_ = client.SendMessage(ctx, chatID, "Tài khoản không còn tồn tại. Gõ /logout rồi /login lại.")
			return uuid.Nil, false, nil
		}
		return uuid.Nil, false, err
	}
	if !u.IsActive {
		_ = client.SendMessage(ctx, chatID, "Tài khoản của bạn chưa được kích hoạt. Vui lòng nhập key bằng lệnh /active <key> trước khi sử dụng.")
		return uuid.Nil, false, nil
	}
	return userID, true, nil
}

// activateWithKey (/active <key>): kích hoạt tài khoản đã liên kết bằng key
// được cấp. Key chỉ dùng được một lần, kể cả user đó đã bị xóa.
func (s *service) activateWithKey(ctx context.Context, client BotClient, chatID, telegramID int64, args []string) error {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return client.SendMessage(ctx, chatID, "Dùng: /active <key>. Nhập key kích hoạt được cấp để mở khóa tài khoản.")
	}
	if s.activations == nil {
		return client.SendMessage(ctx, chatID, "Tính năng kích hoạt chưa khả dụng, thử lại sau.")
	}
	acct, err := s.repo.GetByTelegramID(ctx, telegramID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return client.SendMessage(ctx, chatID, "Bạn chưa đăng nhập tài khoản nào. Gõ /login hoặc /sign-up để bắt đầu.")
		}
		return err
	}
	u, err := s.users.GetByID(ctx, acct.UserID)
	if err == nil && u.IsActive {
		return client.SendMessage(ctx, chatID, "Tài khoản của bạn đã được kích hoạt. Gõ /tools để xem các lệnh.")
	}
	if err := s.activations.Activate(ctx, acct.UserID, args[0]); err != nil {
		switch {
		case errors.Is(err, activation.ErrInvalidKey):
			return client.SendMessage(ctx, chatID, "Key không đúng, kiểm tra lại và thử lại với /active <key>.")
		case errors.Is(err, activation.ErrKeyAlreadyUsed):
			return client.SendMessage(ctx, chatID, "Key này đã được sử dụng, mỗi key chỉ dùng được một lần.")
		case errors.Is(err, activation.ErrAlreadyActive):
			return client.SendMessage(ctx, chatID, "Tài khoản của bạn đã được kích hoạt. Gõ /tools để xem các lệnh.")
		case errors.Is(err, user.ErrUserNotFound):
			return client.SendMessage(ctx, chatID, "Tài khoản không còn tồn tại. Gõ /logout rồi /login lại.")
		default:
			return err
		}
	}
	return client.SendMessage(ctx, chatID, "Kích hoạt thành công! Gõ /tools để xem các lệnh khả dụng.")
}

// alreadyLinked dùng cho các lệnh tạo tài khoản (/login, /sign-up): nếu
// telegram đã gắn user thì báo đã đăng nhập, caller return luôn khi ok=true.
func (s *service) alreadyLinked(ctx context.Context, client BotClient, chatID, telegramID int64) (bool, error) {
	if telegramID == 0 {
		return false, nil
	}
	acct, err := s.repo.GetByTelegramID(ctx, telegramID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	name := acct.Username
	if name == "" {
		name = "hiện tại"
	}
	_ = client.SendMessage(ctx, chatID, "Bạn đã đăng nhập ("+name+"). Muốn đổi tài khoản, /logout trước.")
	return true, nil
}

// startSignup (turn 1 của /sign-up): hỏi tên hiển thị.
func (s *service) startSignup(ctx context.Context, client BotClient, chatID, telegramID int64) error {
	if done, err := s.alreadyLinked(ctx, client, chatID, telegramID); err != nil || done {
		return err
	}
	if err := s.setFlowState(ctx, chatID, flowState{Flow: "signup", Step: "name"}); err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, "Tạo tài khoản mới — vui lòng nhập tên hiển thị:")
}

// handleSignupStep xử lý turn 2 (name) → turn 3 (email) → turn 4 (password).
func (s *service) handleSignupStep(ctx context.Context, client BotClient, chatID, telegramID int64, username, text string, st flowState) error {
	switch st.Step {
	case "name":
		name := strings.TrimSpace(text)
		if name == "" {
			return client.SendMessage(ctx, chatID, "Tên không được để trống, vui lòng nhập lại:")
		}
		if err := s.setFlowState(ctx, chatID, flowState{Flow: "signup", Step: "email", Name: name}); err != nil {
			return err
		}
		return client.SendMessage(ctx, chatID, "Vui lòng nhập email đăng ký:")
	case "email":
		email := strings.TrimSpace(text)
		if !validEmail(email) {
			return client.SendMessage(ctx, chatID, "Email chưa đúng định dạng, vui lòng nhập lại:")
		}
		if err := s.setFlowState(ctx, chatID, flowState{Flow: "signup", Step: "password", Name: st.Name, Email: email}); err != nil {
			return err
		}
		return client.SendMessage(ctx, chatID, "Vui lòng nhập password (ít nhất 8 ký tự):")
	case "password":
		if len(text) < minPasswordLength {
			return client.SendMessage(ctx, chatID, "Password phải ít nhất 8 ký tự, vui lòng nhập lại:")
		}
		_ = s.clearFlowState(ctx, chatID)
		return s.finishSignup(ctx, client, chatID, telegramID, username, st.Name, st.Email, text)
	default:
		_ = s.clearFlowState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Phiên đăng ký đã hết hạn, gõ /sign-up để bắt đầu lại.")
	}
}

// finishSignup (turn 4 của /sign-up): tạo user qua auth service rồi gắn
// telegramID vào user mới.
func (s *service) finishSignup(ctx context.Context, client BotClient, chatID, telegramID int64, username, name, email, password string) error {
	if telegramID == 0 {
		return client.SendMessage(ctx, chatID, "Không xác định được tài khoản Telegram của bạn, thử lại sau.")
	}
	resp, err := s.auth.Register(ctx, auth.RegisterRequest{Name: name, Email: email, Password: password})
	if err != nil {
		if errors.Is(err, user.ErrUserAlreadyExists) {
			return client.SendMessage(ctx, chatID, "Đăng ký thất bại: email đã được dùng. Gõ /login nếu đó là tài khoản của bạn.")
		}
		s.log.Error("telegram signup failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đăng ký thất bại: lỗi hệ thống, thử lại sau.")
	}
	if err := s.upsertLink(ctx, resp.ID, telegramID, username); err != nil {
		if errors.Is(err, errLinkRace) {
			return client.SendMessage(ctx, chatID, "Tài khoản này vừa được liên kết ở nơi khác, thử lại.")
		}
		return err
	}
	return client.SendMessage(ctx, chatID, "Đăng ký thành công! Nhập key bằng lệnh /active <key> để kích hoạt tài khoản rồi mới dùng các tính năng.")
}

// changeUsername (/change-username [tên mới]): có kèm tên thì đổi ngay,
// không thì hỏi và chờ một turn.
func (s *service) changeUsername(ctx context.Context, client BotClient, chatID, telegramID int64, args []string) error {
	if _, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID); err != nil || !ok {
		return err
	}
	if name := strings.TrimSpace(strings.Join(args, " ")); name != "" {
		return s.finishChangeUsername(ctx, client, chatID, telegramID, name)
	}
	if err := s.setFlowState(ctx, chatID, flowState{Flow: "change-username", Step: "value"}); err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, "Vui lòng nhập tên hiển thị mới:")
}

func (s *service) finishChangeUsername(ctx context.Context, client BotClient, chatID, telegramID int64, name string) error {
	_ = s.clearFlowState(ctx, chatID)
	name = strings.TrimSpace(name)
	if name == "" {
		return client.SendMessage(ctx, chatID, "Tên không được để trống. Gõ /change-username [tên mới] để thử lại.")
	}
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	updated, err := s.users.Update(ctx, userID, user.UpdateUserRequest{Name: name})
	if err != nil {
		if errors.Is(err, user.ErrUserNotFound) {
			return client.SendMessage(ctx, chatID, "Tài khoản không còn tồn tại. Gõ /logout rồi /login lại.")
		}
		s.log.Error("telegram change username failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đổi tên thất bại: lỗi hệ thống, thử lại sau.")
	}
	return client.SendMessage(ctx, chatID, "Đã đổi tên thành "+updated.Name+".")
}

// changeEmail (/change-email [email mới]): tương tự change-username, có
// kiểm tra định dạng email và trùng email.
func (s *service) changeEmail(ctx context.Context, client BotClient, chatID, telegramID int64, args []string) error {
	if _, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID); err != nil || !ok {
		return err
	}
	if email := strings.TrimSpace(strings.Join(args, " ")); email != "" {
		return s.finishChangeEmail(ctx, client, chatID, telegramID, email)
	}
	if err := s.setFlowState(ctx, chatID, flowState{Flow: "change-email", Step: "value"}); err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, "Vui lòng nhập email mới:")
}

func (s *service) finishChangeEmail(ctx context.Context, client BotClient, chatID, telegramID int64, email string) error {
	_ = s.clearFlowState(ctx, chatID)
	email = strings.TrimSpace(email)
	if !validEmail(email) {
		return client.SendMessage(ctx, chatID, "Email chưa đúng định dạng. Gõ /change-email [email mới] để thử lại.")
	}
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	updated, err := s.users.Update(ctx, userID, user.UpdateUserRequest{Email: email})
	if err != nil {
		if errors.Is(err, user.ErrUserAlreadyExists) {
			return client.SendMessage(ctx, chatID, "Đổi email thất bại: email đã được dùng.")
		}
		if errors.Is(err, user.ErrUserNotFound) {
			return client.SendMessage(ctx, chatID, "Tài khoản không còn tồn tại. Gõ /logout rồi /login lại.")
		}
		s.log.Error("telegram change email failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đổi email thất bại: lỗi hệ thống, thử lại sau.")
	}
	return client.SendMessage(ctx, chatID, "Đã đổi email thành "+updated.Email+". Dùng email mới cho lần /login sau.")
}

// startChangePassword (turn 1 của /change-password): yêu cầu đã liên kết,
// hỏi mật khẩu hiện tại để xác thực.
func (s *service) startChangePassword(ctx context.Context, client BotClient, chatID, telegramID int64) error {
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	me, err := s.users.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, user.ErrUserNotFound) {
			return client.SendMessage(ctx, chatID, "Tài khoản không còn tồn tại. Gõ /logout rồi /login lại.")
		}
		return err
	}
	if err := s.setFlowState(ctx, chatID, flowState{Flow: "change-password", Step: "current", Username: me.Email}); err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, "Vui lòng nhập mật khẩu hiện tại:")
}

// handleChangePasswordStep xử lý turn 2 (mật khẩu hiện tại) và turn 3
// (mật khẩu mới) của /change-password.
func (s *service) handleChangePasswordStep(ctx context.Context, client BotClient, chatID, telegramID int64, text string, st flowState) error {
	switch st.Step {
	case "current":
		if strings.TrimSpace(text) == "" {
			return client.SendMessage(ctx, chatID, "Mật khẩu không được để trống, vui lòng nhập lại:")
		}
		if _, err := s.auth.Login(ctx, auth.LoginRequest{Email: st.Username, Password: text}); err != nil {
			_ = s.clearFlowState(ctx, chatID)
			return client.SendMessage(ctx, chatID, "Mật khẩu hiện tại chưa đúng. Gõ /change-password để thử lại.")
		}
		if err := s.setFlowState(ctx, chatID, flowState{Flow: "change-password", Step: "new", Username: st.Username}); err != nil {
			return err
		}
		return client.SendMessage(ctx, chatID, "Vui lòng nhập mật khẩu mới (ít nhất 8 ký tự):")
	case "new":
		if len(text) < minPasswordLength {
			return client.SendMessage(ctx, chatID, "Mật khẩu mới phải ít nhất 8 ký tự, vui lòng nhập lại:")
		}
		_ = s.clearFlowState(ctx, chatID)
		return s.finishChangePassword(ctx, client, chatID, telegramID, text)
	default:
		_ = s.clearFlowState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Phiên đổi mật khẩu đã hết hạn, gõ /change-password để bắt đầu lại.")
	}
}

func (s *service) finishChangePassword(ctx context.Context, client BotClient, chatID, telegramID int64, newPassword string) error {
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	if _, err := s.users.Update(ctx, userID, user.UpdateUserRequest{Password: newPassword}); err != nil {
		if errors.Is(err, user.ErrUserNotFound) {
			return client.SendMessage(ctx, chatID, "Tài khoản không còn tồn tại. Gõ /logout rồi /login lại.")
		}
		s.log.Error("telegram change password failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đổi mật khẩu thất bại: lỗi hệ thống, thử lại sau.")
	}
	return client.SendMessage(ctx, chatID, "Đã đổi mật khẩu thành công! Dùng mật khẩu mới cho lần /login sau.")
}

func validEmail(email string) bool {
	_, err := mail.ParseAddress(strings.TrimSpace(email))
	return err == nil
}
