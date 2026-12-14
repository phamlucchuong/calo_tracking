package profile

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"chuongpl/calo-tracking/internal/pkg"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrProfileNotFound   = errors.New("profile not found")
	ErrInvalidBirthdate  = errors.New("invalid birthdate")
	ErrInvalidTargetDate = errors.New("invalid goal target date")
)

type Service interface {
	Get(ctx context.Context, userID uuid.UUID) (*ProfileResponse, error)
	Upsert(ctx context.Context, userID uuid.UUID, req UpdateProfileRequest) (*ProfileResponse, error)
}

type service struct {
	repo Repository
	log  *slog.Logger
	now  func() time.Time
}

func NewService(repo Repository, log *slog.Logger) Service {
	return &service{repo: repo, log: log, now: time.Now}
}

func (s *service) Get(ctx context.Context, userID uuid.UUID) (*ProfileResponse, error) {
	p, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrProfileNotFound
		}
		return nil, err
	}
	return toResponse(p, s.now().UTC()), nil
}

func (s *service) Upsert(ctx context.Context, userID uuid.UUID, req UpdateProfileRequest) (*ProfileResponse, error) {
	p, err := s.repo.GetByUserID(ctx, userID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if p == nil {
		p = &UserProfile{
			UserID:        userID,
			ActivityLevel: pkg.ActivityModerate,
			GoalType:      pkg.GoalMaintain,
			GoalMode:      pkg.GoalModeWeightOnly,
			WeeklyRateKg:  0.5,
		}
	}

	if req.Sex != nil {
		p.Sex = req.Sex
	}
	if req.Birthdate != nil {
		bd, err := time.Parse("2006-01-02", *req.Birthdate)
		if err != nil {
			return nil, ErrInvalidBirthdate
		}
		now := s.now().UTC()
		if bd.After(now) {
			return nil, ErrInvalidBirthdate
		}
		age := pkg.CalcAge(bd, now)
		if age < 10 || age > 100 {
			return nil, ErrInvalidBirthdate
		}
		// Chuẩn hoá về UTC midnight để cột DATE ổn định.
		norm := time.Date(bd.Year(), bd.Month(), bd.Day(), 0, 0, 0, 0, time.UTC)
		p.Birthdate = &norm
	}
	if req.WeightKg != nil {
		p.WeightKg = req.WeightKg
	}
	if req.HeightCm != nil {
		p.HeightCm = req.HeightCm
	}
	if req.ActivityLevel != nil {
		p.ActivityLevel = *req.ActivityLevel
	}
	if req.GoalType != nil {
		p.GoalType = *req.GoalType
	}
	if req.GoalMode != nil {
		p.GoalMode = *req.GoalMode
	}
	if req.TargetWeightKg != nil {
		p.TargetWeightKg = req.TargetWeightKg
	}
	if req.TrainingDaysPerWeek != nil {
		p.TrainingDaysPerWeek = *req.TrainingDaysPerWeek
	}
	if req.GoalTargetDate != nil {
		d, err := time.Parse("2006-01-02", *req.GoalTargetDate)
		if err != nil {
			return nil, ErrInvalidTargetDate
		}
		today := dateOnly(s.now().UTC())
		if d.Before(today) {
			return nil, ErrInvalidTargetDate
		}
		norm := dateOnly(d)
		p.GoalTargetDate = &norm
	}
	if req.WeeklyRateKg != nil {
		p.WeeklyRateKg = *req.WeeklyRateKg
	}

	now := s.now().UTC()
	if p.OnboardedAt == nil && p.Sex != nil && p.Birthdate != nil && p.WeightKg != nil && p.HeightCm != nil {
		p.OnboardedAt = &now
	}

	saved, err := s.repo.Upsert(ctx, p)
	if err != nil {
		return nil, err
	}
	return toResponse(saved, now), nil
}

func dateOnly(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func toResponse(p *UserProfile, now time.Time) *ProfileResponse {
	resp := &ProfileResponse{
		UserID:              p.UserID,
		Sex:                 p.Sex,
		WeightKg:            p.WeightKg,
		HeightCm:            p.HeightCm,
		ActivityLevel:       p.ActivityLevel,
		GoalType:            p.GoalType,
		GoalMode:            p.GoalMode,
		TargetWeightKg:      p.TargetWeightKg,
		TrainingDaysPerWeek: p.TrainingDaysPerWeek,
		WeeklyRateKg:        p.WeeklyRateKg,
		Onboarded:           p.OnboardedAt != nil,
	}
	if resp.GoalMode == "" {
		resp.GoalMode = pkg.GoalModeWeightOnly
	}
	if p.Birthdate != nil {
		s := p.Birthdate.UTC().Format("2006-01-02")
		resp.Birthdate = &s
	}
	if p.GoalTargetDate != nil {
		s := p.GoalTargetDate.UTC().Format("2006-01-02")
		resp.GoalTargetDate = &s
		today := dateOnly(now)
		days := int(p.GoalTargetDate.Sub(today).Hours() / 24)
		if days < 0 {
			days = 0
		}
		resp.DaysToTarget = &days
	}

	// Tiến độ mục tiêu: khoảng cách còn lại + tốc độ/tuần cần thiết để kịp
	// ngày hoàn thành. Chỉ để tham khảo, không ép target calo.
	if p.WeightKg != nil && p.TargetWeightKg != nil {
		rem := math.Round(math.Abs(*p.TargetWeightKg-*p.WeightKg)*100) / 100
		resp.RemainingKg = &rem
		switch p.GoalType {
		case pkg.GoalLoseWeight, pkg.GoalCut:
			resp.GoalReached = *p.WeightKg <= *p.TargetWeightKg
		case pkg.GoalGain, pkg.GoalBulk:
			resp.GoalReached = *p.WeightKg >= *p.TargetWeightKg
		default:
			resp.GoalReached = math.Abs(*p.WeightKg-*p.TargetWeightKg) <= 1
		}
	}
	if resp.DaysToTarget != nil && *resp.DaysToTarget > 0 && resp.RemainingKg != nil {
		weeks := float64(*resp.DaysToTarget) / 7
		rate := math.Round((*resp.RemainingKg/weeks)*100) / 100
		resp.RequiredWeeklyRateKg = &rate
	}

	// Chỉ tính targets khi đủ 4 mảnh: sex, tuổi, cân, cao.
	if p.Sex == nil || p.Birthdate == nil || p.WeightKg == nil || p.HeightCm == nil {
		return resp
	}
	sex := *p.Sex
	age := pkg.CalcAge(*p.Birthdate, now)
	if age <= 0 {
		return resp
	}
	w, h := *p.WeightKg, *p.HeightCm
	bmr := pkg.BMRBySex(w, h, age, sex)
	tdee := pkg.TDEE(bmr, p.ActivityLevel)
	cal := pkg.CalorieTarget(tdee, p.GoalType, p.WeeklyRateKg)
	pro, fat, carb := pkg.MacroTargets(w, cal, p.GoalType)
	resp.Targets = &TargetsResponse{
		Age:           age,
		BMI:           pkg.BMI(w, h),
		BMR:           bmr,
		TDEE:          tdee,
		CalorieTarget: cal,
		ProteinG:      pro,
		FatG:          fat,
		CarbG:         carb,
	}
	return resp
}
