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
		NeckCm:     req.NeckCm,
		ThighCm:    req.ThighCm,
		BicepCm:    req.BicepCm,
		CalfCm:     req.CalfCm,
		ForearmCm:  req.ForearmCm,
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
	resp := toResponse(saved)
	enrichMeasurement(s.profileOf(ctx, userID), saved, resp)
	return resp, nil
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
	p := s.profileOf(ctx, userID)
	for _, r := range rows {
		resp := toResponse(r)
		enrichMeasurement(p, r, resp)
		out = append(out, resp)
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
	resp := toResponse(m)
	enrichMeasurement(s.profileOf(ctx, userID), m, resp)
	return resp, nil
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
		NeckCm:     m.NeckCm,
		ThighCm:    m.ThighCm,
		BicepCm:    m.BicepCm,
		CalfCm:     m.CalfCm,
		ForearmCm:  m.ForearmCm,
		Source:     m.Source,
		Note:       m.Note,
		BMI:        m.BMISnapshot,
	}
}

// profileOf lấy hồ sơ để bổ sung chiều cao/sex cho các chỉ số suy ra.
// Lỗi/không có hồ sơ chỉ làm thiếu metric, không chặn việc trả measurement.
func (s *service) profileOf(ctx context.Context, userID uuid.UUID) *profile.ProfileResponse {
	if s.profileSvc == nil {
		return nil
	}
	p, err := s.profileSvc.Get(ctx, userID)
	if err != nil {
		return nil
	}
	return p
}

// enrichMeasurement tính các chỉ số dẫn xuất từ số đo + hồ sơ (không lưu DB):
// %mỡ US Navy, khối nạc, WHtR, WHR, FFMI.
func enrichMeasurement(p *profile.ProfileResponse, m *BodyMeasurement, r *MeasurementResponse) {
	var sex string
	height := m.HeightCm
	if p != nil {
		if height == nil {
			height = p.HeightCm
		}
		if p.Sex != nil {
			sex = *p.Sex
		}
	}

	d := &DerivedMetrics{}
	if height != nil && sex != "" && m.NeckCm != nil && m.WaistCm != nil {
		hip := 0.0
		if m.HipCm != nil {
			hip = *m.HipCm
		}
		if bf, ok := pkg.EstimateBodyFatNavy(sex, *height, *m.NeckCm, *m.WaistCm, hip); ok {
			d.BodyFatPct = &bf
		}
	}

	bf := m.BodyFatPct
	if bf == nil {
		bf = d.BodyFatPct
	}
	if bf != nil {
		if lm := pkg.LeanMassKg(m.WeightKg, *bf); lm > 0 {
			d.LeanMassKg = &lm
			if height != nil {
				if ff := pkg.FFMI(lm, *height); ff > 0 {
					d.FFMI = &ff
					nf := pkg.NormalizedFFMI(ff, *height)
					d.NormalizedFFMI = &nf
				}
			}
		}
	}

	if height != nil && m.WaistCm != nil {
		if v := pkg.WaistHeightRatio(*m.WaistCm, *height); v > 0 {
			d.WaistHeightRatio = &v
		}
	}
	if m.WaistCm != nil && m.HipCm != nil {
		if v := pkg.WaistHipRatio(*m.WaistCm, *m.HipCm); v > 0 {
			d.WaistHipRatio = &v
		}
	}

	if d.BodyFatPct != nil || d.LeanMassKg != nil || d.WaistHeightRatio != nil ||
		d.WaistHipRatio != nil || d.FFMI != nil {
		r.Derived = d
	}
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
