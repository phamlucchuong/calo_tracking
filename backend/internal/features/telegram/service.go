package telegram

// Telegram cho calo-tracking: liên kết tài khoản (link-code qua Redis +
// webhook) và ghi nhận nhanh /can, /an, /daily-report qua body/nutrition service.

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
	"chuongpl/calo-tracking/internal/features/profile"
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

// commandDef là một lệnh bot: tên (sau dấu /) + mô tả hiện trong /help.
type commandDef struct {
	name string
	desc string
}

// commands là danh sách lệnh duy nhất của bot. handleCommand dispatch theo
// bảng này; /help liệt kê toàn bộ.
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
	{name: "daily-report", desc: "/daily-report — báo cáo đầy đủ calo/nước/bữa ăn/cân trong ngày"},
	{name: "readme", desc: "/readme — giới thiệu app và hướng dẫn sử dụng"},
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
	profiles    profile.Service
	env         string
	assistant   Assistant // nil = tắt hỏi-đáp AI, text lạ giữ behavior cũ
	identities  identity.Repository
	log         *slog.Logger
}

func NewService(repo Repository, cache cache.Cache, authSvc auth.Service, userSvc user.Service, activations activation.Service, bodySvc body.Service, nutritionSvc nutrition.Service, profileSvc profile.Service, env string, assistant Assistant, identities identity.Repository, log *slog.Logger) Service {
	return &service{
		repo:        repo,
		cache:       cache,
		auth:        authSvc,
		users:       userSvc,
		activations: activations,
		body:        bodySvc,
		meals:       nutritionSvc,
		profiles:    profileSvc,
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

	// Pre-gate: tin nhắn khớp command hệ thống → nhánh command (hủy flow dở).
	if isKnownCommand(text) {
		_ = s.clearFlowState(ctx, chatID)
		return s.runAndReport(ctx, client, chatID, func() error {
			return s.handleCommand(ctx, client, chatID, telegramID, username, text)
		})
	}
	// Flow nhiều-turn đang dở dang (login/signup/...) được ưu tiên trước agent.
	if st, ok, err := s.getFlowState(ctx, chatID); err != nil {
		return s.reportError(ctx, client, chatID, err)
	} else if ok {
		return s.runAndReport(ctx, client, chatID, func() error {
			return s.handleFlowStep(ctx, client, chatID, telegramID, username, text, st)
		})
	}
	// Fall back: không khớp command nào → nhánh agent đọc hiểu + chọn tool.
	return s.runAndReport(ctx, client, chatID, func() error {
		return s.handleAgentMessage(ctx, client, chatID, telegramID, username, text)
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
	msg := "Đéo hiểu sao lỗi rồi, thử lại sau."
	if s.isDevEnv() {
		msg = "Lỗi rồi (dev): " + err.Error()
	}
	if sendErr := client.SendMessage(ctx, chatID, msg); sendErr != nil {
		return sendErr
	}
	return nil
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
		return client.SendMessage(ctx, chatID, "Chào thằng em! Bố m là trợ lý Calo Tracking đây.\nMuốn liên kết tài khoản thì lấy mã trong app (mục Telegram) rồi gửi:\n/link <mã>\n\nGõ /help xem bố m làm được gì. Đừng có hỏi vớ vẩn.")
	case "link":
		if len(args) == 0 {
			return client.SendMessage(ctx, chatID, "Dùng: /link <mã>. Lấy mã liên kết trong app (mục Telegram, hiệu lực 10 phút). Đừng có hỏi bố m mã ở đâu, mày cút.")
		}
		return s.linkWithCode(ctx, client, chatID, telegramID, username, args[0])
	case "unlink":
		if err := s.unlinkTelegramID(ctx, telegramID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return client.SendMessage(ctx, chatID, "Telegram này chưa liên kết với ai. Đéo có gì để hủy, mày cút.")
			}
			return err
		}
		return client.SendMessage(ctx, chatID, "Đã hủy liên kết. Muốn liên kết lại thì /link <mã>, đừng có làm bố m mất thời gian.")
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
	case "daily-report":
		return s.dailyReport(ctx, client, chatID, telegramID)
	case "readme":
		return client.SendMessage(ctx, chatID, readmeText)
	case "help":
		return client.SendMessage(ctx, chatID, helpText)
	default:
		return client.SendMessage(ctx, chatID, "Lệnh này bố m đéo hỗ trợ. Gõ /help xem tao làm được gì, mày cút.")
	}
}

func (s *service) linkWithCode(ctx context.Context, client BotClient, chatID, telegramID int64, username, code string) error {
	if telegramID == 0 {
		return client.SendMessage(ctx, chatID, "Đéo xác định được Telegram của mày, thử lại sau. Mày cút.")
	}
	code = strings.TrimSpace(code)
	rawUserID, err := s.cache.Get(ctx, linkKey(code))
	if err != nil {
		if errors.Is(err, cache.ErrCacheMiss) {
			return client.SendMessage(ctx, chatID, "Mã đéo đúng hoặc hết hạn (10 phút). Lấy mã mới trong app rồi /link lại, nhóc ác.")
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
			return client.SendMessage(ctx, chatID, "Tài khoản này vừa bị liên kết ở nơi khác, thử lại đi. Đừng có giành.")
		}
		return err
	}

	if u, err := s.users.GetByID(ctx, userID); err == nil && !u.IsActive {
		return client.SendMessage(ctx, chatID, "Liên kết thành công! Tài khoản chưa active — nhập /active <key> để mở khóa, không thì bố m đéo cho dùng.")
	}

	return client.SendMessage(ctx, chatID, "Liên kết thành công! Gõ /help xem bố m làm được gì, mày cút.")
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

const helpText = `Lệnh tao hỗ trợ (gõ đúng vào):
/start — bắt đầu, hướng dẫn liên kết tài khoản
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
/daily-report — báo cáo đầy đủ calo/nước/bữa ăn/cân trong ngày
/readme — giới thiệu app và hướng dẫn sử dụng
/help — xem trợ giúp

Đấy, muốn gì thì gõ lệnh hoặc nhắn tự nhiên, tao hiểu.`

// readmeText chỉ mô tả nghiệp vụ cho người dùng, không nhắc gì về cách
// bot xử lý bên trong.
const readmeText = `Calo Tracking — tao là bạn thân chuyên theo dõi calo của mày.

Tao giúp ghi món ăn theo bữa, tổng calo mỗi ngày, theo dõi cân nặng với số đo cơ thể, rồi chỉnh ăn uống cho khỏi mập.

Cách dùng:
1. Bắt đầu với /start. Liên kết tài khoản bằng /login (đã có tài khoản), /sign-up (tạo mới), hoặc /link <mã> (lấy mã trong app).
2. Kích hoạt bằng /active <key>. Chưa active thì tao đéo cho dùng tính năng gì.
3. Nhắn câu hỏi tự do về món ăn, calo, bữa ăn, cân nặng, dinh dưỡng, sau khi đăng nhập + active.
4. Ghi nhanh: /can <kg> log cân, /an <tên món> [số lượng] log bữa, /daily-report xem báo cáo đầy đủ trong ngày.
5. Đổi thông tin: /change-username, /change-email, /change-password.
6. Muốn té: /logout.
7. Xem lệnh: /help.

Lưu ý: chat 1-1 với tao, đừng chia sẻ mật khẩu cho ai. Phiên nhập liệu vài phút là hết, hết thì gõ lại lệnh từ đầu.`

// flowState là trạng thái nhiều-turn của các tool tương tác, lưu trong
// Redis theo chat. Flow/Step xác định handler tiếp theo; Turn là bước hiện
// tại (1-based), Fails là số lần nhập sai liên tiếp của bước đó.
type flowState struct {
	Flow      string   `json:"flow"` // "login" | "signup" | "change-username" | "change-email" | "change-password" | "update-profile"
	Step      string   `json:"step"`
	Turn      int      `json:"turn,omitempty"`
	Fails     int      `json:"fails,omitempty"`
	Username  string   `json:"username,omitempty"`  // login: email; change-password: email hiện tại
	Name      string   `json:"name,omitempty"`      // signup: tên
	Email     string   `json:"email,omitempty"`     // signup: email
	Sex       string   `json:"sex,omitempty"`       // update-profile
	Birthdate string   `json:"birthdate,omitempty"` // update-profile
	WeightKg  *float64 `json:"weight_kg,omitempty"` // update-profile
	HeightCm  *float64 `json:"height_cm,omitempty"` // update-profile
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
// đang dở dang của chat. Ý định thoát (keyword) được chặn trước khi dispatch.
func (s *service) handleFlowStep(ctx context.Context, client BotClient, chatID, telegramID int64, username, text string, st flowState) error {
	if flowExitKeyword(text) {
		return s.abortFlow(ctx, client, chatID)
	}
	switch st.Flow {
	case "login":
		return s.handleLoginStep(ctx, client, chatID, telegramID, username, text, st)
	case "signup":
		return s.handleSignupStep(ctx, client, chatID, telegramID, username, text, st)
	case "change-username":
		return s.finishChangeUsername(ctx, client, chatID, telegramID, text, st)
	case "change-email":
		return s.finishChangeEmail(ctx, client, chatID, telegramID, text, st)
	case "change-password":
		return s.handleChangePasswordStep(ctx, client, chatID, telegramID, text, st)
	case "update-profile":
		return s.handleProfileStep(ctx, client, chatID, telegramID, text, st)
	default:
		_ = s.clearFlowState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Phiên làm việc hết hạn rồi. Gõ /help rồi làm lại từ đầu, mày cút.")
	}
}

// startLogin (turn 1 của /login): nếu chat đã gắn tài khoản thì báo đã đăng
// nhập, ngược lại mở trạng thái chờ username và hỏi turn 2.
func (s *service) startLogin(ctx context.Context, client BotClient, chatID, telegramID int64) error {
	if done, err := s.alreadyLinked(ctx, client, chatID, telegramID); err != nil || done {
		return err
	}
	st := flowState{Flow: "login", Step: "username", Turn: 1}
	return s.advanceFlow(ctx, client, chatID, st, loginPrompt(st))
}

// handleLoginStep xử lý turn 1 (username) và turn 2 (password) của /login.
// Nhập sai/trống thì retry tối đa flowMaxAttempts; auth lỗi hệ thống thì abort.
func (s *service) handleLoginStep(ctx context.Context, client BotClient, chatID, telegramID int64, username, text string, st flowState) error {
	prompt := loginPrompt(st)
	switch st.Step {
	case "username":
		name := strings.TrimSpace(text)
		if name == "" {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		st.Username = name
		st.Step, st.Turn = "password", 2
		return s.advanceFlow(ctx, client, chatID, st, loginPrompt(st))
	case "password":
		if strings.TrimSpace(text) == "" {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		_ = s.clearFlowState(ctx, chatID)
		return s.finishLogin(ctx, client, chatID, telegramID, username, st.Username, text)
	default:
		_ = s.clearFlowState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Phiên đăng nhập hết hạn rồi. Gõ /login làm lại từ đầu, con vợ.")
	}
}

// finishLogin (turn 3 của /login): xác thực qua auth service rồi gắn
// telegramID vào user, trả kết quả thành công / thất bại kèm lỗi.
func (s *service) finishLogin(ctx context.Context, client BotClient, chatID, telegramID int64, username, loginName, password string) error {
	if telegramID == 0 {
		return client.SendMessage(ctx, chatID, "Đéo xác định được Telegram của mày, thử lại sau. Mày cút.")
	}
	resp, err := s.auth.Login(ctx, auth.LoginRequest{Email: loginName, Password: password})
	if err != nil {
		if isInvalidCredentials(err) {
			return client.SendMessage(ctx, chatID, "Đăng nhập thất bại: sai username hoặc password. Nhập lại đi, đừng có mò, mày cút.")
		}
		s.log.Error("telegram login failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đăng nhập thất bại: lỗi hệ thống, thử lại sau. Đéo phải tại mày, đừng có khóc.")
	}
	// Access token vừa được auth service mint trong cùng tiến trình nên
	// chỉ cần đọc sub (userID), không cần verify chữ ký ở đây.
	var claims auth.CustomClaims
	if _, _, err := new(jwt.Parser).ParseUnverified(resp.AccessToken, &claims); err != nil {
		s.log.Error("telegram login bad token", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đăng nhập thất bại: lỗi hệ thống, thử lại sau. Đéo phải tại mày, đừng có khóc.")
	}
	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		s.log.Error("telegram login bad user id", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đăng nhập thất bại: lỗi hệ thống, thử lại sau. Đéo phải tại mày, đừng có khóc.")
	}
	if err := s.upsertLink(ctx, userID, telegramID, username); err != nil {
		if errors.Is(err, errLinkRace) {
			return client.SendMessage(ctx, chatID, "Tài khoản này vừa bị liên kết ở nơi khác, thử lại đi. Đừng có giành.")
		}
		return err
	}
	if u, err := s.users.GetByID(ctx, userID); err == nil && !u.IsActive {
		return client.SendMessage(ctx, chatID, "Đăng nhập thành công! Tài khoản chưa active — nhập /active <key> để mở khóa, không thì bố m đéo cho dùng.")
	}
	return client.SendMessage(ctx, chatID, "Đăng nhập thành công! Telegram này đã gắn tài khoản. Gõ /help xem bố m làm được gì, thằng em.")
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
			return client.SendMessage(ctx, chatID, "Mày chưa đăng nhập tài khoản nào. Gõ /login để bắt đầu, mày cút.")
		}
		return err
	}
	return client.SendMessage(ctx, chatID, "Đã đăng xuất. Gõ /login nếu muốn quay lại, đừng có lén lút.")
}

// requireLinked trả về userID của tài khoản đang gắn với telegramID.
// Chưa liên kết thì báo cho user và trả ok=false (không phải lỗi hệ thống).
func (s *service) requireLinked(ctx context.Context, client BotClient, chatID, telegramID int64) (uuid.UUID, bool, error) {
	acct, err := s.repo.GetByTelegramID(ctx, telegramID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			_ = client.SendMessage(ctx, chatID, "Mày chưa đăng nhập tài khoản nào. Gõ /login hoặc /sign-up để bắt đầu, mày cút.")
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
			_ = client.SendMessage(ctx, chatID, "Tài khoản của mày bay màu rồi. Gõ /logout rồi /login lại, nhóc ác.")
			return uuid.Nil, false, nil
		}
		return uuid.Nil, false, err
	}
	if !u.IsActive {
		_ = client.SendMessage(ctx, chatID, "Tài khoản của mày chưa kích hoạt. Nhập key bằng /active <key> đi, chưa active thì bố m đéo làm gì được.")
		return uuid.Nil, false, nil
	}
	return userID, true, nil
}

// activateWithKey (/active <key>): kích hoạt tài khoản đã liên kết bằng key
// được cấp. Key chỉ dùng được một lần, kể cả user đó đã bị xóa.
func (s *service) activateWithKey(ctx context.Context, client BotClient, chatID, telegramID int64, args []string) error {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return client.SendMessage(ctx, chatID, "Dùng: /active <key>. Nhập key kích hoạt được cấp đi, đừng có hỏi vớ vẩn, mày cút.")
	}
	if s.activations == nil {
		return client.SendMessage(ctx, chatID, "Tính năng kích hoạt đéo khả dụng, thử lại sau. Đéo phải tại mày.")
	}
	acct, err := s.repo.GetByTelegramID(ctx, telegramID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return client.SendMessage(ctx, chatID, "Mày chưa đăng nhập tài khoản nào. Gõ /login hoặc /sign-up để bắt đầu, mày cút.")
		}
		return err
	}
	u, err := s.users.GetByID(ctx, acct.UserID)
	if err == nil && u.IsActive {
		return client.SendMessage(ctx, chatID, "Tài khoản mày active rồi. Gõ /help xem bố m làm được gì, con vợ.")
	}
	if err := s.activations.Activate(ctx, acct.UserID, args[0]); err != nil {
		switch {
		case errors.Is(err, activation.ErrInvalidKey):
			return client.SendMessage(ctx, chatID, "Key đéo đúng, kiểm tra lại rồi /active <key>, mày cút.")
		case errors.Is(err, activation.ErrKeyAlreadyUsed):
			return client.SendMessage(ctx, chatID, "Key này xài rồi, mỗi key một lần thôi, đừng có gian.")
		case errors.Is(err, activation.ErrAlreadyActive):
			return client.SendMessage(ctx, chatID, "Tài khoản mày active rồi. Gõ /help xem bố m làm được gì, con vợ.")
		case errors.Is(err, user.ErrUserNotFound):
			return client.SendMessage(ctx, chatID, "Tài khoản của mày bay màu rồi. Gõ /logout rồi /login lại, nhóc ác.")
		default:
			return err
		}
	}
	return client.SendMessage(ctx, chatID, "Kích hoạt thành công! Gõ /help xem bố m làm được gì.")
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
	_ = client.SendMessage(ctx, chatID, "Mày đã đăng nhập rồi ("+name+"). Muốn đổi tài khoản thì /logout trước, đừng có tham, thằng em.")
	return true, nil
}

// startSignup (turn 1 của /sign-up): hỏi tên hiển thị.
func (s *service) startSignup(ctx context.Context, client BotClient, chatID, telegramID int64) error {
	if done, err := s.alreadyLinked(ctx, client, chatID, telegramID); err != nil || done {
		return err
	}
	return s.startSignupAt(ctx, client, chatID, flowState{Flow: "signup"})
}

// startSignupAt mở flow signup tại field đầu tiên còn thiếu, giữ dữ liệu đã có.
func (s *service) startSignupAt(ctx context.Context, client BotClient, chatID int64, st flowState) error {
	st.Flow = "signup"
	if st.Step == "" {
		switch {
		case st.Name == "":
			st.Step, st.Turn = "name", 1
		case !validEmail(st.Email):
			st.Step, st.Turn = "email", 2
		default:
			st.Step, st.Turn = "password", 3
		}
	}
	return s.advanceFlow(ctx, client, chatID, st, signupPrompt(st))
}

// handleSignupStep xử lý turn 1 (name) → turn 2 (email) → turn 3 (password).
// Validate sai thì retry tối đa flowMaxAttempts; lỗi register là lỗi server
// nên abort ngay (thông báo riêng cho email trùng).
func (s *service) handleSignupStep(ctx context.Context, client BotClient, chatID, telegramID int64, username, text string, st flowState) error {
	prompt := signupPrompt(st)
	switch st.Step {
	case "name":
		name := strings.TrimSpace(text)
		if name == "" {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		st.Name = name
		st.Step, st.Turn = "email", 2
		return s.advanceFlow(ctx, client, chatID, st, signupPrompt(st))
	case "email":
		email := strings.TrimSpace(text)
		if !validEmail(email) {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		st.Email = email
		st.Step, st.Turn = "password", 3
		return s.advanceFlow(ctx, client, chatID, st, signupPrompt(st))
	case "password":
		if len(text) < minPasswordLength {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		_ = s.clearFlowState(ctx, chatID)
		return s.finishSignup(ctx, client, chatID, telegramID, username, st.Name, st.Email, text)
	default:
		_ = s.clearFlowState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Phiên đăng ký hết hạn rồi. Gõ /sign-up làm lại từ đầu, mày cút.")
	}
}

// finishSignup (turn 4 của /sign-up): tạo user qua auth service rồi gắn
// telegramID vào user mới.
func (s *service) finishSignup(ctx context.Context, client BotClient, chatID, telegramID int64, username, name, email, password string) error {
	if telegramID == 0 {
		return client.SendMessage(ctx, chatID, "Đéo xác định được Telegram của mày, thử lại sau. Mày cút.")
	}
	resp, err := s.auth.Register(ctx, auth.RegisterRequest{Name: name, Email: email, Password: password})
	if err != nil {
		if errors.Is(err, user.ErrUserAlreadyExists) {
			return client.SendMessage(ctx, chatID, "Đăng ký thất bại: email đã được dùng. Gõ /login nếu là tài khoản của mày, đừng có tạo trùng.")
		}
		s.log.Error("telegram signup failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đăng ký thất bại: lỗi hệ thống, thử lại sau. Đéo phải tại mày, đừng có khóc.")
	}
	if err := s.upsertLink(ctx, resp.ID, telegramID, username); err != nil {
		if errors.Is(err, errLinkRace) {
			return client.SendMessage(ctx, chatID, "Tài khoản này vừa bị liên kết ở nơi khác, thử lại đi. Đừng có giành.")
		}
		return err
	}
	return client.SendMessage(ctx, chatID, "Đăng ký thành công! Nhập /active <key> để kích hoạt rồi mới dùng được, chưa active thì bố m đéo cho gì hết.")
}

// changeUsername (/change-username [tên mới]): có kèm tên thì đổi ngay,
// không thì mở flow một turn (có retry/exit như các flow khác).
func (s *service) changeUsername(ctx context.Context, client BotClient, chatID, telegramID int64, args []string) error {
	if _, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID); err != nil || !ok {
		return err
	}
	if name := strings.TrimSpace(strings.Join(args, " ")); name != "" {
		return s.applyChangeUsername(ctx, client, chatID, telegramID, name)
	}
	st := flowState{Flow: "change-username", Step: "value", Turn: 1}
	return s.advanceFlow(ctx, client, chatID, st, changeUsernamePrompt(st))
}

// finishChangeUsername là turn nhập tên của flow đổi tên.
func (s *service) finishChangeUsername(ctx context.Context, client BotClient, chatID, telegramID int64, name string, st flowState) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return s.invalidTurn(ctx, client, chatID, telegramID, st, changeUsernamePrompt(st), name)
	}
	_ = s.clearFlowState(ctx, chatID)
	return s.applyChangeUsername(ctx, client, chatID, telegramID, name)
}

func (s *service) applyChangeUsername(ctx context.Context, client BotClient, chatID, telegramID int64, name string) error {
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	updated, err := s.users.Update(ctx, userID, user.UpdateUserRequest{Name: name})
	if err != nil {
		if errors.Is(err, user.ErrUserNotFound) {
			return client.SendMessage(ctx, chatID, "Tài khoản của mày bay màu rồi. Gõ /logout rồi /login lại, nhóc ác.")
		}
		s.log.Error("telegram change username failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đổi tên thất bại: lỗi hệ thống, thử lại sau. Đéo phải tại mày, thằng lỏi.")
	}
	return client.SendMessage(ctx, chatID, "Đã đổi tên thành "+updated.Name+". Đừng có đổi linh tinh nữa, nhóc ác.")
}

// changeEmail (/change-email [email mới]): tương tự change-username, có
// kiểm tra định dạng email và trùng email.
func (s *service) changeEmail(ctx context.Context, client BotClient, chatID, telegramID int64, args []string) error {
	if _, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID); err != nil || !ok {
		return err
	}
	if email := strings.TrimSpace(strings.Join(args, " ")); email != "" {
		return s.applyChangeEmail(ctx, client, chatID, telegramID, email)
	}
	st := flowState{Flow: "change-email", Step: "value", Turn: 1}
	return s.advanceFlow(ctx, client, chatID, st, changeEmailPrompt(st))
}

