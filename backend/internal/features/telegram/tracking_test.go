package telegram

import (
	"context"
	"strings"
	"testing"
	"time"

	"chuongpl/calo-tracking/internal/features/body"
	"chuongpl/calo-tracking/internal/features/nutrition"

	"github.com/google/uuid"
)

// ---------------------------------------------------------------- fakes

type fakeBodySvc struct {
	logged *body.LogMeasurementRequest
	bmi    *float64
	latest *body.MeasurementResponse
	resp   *body.MeasurementResponse
}

func (f *fakeBodySvc) Log(_ context.Context, _ uuid.UUID, req body.LogMeasurementRequest) (*body.MeasurementResponse, error) {
	f.logged = &req
	if f.resp != nil {
		return f.resp, nil
	}
	return &body.MeasurementResponse{
		WeightKg:   req.WeightKg,
		BMI:        f.bmi,
		NeckCm:     req.NeckCm,
		WaistCm:    req.WaistCm,
		ChestCm:    req.ChestCm,
		HipCm:      req.HipCm,
		ThighCm:    req.ThighCm,
		BicepCm:    req.BicepCm,
		CalfCm:     req.CalfCm,
		ForearmCm:  req.ForearmCm,
		BodyFatPct: req.BodyFatPct,
		MuscleKg:   req.MuscleKg,
	}, nil
}
func (f *fakeBodySvc) List(_ context.Context, _ uuid.UUID, _, _ *time.Time, _ int) ([]*body.MeasurementResponse, error) {
	return nil, nil
}
func (f *fakeBodySvc) Latest(_ context.Context, _ uuid.UUID) (*body.MeasurementResponse, error) {
	if f.latest != nil {
		return f.latest, nil
	}
	return nil, body.ErrMeasurementNotFound
}
func (f *fakeBodySvc) Trend(_ context.Context, _ uuid.UUID, _ int) (*body.TrendResponse, error) {
	return &body.TrendResponse{}, nil
}

type fakeNutritionSvc struct {
	foods      []*nutrition.FoodResponse
	meals      []*nutrition.MealResponse
	waters     []*nutrition.WaterResponse
	logged     *nutrition.LogMealRequest
	summary    *nutrition.SummaryResponse
	summaryErr error
}

func (f *fakeNutritionSvc) CreateFood(_ context.Context, _ uuid.UUID, _ nutrition.CreateFoodRequest) (*nutrition.FoodResponse, error) {
	return nil, nil
}
func (f *fakeNutritionSvc) ListFoods(_ context.Context, _ uuid.UUID, _ string, _ int) ([]*nutrition.FoodResponse, error) {
	return f.foods, nil
}
func (f *fakeNutritionSvc) UpdateFood(_ context.Context, _, _ uuid.UUID, _ nutrition.CreateFoodRequest) (*nutrition.FoodResponse, error) {
	return nil, nil
}
func (f *fakeNutritionSvc) DeleteFood(_ context.Context, _, _ uuid.UUID) error { return nil }
func (f *fakeNutritionSvc) LogMeal(_ context.Context, _ uuid.UUID, req nutrition.LogMealRequest) (*nutrition.MealResponse, error) {
	f.logged = &req
	return &nutrition.MealResponse{Name: "Phở bò", Quantity: req.Quantity, Kcal: 450 * req.Quantity, MealType: req.MealType}, nil
}
func (f *fakeNutritionSvc) ListMeals(_ context.Context, _ uuid.UUID, _ time.Time) ([]*nutrition.MealResponse, error) {
	return f.meals, nil
}
func (f *fakeNutritionSvc) DeleteMeal(_ context.Context, _, _ uuid.UUID) error { return nil }
func (f *fakeNutritionSvc) LogWater(_ context.Context, _ uuid.UUID, _ nutrition.LogWaterRequest) (*nutrition.WaterResponse, error) {
	return nil, nil
}
func (f *fakeNutritionSvc) ListWater(_ context.Context, _ uuid.UUID, _ time.Time) ([]*nutrition.WaterResponse, error) {
	return f.waters, nil
}
func (f *fakeNutritionSvc) DeleteWater(_ context.Context, _, _ uuid.UUID) error { return nil }
func (f *fakeNutritionSvc) Targets(_ context.Context, _ uuid.UUID, _ time.Time) (*nutrition.TargetsResponse, error) {
	return nil, nil
}
func (f *fakeNutritionSvc) UpsertTarget(_ context.Context, _ uuid.UUID, _ nutrition.UpsertTargetRequest) (*nutrition.TargetsResponse, error) {
	return nil, nil
}
func (f *fakeNutritionSvc) Summary(_ context.Context, _ uuid.UUID, _ time.Time) (*nutrition.SummaryResponse, error) {
	if f.summaryErr != nil {
		return nil, f.summaryErr
	}
	return f.summary, nil
}

