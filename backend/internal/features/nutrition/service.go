package nutrition

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"chuongpl/calo-tracking/internal/features/body"
	"chuongpl/calo-tracking/internal/features/profile"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrFoodNotFound     = errors.New("food not found")
	ErrMealNotFound     = errors.New("meal log not found")
	ErrWaterNotFound    = errors.New("water log not found")
	ErrTimestampFuture  = errors.New("timestamp is too far in the future")
	ErrMealNeedsContent = errors.New("meal needs food_id or custom_name with kcal")
)

// Defaults khi chưa có hồ sơ để tính targets live.
const (
	DefaultKcalTarget    = 2000.0
	DefaultProteinG      = 100.0
	DefaultCarbG         = 250.0
	DefaultFatG          = 65.0
	DefaultWaterMlTarget = 2000
)

type Service interface {
	CreateFood(ctx context.Context, userID uuid.UUID, req CreateFoodRequest) (*FoodResponse, error)
	ListFoods(ctx context.Context, userID uuid.UUID, search string, limit int) ([]*FoodResponse, error)
	UpdateFood(ctx context.Context, userID, id uuid.UUID, req CreateFoodRequest) (*FoodResponse, error)
	DeleteFood(ctx context.Context, userID, id uuid.UUID) error

	LogMeal(ctx context.Context, userID uuid.UUID, req LogMealRequest) (*MealResponse, error)
	ListMeals(ctx context.Context, userID uuid.UUID, date time.Time) ([]*MealResponse, error)
	DeleteMeal(ctx context.Context, userID, id uuid.UUID) error

	LogWater(ctx context.Context, userID uuid.UUID, req LogWaterRequest) (*WaterResponse, error)
	ListWater(ctx context.Context, userID uuid.UUID, date time.Time) ([]*WaterResponse, error)
	DeleteWater(ctx context.Context, userID, id uuid.UUID) error

	Targets(ctx context.Context, userID uuid.UUID, date time.Time) (*TargetsResponse, error)
	UpsertTarget(ctx context.Context, userID uuid.UUID, req UpsertTargetRequest) (*TargetsResponse, error)
	Summary(ctx context.Context, userID uuid.UUID, date time.Time) (*SummaryResponse, error)
}

type service struct {
	repo       Repository
	profileSvc profile.Service
	bodySvc    body.Service
	log        *slog.Logger
	now        func() time.Time
}

func NewService(repo Repository, profileSvc profile.Service, bodySvc body.Service, log *slog.Logger) Service {
	return &service{repo: repo, profileSvc: profileSvc, bodySvc: bodySvc, log: log, now: time.Now}
}

// --- Food ---

func (s *service) CreateFood(ctx context.Context, userID uuid.UUID, req CreateFoodRequest) (*FoodResponse, error) {
	uid := userID
	f := &Food{
		UserID:      &uid,
		Name:        req.Name,
		Brand:       req.Brand,
		ServingDesc: req.ServingDesc,
		Kcal:        req.Kcal,
		ProteinG:    req.ProteinG,
		CarbG:       req.CarbG,
		FatG:        req.FatG,
		FiberG:      req.FiberG,
		SugarG:      req.SugarG,
		SodiumMg:    req.SodiumMg,
	}
	if f.ServingDesc == "" {
		f.ServingDesc = "1 phần"
	}
	saved, err := s.repo.CreateFood(ctx, f)
	if err != nil {
		return nil, err
	}
	return toFoodResponse(saved), nil
}

func (s *service) ListFoods(ctx context.Context, userID uuid.UUID, search string, limit int) ([]*FoodResponse, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	rows, err := s.repo.ListFoods(ctx, userID, search, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*FoodResponse, 0, len(rows))
	for _, r := range rows {
		out = append(out, toFoodResponse(r))
	}
	return out, nil
}

func (s *service) UpdateFood(ctx context.Context, userID, id uuid.UUID, req CreateFoodRequest) (*FoodResponse, error) {
	f, err := s.ownedFood(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	f.Name = req.Name
	f.Brand = req.Brand
	f.ServingDesc = req.ServingDesc
	if f.ServingDesc == "" {
		f.ServingDesc = "1 phần"
	}
	f.Kcal = req.Kcal
	f.ProteinG = req.ProteinG
	f.CarbG = req.CarbG
	f.FatG = req.FatG
	f.FiberG = req.FiberG
	f.SugarG = req.SugarG
	f.SodiumMg = req.SodiumMg
	saved, err := s.repo.UpdateFood(ctx, f)
	if err != nil {
		return nil, err
	}
	return toFoodResponse(saved), nil
}

func (s *service) DeleteFood(ctx context.Context, userID, id uuid.UUID) error {
	if err := s.repo.DeleteFood(ctx, userID, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrFoodNotFound
		}
		return err
	}
	return nil
}