// finishChangeEmail là turn nhập email của flow đổi email.
func (s *service) finishChangeEmail(ctx context.Context, client BotClient, chatID, telegramID int64, email string, st flowState) error {
	email = strings.TrimSpace(email)
	if !validEmail(email) {
		return s.invalidTurn(ctx, client, chatID, telegramID, st, changeEmailPrompt(st), email)
	}
	_ = s.clearFlowState(ctx, chatID)
	return s.applyChangeEmail(ctx, client, chatID, telegramID, email)
}

func (s *service) applyChangeEmail(ctx context.Context, client BotClient, chatID, telegramID int64, email string) error {
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	updated, err := s.users.Update(ctx, userID, user.UpdateUserRequest{Email: email})
	if err != nil {
		if errors.Is(err, user.ErrUserAlreadyExists) {
			return client.SendMessage(ctx, chatID, "Đổi email thất bại: email đã được dùng. Kiếm cái khác đi, mày cút.")
		}
		if errors.Is(err, user.ErrUserNotFound) {
			return client.SendMessage(ctx, chatID, "Tài khoản của mày bay màu rồi. Gõ /logout rồi /login lại, nhóc ác.")
		}
		s.log.Error("telegram change email failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đổi email thất bại: lỗi hệ thống, thử lại sau. Đéo phải tại mày, con vợ.")
	}
	return client.SendMessage(ctx, chatID, "Đã đổi email thành "+updated.Email+". Lần sau /login nhớ dùng email mới, đừng có quên.")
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
			return client.SendMessage(ctx, chatID, "Tài khoản của mày bay màu rồi. Gõ /logout rồi /login lại, nhóc ác.")
		}
		return err
	}
	st := flowState{Flow: "change-password", Step: "current", Turn: 1, Username: me.Email}
	return s.advanceFlow(ctx, client, chatID, st, changePasswordPrompt(st))
}