func setupTracking() (*service, *fakeBot, *fakeBodySvc, *fakeNutritionSvc, int64) {
	svc, _, _, bot, store := setup()
	tgID := int64(777)
	ctx := context.Background()
	bd := &fakeBodySvc{bmi: ptr(22.9)}
	mn := &fakeNutritionSvc{}
	svc.body = bd
	svc.meals = mn
	if err := svc.repo.Create(ctx, &TelegramAccount{UserID: uidOf(store), TelegramID: tgID, Username: "tester"}); err != nil {
		panic(err)
	}
	return svc, bot, bd, mn, tgID
}

func ptr(f float64) *float64 { return &f }

func uidOf(store *userStore) uuid.UUID {
	for _, u := range store.byID {
		return u.ID
	}
	return uuid.Nil
}

// ---------------------------------------------------------------- tests

func TestCan_RequiresLink(t *testing.T) {
	svc, bot, _, _, _ := setupTracking()
	ctx := context.Background()
	if err := svc.HandleUpdate(ctx, bot, update(100, 999, "/can 70.5")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đăng nhập") {
		t.Fatalf("must ask login, got %q", got)
	}
}

func TestCan_LogsWeight(t *testing.T) {
	svc, bot, bd, _, tgID := setupTracking()
	ctx := context.Background()

	if err := svc.HandleUpdate(ctx, bot, update(100, tgID, "/can 70.5")); err != nil {
		t.Fatal(err)
	}
	if bd.logged == nil || bd.logged.WeightKg != 70.5 {
		t.Fatalf("weight not logged, got %+v", bd.logged)
	}
	if got := bot.last(); !strings.Contains(got, "70.5") || !strings.Contains(got, "BMI 22.9") {
		t.Fatalf("reply must confirm weight + BMI, got %q", got)
	}
}

func TestCan_InvalidWeight(t *testing.T) {
	svc, bot, _, _, tgID := setupTracking()
	ctx := context.Background()

	for _, text := range []string{"/can", "/can abc", "/can 500"} {
		if err := svc.HandleUpdate(ctx, bot, update(100, tgID, text)); err != nil {
			t.Fatal(err)
		}
		if got := bot.last(); !strings.Contains(got, "/can <kg>") {
			t.Fatalf("%q must show usage, got %q", text, got)
		}
	}
}

func TestAn_LogsFirstMatch(t *testing.T) {
	svc, bot, _, mn, tgID := setupTracking()
	mn.foods = []*nutrition.FoodResponse{{ID: uuid.New(), Name: "Phở bò", ServingDesc: "1 tô", Kcal: 450}}
	ctx := context.Background()

	if err := svc.HandleUpdate(ctx, bot, update(100, tgID, "/an phở bò 2")); err != nil {
		t.Fatal(err)
	}
	if mn.logged == nil || mn.logged.Quantity != 2 {
		t.Fatalf("meal not logged with qty 2, got %+v", mn.logged)
	}
	if got := bot.last(); !strings.Contains(got, "Phở bò") || !strings.Contains(got, "900") {
		t.Fatalf("reply must confirm dish + kcal, got %q", got)
	}
}

func TestAn_NoMatch(t *testing.T) {
	svc, bot, _, mn, tgID := setupTracking()
	mn.foods = nil
	ctx := context.Background()

	if err := svc.HandleUpdate(ctx, bot, update(100, tgID, "/an mónlạ")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Không tìm thấy") {
		t.Fatalf("must report no match, got %q", got)
	}
}