// ownedFood chỉ trả món custom của chính user (món hệ thống không được sửa/xoá).
func (s *service) ownedFood(ctx context.Context, userID, id uuid.UUID) (*Food, error) {
	f, err := s.repo.GetFoodByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrFoodNotFound
		}
		return nil, err
	}
	if f.UserID == nil || *f.UserID != userID {
		return nil, ErrFoodNotFound
	}
	return f, nil
}

// --- Meal ---

func (s *service) LogMeal(ctx context.Context, userID uuid.UUID, req LogMealRequest) (*MealResponse, error) {
	now := s.now().UTC()
	eatenAt := now
	if req.EatenAt != nil && *req.EatenAt != "" {
		t, err := time.Parse(time.RFC3339, *req.EatenAt)
		if err != nil {
			return nil, err
		}
		eatenAt = t.UTC()
	}
	if eatenAt.After(now.Add(24 * time.Hour)) {
		return nil, ErrTimestampFuture
	}

	qty := req.Quantity
	if qty <= 0 {
		qty = 1
	}
	unit := req.Unit
	if unit == "" {
		unit = "serving"
	}

	m := &MealLog{
		UserID:   userID,
		Quantity: qty,
		Unit:     unit,
		MealType: req.MealType,
		EatenAt:  eatenAt,
		LogDate:  dateOnly(eatenAt),
	}

	if req.FoodID != nil {
		f, err := s.repo.GetFoodByID(ctx, *req.FoodID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrFoodNotFound
			}
			return nil, err
		}
		if f.UserID != nil && *f.UserID != userID {
			return nil, ErrFoodNotFound
		}
		m.FoodID = req.FoodID
		m.CustomName = req.CustomName
		if m.CustomName == "" {
			m.CustomName = f.Name
		}
		m.Kcal = round1(f.Kcal * qty)
		m.ProteinG = round1(f.ProteinG * qty)
		m.CarbG = round1(f.CarbG * qty)
		m.FatG = round1(f.FatG * qty)
	} else {
		if req.CustomName == "" || req.Kcal == nil {
			return nil, ErrMealNeedsContent
		}
		m.CustomName = req.CustomName
		m.Kcal = *req.Kcal
		if req.ProteinG != nil {
			m.ProteinG = *req.ProteinG
		}
		if req.CarbG != nil {
			m.CarbG = *req.CarbG
		}
		if req.FatG != nil {
			m.FatG = *req.FatG
		}
	}

	saved, err := s.repo.CreateMeal(ctx, m)
	if err != nil {
		return nil, err
	}
	return toMealResponse(saved), nil
}

func (s *service) ListMeals(ctx context.Context, userID uuid.UUID, date time.Time) ([]*MealResponse, error) {
	rows, err := s.repo.ListMealsByDate(ctx, userID, dateOnly(date))
	if err != nil {
		return nil, err
	}
	out := make([]*MealResponse, 0, len(rows))
	for _, r := range rows {
		out = append(out, toMealResponse(r))
	}
	return out, nil
}

func (s *service) DeleteMeal(ctx context.Context, userID, id uuid.UUID) error {
	if err := s.repo.DeleteMeal(ctx, userID, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrMealNotFound
		}
		return err
	}
	return nil
}

// --- Water ---

func (s *service) LogWater(ctx context.Context, userID uuid.UUID, req LogWaterRequest) (*WaterResponse, error) {
	now := s.now().UTC()
	loggedAt := now
	if req.LoggedAt != nil && *req.LoggedAt != "" {
		t, err := time.Parse(time.RFC3339, *req.LoggedAt)
		if err != nil {
			return nil, err
		}
		loggedAt = t.UTC()
	}
	if loggedAt.After(now.Add(24 * time.Hour)) {
		return nil, ErrTimestampFuture
	}

	saved, err := s.repo.CreateWater(ctx, &WaterLog{
		UserID:   userID,
		AmountMl: req.AmountMl,
		LoggedAt: loggedAt,
		LogDate:  dateOnly(loggedAt),
	})
	if err != nil {
		return nil, err
	}
	return toWaterResponse(saved), nil
}

func (s *service) ListWater(ctx context.Context, userID uuid.UUID, date time.Time) ([]*WaterResponse, error) {
	rows, err := s.repo.ListWaterByDate(ctx, userID, dateOnly(date))
	if err != nil {
		return nil, err
	}
	out := make([]*WaterResponse, 0, len(rows))
	for _, r := range rows {
		out = append(out, toWaterResponse(r))
	}
	return out, nil
}

func (s *service) DeleteWater(ctx context.Context, userID, id uuid.UUID) error {
	if err := s.repo.DeleteWater(ctx, userID, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrWaterNotFound
		}
		return err
	}
	return nil
}

// --- Targets & summary ---

