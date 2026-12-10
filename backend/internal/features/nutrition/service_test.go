package nutrition_test

import (
	"context"
	"testing"
	"time"

	"chuongpl/calo-tracking/internal/features/body"
	"chuongpl/calo-tracking/internal/features/nutrition"
	"chuongpl/calo-tracking/internal/features/profile"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type stubRepo struct {
	food       *nutrition.Food
	foods      []*nutrition.Food
	meals      []*nutrition.MealLog
	waters     []*nutrition.WaterLog
	target     *nutrition.DailyTarget
	targetErr  error
	savedMeal  *nutrition.MealLog
	savedWater *nutrition.WaterLog
	savedFood  *nutrition.Food
}

func (s *stubRepo) CreateFood(_ context.Context, f *nutrition.Food) (*nutrition.Food, error) {
	s.savedFood = f
	return f, nil
}
func (s *stubRepo) GetFoodByID(_ context.Context, _ uuid.UUID) (*nutrition.Food, error) {
	if s.food == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return s.food, nil
}
func (s *stubRepo) ListFoods(_ context.Context, _ uuid.UUID, _ string, _ int) ([]*nutrition.Food, error) {
	return s.foods, nil
}
func (s *stubRepo) UpdateFood(_ context.Context, f *nutrition.Food) (*nutrition.Food, error) {
	s.savedFood = f
	return f, nil
}
func (s *stubRepo) DeleteFood(_ context.Context, _ uuid.UUID, _ uuid.UUID) error { return nil }
func (s *stubRepo) CreateMeal(_ context.Context, m *nutrition.MealLog) (*nutrition.MealLog, error) {
	s.savedMeal = m
	return m, nil
}
func (s *stubRepo) ListMealsByDate(_ context.Context, _ uuid.UUID, _ time.Time) ([]*nutrition.MealLog, error) {
	return s.meals, nil
}
func (s *stubRepo) DeleteMeal(_ context.Context, _ uuid.UUID, _ uuid.UUID) error { return nil }
func (s *stubRepo) CreateWater(_ context.Context, w *nutrition.WaterLog) (*nutrition.WaterLog, error) {
	s.savedWater = w
	return w, nil
}
func (s *stubRepo) ListWaterByDate(_ context.Context, _ uuid.UUID, _ time.Time) ([]*nutrition.WaterLog, error) {
	return s.waters, nil
}
func (s *stubRepo) DeleteWater(_ context.Context, _ uuid.UUID, _ uuid.UUID) error { return nil }
func (s *stubRepo) GetTargetByDate(_ context.Context, _ uuid.UUID, _ time.Time) (*nutrition.DailyTarget, error) {
	if s.targetErr != nil {
		return nil, s.targetErr
	}
	return s.target, nil
}
func (s *stubRepo) UpsertTarget(_ context.Context, t *nutrition.DailyTarget) (*nutrition.DailyTarget, error) {
	return t, nil
}

type stubProfile struct {
	resp *profile.ProfileResponse
	err  error
}

func (s *stubProfile) Get(_ context.Context, _ uuid.UUID) (*profile.ProfileResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.resp, nil
}
func (s *stubProfile) Upsert(_ context.Context, _ uuid.UUID, _ profile.UpdateProfileRequest) (*profile.ProfileResponse, error) {
	return nil, nil
}

type stubBody struct {
	weight *float64
}

func (s *stubBody) Latest(_ context.Context, _ uuid.UUID) (*body.MeasurementResponse, error) {
	if s.weight == nil {
		return nil, body.ErrMeasurementNotFound
	}
	return &body.MeasurementResponse{WeightKg: *s.weight}, nil
}
func (s *stubBody) Log(_ context.Context, _ uuid.UUID, _ body.LogMeasurementRequest) (*body.MeasurementResponse, error) {
	return nil, nil
}
func (s *stubBody) List(_ context.Context, _ uuid.UUID, _, _ *time.Time, _ int) ([]*body.MeasurementResponse, error) {
	return nil, nil
}
func (s *stubBody) Trend(_ context.Context, _ uuid.UUID, _ int) (*body.TrendResponse, error) {
	return nil, nil
}

func newSvc(repo *stubRepo, prof *stubProfile, b *stubBody) nutrition.Service {
	var ps profile.Service
	if prof != nil {
		ps = prof
	}
	var bs body.Service
	if b != nil {
		bs = b
	}
	return nutrition.NewService(repo, ps, bs, nil)
}

func TestService_LogMeal_FromFoodScalesMacros(t *testing.T) {
	t.Parallel()
	foodID := uuid.New()
	repo := &stubRepo{food: &nutrition.Food{ID: foodID, Name: "Phở bò", Kcal: 450, ProteinG: 25, CarbG: 50, FatG: 15}}
	svc := newSvc(repo, nil, nil)

	resp, err := svc.LogMeal(context.Background(), uuid.New(), nutrition.LogMealRequest{
		FoodID:   &foodID,
		Quantity: 2,
		MealType: "lunch",
	})
	require.NoError(t, err)
	assert.Equal(t, "Phở bò", resp.Name)
	assert.InDelta(t, 900, resp.Kcal, 0.01)
	assert.InDelta(t, 50, resp.ProteinG, 0.01)
	assert.Equal(t, "serving", resp.Unit)
	require.NotNil(t, repo.savedMeal)
	assert.Equal(t, "Phở bò", repo.savedMeal.CustomName)
}

func TestService_LogMeal_QuickAddNeedsContent(t *testing.T) {
	t.Parallel()
	svc := newSvc(&stubRepo{}, nil, nil)

	_, err := svc.LogMeal(context.Background(), uuid.New(), nutrition.LogMealRequest{MealType: "snack"})
	assert.ErrorIs(t, err, nutrition.ErrMealNeedsContent)

	kcal := 400.0
	resp, err := svc.LogMeal(context.Background(), uuid.New(), nutrition.LogMealRequest{
		CustomName: "Cơm nhà", Kcal: &kcal, MealType: "dinner",
	})
	require.NoError(t, err)
	assert.Equal(t, "Cơm nhà", resp.Name)
	assert.Equal(t, 400.0, resp.Kcal)
}

func TestService_LogMeal_RejectsOtherUserFood(t *testing.T) {
	t.Parallel()
	other := uuid.New()
	repo := &stubRepo{food: &nutrition.Food{ID: uuid.New(), UserID: &other, Name: "Riêng tư"}}
	svc := newSvc(repo, nil, nil)

	foodID := repo.food.ID
	_, err := svc.LogMeal(context.Background(), uuid.New(), nutrition.LogMealRequest{
		FoodID: &foodID, MealType: "lunch",
	})
	assert.ErrorIs(t, err, nutrition.ErrFoodNotFound)
}

func TestService_UpdateFood_SystemNotEditable(t *testing.T) {
	t.Parallel()
	repo := &stubRepo{food: &nutrition.Food{ID: uuid.New(), Name: "Phở bò"}}
	svc := newSvc(repo, nil, nil)

	_, err := svc.UpdateFood(context.Background(), uuid.New(), repo.food.ID, nutrition.CreateFoodRequest{Name: "X"})
	assert.ErrorIs(t, err, nutrition.ErrFoodNotFound)
}

func TestService_Targets_CustomWins(t *testing.T) {
	t.Parallel()
	repo := &stubRepo{target: &nutrition.DailyTarget{KcalTarget: 1800, ProteinG: 120, CarbG: 180, FatG: 60, WaterMlTarget: 2500}}
	svc := newSvc(repo, nil, nil)

	resp, err := svc.Targets(context.Background(), uuid.New(), time.Now())
	require.NoError(t, err)
	assert.True(t, resp.Custom)
	assert.Equal(t, 1800.0, resp.KcalTarget)
	assert.Equal(t, 2500, resp.WaterMlTarget)
}

func TestService_Targets_LiveFromProfile(t *testing.T) {
	t.Parallel()
	repo := &stubRepo{targetErr: gorm.ErrRecordNotFound}
	prof := &stubProfile{resp: &profile.ProfileResponse{
		Targets: &profile.TargetsResponse{CalorieTarget: 2200, ProteinG: 140, CarbG: 220, FatG: 70},
	}}
	svc := newSvc(repo, prof, nil)

	resp, err := svc.Targets(context.Background(), uuid.New(), time.Now())
	require.NoError(t, err)
	assert.False(t, resp.Custom)
	assert.Equal(t, 2200.0, resp.KcalTarget)
	assert.Equal(t, 140.0, resp.ProteinG)
	assert.Equal(t, 2000, resp.WaterMlTarget)
}

func TestService_Targets_DefaultsWithoutProfile(t *testing.T) {
	t.Parallel()
	repo := &stubRepo{targetErr: gorm.ErrRecordNotFound}
	svc := newSvc(repo, &stubProfile{err: profile.ErrProfileNotFound}, nil)

	resp, err := svc.Targets(context.Background(), uuid.New(), time.Now())
	require.NoError(t, err)
	assert.False(t, resp.Custom)
	assert.Equal(t, 2000.0, resp.KcalTarget)
}

func TestService_Summary_SumsAndRemain(t *testing.T) {
	t.Parallel()
	w := 70.5
	repo := &stubRepo{
		targetErr: gorm.ErrRecordNotFound,
		meals: []*nutrition.MealLog{
			{Kcal: 450, ProteinG: 25, CarbG: 50, FatG: 15},
			{Kcal: 650, ProteinG: 30, CarbG: 70, FatG: 25},
		},
		waters: []*nutrition.WaterLog{{AmountMl: 500}, {AmountMl: 300}},
	}
	prof := &stubProfile{resp: &profile.ProfileResponse{
		Targets: &profile.TargetsResponse{CalorieTarget: 2000, ProteinG: 100, CarbG: 250, FatG: 65},
	}}
	svc := newSvc(repo, prof, &stubBody{weight: &w})

	resp, err := svc.Summary(context.Background(), uuid.New(), time.Now())
	require.NoError(t, err)
	assert.Equal(t, 2, resp.Meals)
	assert.InDelta(t, 1100, resp.Kcal, 0.01)
	assert.InDelta(t, 900, resp.RemainKcal, 0.01)
	assert.Equal(t, 800, resp.WaterMl)
	require.NotNil(t, resp.WeightKg)
	assert.Equal(t, 70.5, *resp.WeightKg)
}

func TestService_LogWater_RejectsFarFuture(t *testing.T) {
	t.Parallel()
	svc := newSvc(&stubRepo{}, nil, nil)

	future := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
	_, err := svc.LogWater(context.Background(), uuid.New(), nutrition.LogWaterRequest{
		AmountMl: 500, LoggedAt: &future,
	})
	assert.ErrorIs(t, err, nutrition.ErrTimestampFuture)
}
