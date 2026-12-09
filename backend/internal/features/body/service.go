package body

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"chuongpl/calo-tracking/internal/features/profile"
	"chuongpl/calo-tracking/internal/pkg"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrMeasurementNotFound = errors.New("measurement not found")
	ErrMeasuredAtFuture    = errors.New("measured_at is too far in the future")
)

type Service interface {
	Log(ctx context.Context, userID uuid.UUID, req LogMeasurementRequest) (*MeasurementResponse, error)
	List(ctx context.Context, userID uuid.UUID, from, to *time.Time, limit int) ([]*MeasurementResponse, error)
	Latest(ctx context.Context, userID uuid.UUID) (*MeasurementResponse, error)
	Trend(ctx context.Context, userID uuid.UUID, days int) (*TrendResponse, error)
}

type service struct {
	repo       Repository
	profileSvc profile.Service
	log        *slog.Logger
	now        func() time.Time
}

func NewService(repo Repository, profileSvc profile.Service, log *slog.Logger) Service {
	return &service{repo: repo, profileSvc: profileSvc, log: log, now: time.Now}
}

func (s *service) Log(ctx context.Context, userID uuid.UUID, req LogMeasurementRequest) (*MeasurementResponse, error) {
	now := s.now().UTC()
	measuredAt := now
	if req.MeasuredAt != nil && *req.MeasuredAt != "" {
		t, err := time.Parse(time.RFC3339, *req.MeasuredAt)
		if err != nil {
			return nil, err
		}
		measuredAt = t.UTC()
	}
	if measuredAt.After(now.Add(24 * time.Hour)) {
		return nil, ErrMeasuredAtFuture
	}

	m := &BodyMeasurement{
		UserID:     userID,
		MeasuredAt: measuredAt,
		WeightKg:   req.WeightKg,
		HeightCm:   req.HeightCm,
		BodyFatPct: req.BodyFatPct,
		MuscleKg:   req.MuscleKg,
		WaistCm:    req.WaistCm,
		ChestCm:    req.ChestCm,
		HipCm:      req.HipCm,
		Source:     SourceManual,
	}
	if req.Source != nil {
		m.Source = *req.Source
	}
	if req.Note != nil {
		m.Note = *req.Note
	}
	// BMI cần chiều cao: ưu tiên height kèm theo lần đo, fallback về hồ sơ.
	height := req.HeightCm
	if height == nil && s.profileSvc != nil {
		if p, err := s.profileSvc.Get(ctx, userID); err == nil && p.HeightCm != nil {
			height = p.HeightCm
		}
	}
	if height != nil {
		if bmi := pkg.BMI(req.WeightKg, *height); bmi > 0 {
			m.BMISnapshot = &bmi
		}
	}

	saved, err := s.repo.Create(ctx, m)
	if err != nil {
		return nil, err
	}
	return toResponse(saved), nil
}

func (s *service) List(ctx context.Context, userID uuid.UUID, from, to *time.Time, limit int) ([]*MeasurementResponse, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := s.repo.List(ctx, userID, from, to, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*MeasurementResponse, 0, len(rows))
	for _, r := range rows {
		out = append(out, toResponse(r))
	}
	return out, nil
}

func (s *service) Latest(ctx context.Context, userID uuid.UUID) (*MeasurementResponse, error) {
	m, err := s.repo.GetLatest(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMeasurementNotFound
		}
		return nil, err
	}
	return toResponse(m), nil
}

func (s *service) Trend(ctx context.Context, userID uuid.UUID, days int) (*TrendResponse, error) {
	switch days {
	case 7, 30, 90:
	default:
		days = 30
	}
	now := s.now().UTC()
	from := now.AddDate(0, 0, -days)
	rows, err := s.repo.List(ctx, userID, &from, &now, 500)
	if err != nil {
		return nil, err
	}

	resp := &TrendResponse{Days: days, Count: len(rows), Points: []TrendPoint{}}
	if len(rows) == 0 {
		return resp, nil
	}
	// Repo trả mới nhất trước; đảo lại để points theo thời gian tăng dần.
	min, max, sum := rows[0].WeightKg, rows[0].WeightKg, 0.0
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if r.WeightKg < min {
			min = r.WeightKg
		}
		if r.WeightKg > max {
			max = r.WeightKg
		}
		sum += r.WeightKg
		resp.Points = append(resp.Points, TrendPoint{
			MeasuredAt: r.MeasuredAt.UTC().Format(time.RFC3339),
			WeightKg:   r.WeightKg,
			BMI:        r.BMISnapshot,
		})
	}
	avg := round1(sum / float64(len(rows)))
	change := round1(rows[0].WeightKg - rows[len(rows)-1].WeightKg)
	resp.MinWeight = &min
	resp.MaxWeight = &max
	resp.AvgWeight = &avg
	resp.Change = &change
	return resp, nil
}

func toResponse(m *BodyMeasurement) *MeasurementResponse {
	return &MeasurementResponse{
		ID:         m.ID,
		MeasuredAt: m.MeasuredAt.UTC().Format(time.RFC3339),
		WeightKg:   m.WeightKg,
		HeightCm:   m.HeightCm,
		BodyFatPct: m.BodyFatPct,
		MuscleKg:   m.MuscleKg,
		WaistCm:    m.WaistCm,
		ChestCm:    m.ChestCm,
		HipCm:      m.HipCm,
		Source:     m.Source,
		Note:       m.Note,
		BMI:        m.BMISnapshot,
	}
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