// handleChangePasswordStep xử lý turn 1 (mật khẩu hiện tại) và turn 2
// (mật khẩu mới). Sai mật khẩu hiện tại là lỗi validate nên được retry.
func (s *service) handleChangePasswordStep(ctx context.Context, client BotClient, chatID, telegramID int64, text string, st flowState) error {
	prompt := changePasswordPrompt(st)
	switch st.Step {
	case "current":
		if strings.TrimSpace(text) == "" {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		if _, err := s.auth.Login(ctx, auth.LoginRequest{Email: st.Username, Password: text}); err != nil {
			if isInvalidCredentials(err) {
				return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
			}
			_ = s.clearFlowState(ctx, chatID)
			s.log.Error("telegram change password verify failed", slog.String("error", err.Error()))
			return client.SendMessage(ctx, chatID, "Đéo kiểm tra được mật khẩu hiện tại: lỗi hệ thống, thử lại sau. Đừng có khóc.")
		}
		st.Step, st.Turn = "new", 2
		return s.advanceFlow(ctx, client, chatID, st, changePasswordPrompt(st))
	case "new":
		if len(text) < minPasswordLength {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		_ = s.clearFlowState(ctx, chatID)
		return s.finishChangePassword(ctx, client, chatID, telegramID, text)
	default:
		_ = s.clearFlowState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Phiên đổi mật khẩu hết hạn rồi. Gõ /change-password làm lại từ đầu, mày cút.")
	}
}

func (s *service) finishChangePassword(ctx context.Context, client BotClient, chatID, telegramID int64, newPassword string) error {
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	if _, err := s.users.Update(ctx, userID, user.UpdateUserRequest{Password: newPassword}); err != nil {
		if errors.Is(err, user.ErrUserNotFound) {
			return client.SendMessage(ctx, chatID, "Tài khoản của mày bay màu rồi. Gõ /logout rồi /login lại, nhóc ác.")
		}
		s.log.Error("telegram change password failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Đổi mật khẩu thất bại: lỗi hệ thống, thử lại sau. Đéo phải tại mày, đừng có phá.")
	}
	return client.SendMessage(ctx, chatID, "Đã đổi mật khẩu thành công! Lần sau /login dùng mật khẩu mới, đừng có quên, nhóc ác.")
}

func validEmail(email string) bool {
	_, err := mail.ParseAddress(strings.TrimSpace(email))
	return err == nil
}