func TestDailyReport_ReportsSummary(t *testing.T) {
	svc, bot, _, mn, tgID := setupTracking()
	w := 70.5
	mn.summary = &nutrition.SummaryResponse{
		Date: "2026-12-09",
		Targets: nutrition.TargetsResponse{
			KcalTarget: 2000, ProteinG: 100, CarbG: 250, FatG: 65, WaterMlTarget: 2000,
		},
		Kcal: 1100, ProteinG: 60, CarbG: 120, FatG: 40,
		WaterMl: 800, RemainKcal: 900, WeightKg: &w,
	}
	ctx := context.Background()

	if err := svc.HandleUpdate(ctx, bot, update(100, tgID, "/daily-report")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	for _, want := range []string{"Báo cáo ngày 2026-12-09", "1100/2000", "còn 900", "800/2000", "70.5", "chưa ghi món nào"} {
		if !strings.Contains(got, want) {
			t.Fatalf("daily report must contain %q, got %q", want, got)
		}
	}
}

func TestDailyReport_ListsMealsAndWater(t *testing.T) {
	svc, bot, _, mn, tgID := setupTracking()
	mn.summary = &nutrition.SummaryResponse{
		Date:    "2026-12-14",
		Targets: nutrition.TargetsResponse{KcalTarget: 2000, ProteinG: 100, CarbG: 250, FatG: 65, WaterMlTarget: 2000},
		Kcal:    900, WaterMl: 500, RemainKcal: 1100,
	}
	mn.meals = []*nutrition.MealResponse{
		{Name: "Phở bò", Quantity: 2, MealType: nutrition.MealLunch, EatenAt: "2026-12-14T04:00:00Z", Kcal: 900},
	}
	mn.waters = []*nutrition.WaterResponse{
		{AmountMl: 500, LoggedAt: "2026-12-14T01:00:00Z"},
	}
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "/daily-report")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	for _, want := range []string{
		"Bữa ăn (1):", "trưa — Phở bò x2 (~900 kcal)", "lúc 11:00",
		"Nước đã uống (1):", "• 500 ml lúc 08:00",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("daily report must contain %q, got %q", want, got)
		}
	}
}

func TestDailyReport_OldHomnayNoLongerReports(t *testing.T) {
	svc, bot, _, mn, tgID := setupTracking()
	mn.summary = &nutrition.SummaryResponse{Date: "2026-12-14", Targets: nutrition.TargetsResponse{KcalTarget: 2000}}
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "/homnay")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	if strings.Contains(got, "Báo cáo ngày") {
		t.Fatalf("/homnay must no longer trigger the daily report, got %q", got)
	}
}

func TestSplitQty(t *testing.T) {
	q, n := splitQty("phở bò 2")
	if q != "phở bò" || n != 2 {
		t.Fatalf("got %q, %v", q, n)
	}
	q, n = splitQty("phở bò 1,5")
	if q != "phở bò" || n != 1.5 {
		t.Fatalf("comma decimal: got %q, %v", q, n)
	}
	q, n = splitQty("phở bò")
	if q != "phở bò" || n != 1 {
		t.Fatalf("default qty: got %q, %v", q, n)
	}
	q, n = splitQty("2")
	if q != "2" || n != 1 {
		t.Fatalf("single number is query, got %q, %v", q, n)
	}
}

func TestMealTypeByHour(t *testing.T) {
	mk := func(h int) time.Time { return time.Date(2026, 12, 9, h, 0, 0, 0, time.UTC) }
	if got := mealTypeByHour(mk(0)); got != nutrition.MealBreakfast {
		t.Fatalf("0h UTC = 7h VN → breakfast, got %q", got)
	}
	if got := mealTypeByHour(mk(4)); got != nutrition.MealLunch {
		t.Fatalf("4h UTC = 11h VN → lunch, got %q", got)
	}
	if got := mealTypeByHour(mk(12)); got != nutrition.MealDinner {
		t.Fatalf("12h UTC = 19h VN → dinner, got %q", got)
	}
}