func (s *service) Targets(ctx context.Context, userID uuid.UUID, date time.Time) (*TargetsResponse, error) {
	d := dateOnly(date)
	if t, err := s.repo.GetTargetByDate(ctx, userID, d); err == nil {
		return &TargetsResponse{
			Custom:        true,
			KcalTarget:    t.KcalTarget,
			ProteinG:      t.ProteinG,
			CarbG:         t.CarbG,
			FatG:          t.FatG,
			WaterMlTarget: t.WaterMlTarget,
		}, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	if s.profileSvc != nil {
		if p, err := s.profileSvc.Get(ctx, userID); err == nil && p.Targets != nil {
			return &TargetsResponse{
				Custom:        false,
				KcalTarget:    p.Targets.CalorieTarget,
				ProteinG:      p.Targets.ProteinG,
				CarbG:         p.Targets.CarbG,
				FatG:          p.Targets.FatG,
				WaterMlTarget: DefaultWaterMlTarget,
			}, nil
		}
	}
	return &TargetsResponse{
		Custom:        false,
		KcalTarget:    DefaultKcalTarget,
		ProteinG:      DefaultProteinG,
		CarbG:         DefaultCarbG,
		FatG:          DefaultFatG,
		WaterMlTarget: DefaultWaterMlTarget,
	}, nil
}

func (s *service) UpsertTarget(ctx context.Context, userID uuid.UUID, req UpsertTargetRequest) (*TargetsResponse, error) {
	d := s.now().UTC()
	if req.Date != "" {
		t, err := time.Parse("2006-01-02", req.Date)
		if err != nil {
			return nil, err
		}
		d = t
	}
	d = dateOnly(d)

	saved, err := s.repo.UpsertTarget(ctx, &DailyTarget{
		UserID:        userID,
		LogDate:       d,
		KcalTarget:    req.KcalTarget,
		ProteinG:      req.ProteinG,
		CarbG:         req.CarbG,
		FatG:          req.FatG,
		WaterMlTarget: req.WaterMlTarget,
	})
	if err != nil {
		return nil, err
	}
	return &TargetsResponse{
		Custom:        true,
		KcalTarget:    saved.KcalTarget,
		ProteinG:      saved.ProteinG,
		CarbG:         saved.CarbG,
		FatG:          saved.FatG,
		WaterMlTarget: saved.WaterMlTarget,
	}, nil
}

func (s *service) Summary(ctx context.Context, userID uuid.UUID, date time.Time) (*SummaryResponse, error) {
	d := dateOnly(date)

	targets, err := s.Targets(ctx, userID, d)
	if err != nil {
		return nil, err
	}
	meals, err := s.repo.ListMealsByDate(ctx, userID, d)
	if err != nil {
		return nil, err
	}
	waters, err := s.repo.ListWaterByDate(ctx, userID, d)
	if err != nil {
		return nil, err
	}

	resp := &SummaryResponse{
		Date:    d.Format("2006-01-02"),
		Targets: *targets,
		Meals:   len(meals),
	}
	for _, m := range meals {
		resp.Kcal += m.Kcal
		resp.ProteinG += m.ProteinG
		resp.CarbG += m.CarbG
		resp.FatG += m.FatG
	}
	for _, w := range waters {
		resp.WaterMl += w.AmountMl
	}
	resp.Kcal = round1(resp.Kcal)
	resp.ProteinG = round1(resp.ProteinG)
	resp.CarbG = round1(resp.CarbG)
	resp.FatG = round1(resp.FatG)
	resp.RemainKcal = round1(targets.KcalTarget - resp.Kcal)

	if s.bodySvc != nil {
		if latest, err := s.bodySvc.Latest(ctx, userID); err == nil {
			w := latest.WeightKg
			resp.WeightKg = &w
		}
	}
	return resp, nil
}

func dateOnly(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func toFoodResponse(f *Food) *FoodResponse {
	return &FoodResponse{
		ID:          f.ID,
		System:      f.UserID == nil,
		Name:        f.Name,
		Brand:       f.Brand,
		ServingDesc: f.ServingDesc,
		Kcal:        f.Kcal,
		ProteinG:    f.ProteinG,
		CarbG:       f.CarbG,
		FatG:        f.FatG,
		FiberG:      f.FiberG,
		SugarG:      f.SugarG,
		SodiumMg:    f.SodiumMg,
	}
}

func toMealResponse(m *MealLog) *MealResponse {
	return &MealResponse{
		ID:       m.ID,
		FoodID:   m.FoodID,
		Name:     m.CustomName,
		Quantity: m.Quantity,
		Unit:     m.Unit,
		MealType: m.MealType,
		EatenAt:  m.EatenAt.UTC().Format(time.RFC3339),
		Kcal:     m.Kcal,
		ProteinG: m.ProteinG,
		CarbG:    m.CarbG,
		FatG:     m.FatG,
	}
}

func toWaterResponse(w *WaterLog) *WaterResponse {
	return &WaterResponse{
		ID:       w.ID,
		AmountMl: w.AmountMl,
		LoggedAt: w.LoggedAt.UTC().Format(time.RFC3339),
	}
}
