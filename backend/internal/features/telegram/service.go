package telegram

// Telegram base cho calo-tracking: chỉ quản lý liên kết tài khoản
// (link-code qua Redis + webhook). Logic domain (calo/meal/...) sẽ gọi
// vào đây sau, không nằm trong gói base.

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"math/big"
	"strconv"
	"strings"
	"time"

	"chuongpl/calo-tracking/internal/platform/cache"
	"chuongpl/calo-tracking/internal/platform/db"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrTelegramNotLinked   = errors.New("telegram account is not linked")
	ErrTelegramInvalidCode = errors.New("invalid or expired link code")
)

const (
	linkCodeTTL = 10 * time.Minute

	linkKeyPrefix = "tg:link:"
)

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
	log   *slog.Logger
}

func NewService(repo Repository, cache cache.Cache, log *slog.Logger) Service {
	return &service{
		repo:  repo,
		cache: cache,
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

	if !strings.HasPrefix(text, "/") {
		return client.SendMessage(ctx, chatID, "Tôi chưa hiểu. Gõ /help để xem các lệnh.")
	}
	return s.handleCommand(ctx, client, chatID, telegramIDOf(msg), usernameOf(msg), text)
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
	case "help":
		return client.SendMessage(ctx, chatID, helpText)
	default:
		return client.SendMessage(ctx, chatID, "Lệnh chưa hỗ trợ. Gõ /help để xem danh sách lệnh.")
	}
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

	now := time.Now()
	if existing, err := s.repo.GetByTelegramID(ctx, telegramID); err == nil {
		existing.UserID = userID
		existing.Username = username
		existing.LinkedAt = now
		if err := s.repo.Update(ctx, existing); err != nil {
			return err
		}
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
				if err := s.repo.Update(ctx, mine); err != nil {
					return err
				}
			} else {
				return err
			}
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	} else {
		if err := s.repo.Create(ctx, &TelegramAccount{
			UserID:     userID,
			TelegramID: telegramID,
			Username:   username,
			LinkedAt:   now,
		}); err != nil {
			if db.IsUniqueViolation(err) {
				return client.SendMessage(ctx, chatID, "Tài khoản này vừa được liên kết ở nơi khác, thử lại.")
			}
			return err
		}
	}

	return client.SendMessage(ctx, chatID, "Liên kết thành công! Gõ /help để xem các lệnh khả dụng.")
}

const helpText = `Lệnh hỗ trợ:
/link <mã> — liên kết tài khoản (lấy mã trong app)
/unlink — hủy liên kết
/help — xem trợ giúp`
