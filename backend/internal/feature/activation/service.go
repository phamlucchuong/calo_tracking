package activation

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"strings"
	"time"

	"chuongpl/calo-tracking/internal/feature/user"
	"chuongpl/calo-tracking/internal/platform/db"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrInvalidKey       = errors.New("invalid activation key")
	ErrKeyAlreadyUsed   = errors.New("activation key already used")
	ErrAlreadyActive    = errors.New("account already activated")
	ErrNotActive        = errors.New("account is not activated")
	ErrPermissionDenied = errors.New("permission denied: admin only")
)

const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

type Service interface {
	GenerateKeys(ctx context.Context, createdBy uuid.UUID, count int) ([]*ActivationKey, error)
	Activate(ctx context.Context, userID uuid.UUID, code string) error
	ListKeys(ctx context.Context, limit, offset int) ([]*ActivationKey, int64, error)
	IsActive(ctx context.Context, userID uuid.UUID) (bool, error)
}

type service struct {
	gormDB   *gorm.DB
	repo     Repository
	userRepo user.Repository
}

func NewService(gormDB *gorm.DB, repo Repository, userRepo user.Repository) Service {
	return &service{gormDB: gormDB, repo: repo, userRepo: userRepo}
}

func normalizeCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func randomCode(n int) (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	var b strings.Builder
	for i := 0; i < n; i++ {
		idx, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b.WriteByte(alphabet[idx.Int64()])
	}
	raw := b.String()
	// Nhóm 4 ký tự cho dễ đọc: XXXX-XXXX-XXXX.
	parts := make([]string, 0, (n+3)/4)
	for i := 0; i < len(raw); i += 4 {
		end := i + 4
		if end > len(raw) {
			end = len(raw)
		}
		parts = append(parts, raw[i:end])
	}
	return strings.Join(parts, "-"), nil
}

func (s *service) GenerateKeys(ctx context.Context, createdBy uuid.UUID, count int) ([]*ActivationKey, error) {
	if count < 1 || count > 500 {
		return nil, errors.New("count must be between 1 and 500")
	}
	keys := make([]*ActivationKey, 0, count)
	for i := 0; i < count; i++ {
		var lastErr error
		saved := false
		for attempt := 0; attempt < 5; attempt++ {
			code, err := randomCode(12)
			if err != nil {
				return nil, err
			}
			k := &ActivationKey{Code: code, CreatedBy: &createdBy}
			if err := s.repo.Create(ctx, k); err != nil {
				if db.IsUniqueViolation(err) {
					lastErr = err
					continue
				}
				return nil, err
			}
			keys = append(keys, k)
			saved = true
			break
		}
		if !saved {
			return nil, lastErr
		}
	}
	return keys, nil
}

func (s *service) Activate(ctx context.Context, userID uuid.UUID, code string) error {
	code = normalizeCode(code)
	if code == "" {
		return ErrInvalidKey
	}
	return s.gormDB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var key ActivationKey
		if err := tx.Where("code = ?", code).First(&key).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrInvalidKey
			}
			return err
		}
		// Key đã dùng thì invalid vĩnh viễn — kể cả user đó đã bị xóa.
		if key.UsedByUserID != nil || key.UsedAt != nil {
			return ErrKeyAlreadyUsed
		}
		var u user.User
		if err := tx.Where("id = ?", userID).First(&u).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return user.ErrUserNotFound
			}
			return err
		}
		if u.IsActive {
			return ErrAlreadyActive
		}
		// 1 user chỉ active 1 lần: nếu user đã từng dùng key khác thì
		// unique index used_by_user_id cũng chặn, nhưng báo lỗi thân thiện ở đây.
		var usedCount int64
		if err := tx.Model(&ActivationKey{}).Where("used_by_user_id = ?", userID).Count(&usedCount).Error; err != nil {
			return err
		}
		if usedCount > 0 {
			return ErrAlreadyActive
		}
		now := time.Now()
		if err := tx.Model(&user.User{}).Where("id = ? AND deleted_at IS NULL", userID).Updates(map[string]any{
			"is_active":    true,
			"activated_at": now,
		}).Error; err != nil {
			return err
		}
		key.UsedByUserID = &userID
		key.UsedAt = &now
		if err := tx.Save(&key).Error; err != nil {
			if db.IsUniqueViolation(err) {
				return ErrKeyAlreadyUsed
			}
			return err
		}
		return nil
	})
}

func (s *service) ListKeys(ctx context.Context, limit, offset int) ([]*ActivationKey, int64, error) {
	return s.repo.List(ctx, limit, offset)
}

func (s *service) IsActive(ctx context.Context, userID uuid.UUID) (bool, error) {
	u, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return false, err
	}
	return u.IsActive, nil
}
