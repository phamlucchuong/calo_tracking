package telegram

import (
	"context"
	"errors"
	"strings"
	"testing"

	"chuongpl/calo-tracking/internal/features/body"
	"chuongpl/calo-tracking/internal/features/nutrition"
	"chuongpl/calo-tracking/internal/features/profile"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// setupAgent dựng service có assistant Decide mock + body/meals fake,
// link sẵn telegramID 777 vào user seed.
func setupAgent(dec *AgentDecision, decideErr error) (*service, *fakeBot, *fakeBodySvc, *fakeNutritionSvc, int64) {
	asst := &fakeAssistant{decide: dec, decideErr: decideErr, related: true}
	svc, _, _, bot, store := setupWithAssistant(asst, "test")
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

func TestAgentOutOfScopeBlocked(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeOutOfScope, Tool: AgentToolChat, Reply: agentOutOfScopeReply}
	svc, bot, bd, mn, tgID := setupAgent(dec, nil)
	ctx := context.Background()
	if err := svc.HandleUpdate(ctx, bot, update(100, tgID, "thời tiết hôm nay thế nào?")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	if !strings.Contains(got, "đéo") && !strings.Contains(got, "/help") {
		t.Fatalf("out of scope must be refused with persona, got %q", got)
	}
	if bd.logged != nil {
		t.Fatal("no weight must be logged for out of scope")
	}
	if mn.logged != nil {
		t.Fatal("no meal must be logged for out of scope")
	}
}

func TestAgentChatInScope(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolChat, Reply: "Phở bò tầm 450 kcal, mày đớp cho lắm vào."}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "1 bát phở bao nhiêu calo?")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); got != dec.Reply {
		t.Fatalf("chat reply must pass through, got %q", got)
	}
}

func TestAgentLogWeight(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogWeight, WeightKg: f64(70.5)}
	svc, bot, bd, _, tgID := setupAgent(dec, nil)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "tao 70.5kg")); err != nil {
		t.Fatal(err)
	}
	if bd.logged == nil || bd.logged.WeightKg != 70.5 {
		t.Fatalf("weight must be logged, got %+v", bd.logged)
	}
	if got := bot.last(); !strings.Contains(got, "70.5") {
		t.Fatalf("reply must confirm weight with persona, got %q", got)
	}
}

func TestAgentLogWeightMissing(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogWeight}
	svc, bot, bd, _, tgID := setupAgent(dec, nil)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "tao tăng cân rồi")); err != nil {
		t.Fatal(err)
	}
	if bd.logged != nil {
		t.Fatal("no weight must be logged without number")
	}
	if got := bot.last(); !strings.Contains(got, "/can") {
		t.Fatalf("must ask for weight with usage, got %q", got)
	}
}

func TestAgentLogMeal(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogMeal, FoodQuery: "phở bò", Quantity: f64(2)}
	svc, bot, _, mn, tgID := setupAgent(dec, nil)
	mn.foods = []*nutrition.FoodResponse{{ID: uuid.New(), Name: "Phở bò", ServingDesc: "1 tô", Kcal: 450}}
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "tao vừa đớp 2 tô phở bò")); err != nil {
		t.Fatal(err)
	}
	if mn.logged == nil || mn.logged.Quantity != 2 {
		t.Fatalf("meal must be logged with qty 2, got %+v", mn.logged)
	}
	if got := bot.last(); !strings.Contains(got, "Phở bò") || !strings.Contains(got, "900") {
		t.Fatalf("reply must confirm dish + kcal with persona, got %q", got)
	}
}

func TestAgentLogMealNotFound(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogMeal, FoodQuery: "mónlạ"}
	svc, bot, _, mn, tgID := setupAgent(dec, nil)
	mn.foods = nil
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "tao vừa ăn mónlạ")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Đéo tìm thấy") {
		t.Fatalf("must report no match with persona, got %q", got)
	}
}

func TestAgentLogWater(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogWater, WaterMl: fi(500)}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "tao vừa uống 500ml")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "500ml") {
		t.Fatalf("reply must confirm water, got %q", got)
	}
}

func TestAgentDailyReport(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolDailyReport}
	svc, bot, _, mn, tgID := setupAgent(dec, nil)
	w := 70.5
	mn.summary = &nutrition.SummaryResponse{
		Date: "2026-12-09",
		Targets: nutrition.TargetsResponse{
			KcalTarget: 2000, ProteinG: 100, CarbG: 250, FatG: 65, WaterMlTarget: 2000,
		},
		Kcal: 1100, ProteinG: 60, CarbG: 120, FatG: 40,
		WaterMl: 800, RemainKcal: 900, WeightKg: &w,
	}
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "hôm nay tao ăn gì rồi")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	for _, want := range []string{"Báo cáo ngày 2026-12-09", "1100/2000", "còn 900", "800/2000", "70.5"} {
		if !strings.Contains(got, want) {
			t.Fatalf("daily report must contain %q, got %q", want, got)
		}
	}
}

func TestAgentUnknownSlashFallsBack(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolChat, Reply: "Tao đây, mày cần gì?"}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "/lạ hoắc")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); got != dec.Reply {
		t.Fatalf("unknown slash must fall back to agent, got %q", got)
	}
}

func TestParseAgentDecision(t *testing.T) {
	dec, err := parseAgentDecision(`{"scope":"in_scope","tool":"log_weight","weight_kg":70.5,"reply":""}`)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Scope != "in_scope" || dec.Tool != "log_weight" || dec.WeightKg == nil || *dec.WeightKg != 70.5 {
		t.Fatalf("bad parse: %+v", dec)
	}
	dec, err = parseAgentDecision("```json\n{\"scope\":\"out_of_scope\",\"tool\":\"chat\",\"reply\":\"cút\"}\n```")
	if err != nil {
		t.Fatal(err)
	}
	if dec.Scope != "out_of_scope" {
		t.Fatalf("code fence parse failed: %+v", dec)
	}
	if _, err := parseAgentDecision("not json"); err == nil {
		t.Fatal("invalid json must error")
	}
}

func TestAgentDecisionNormalize(t *testing.T) {
	dec := &AgentDecision{Scope: " IN_SCOPE ", Tool: "LOG_MEAL", FoodQuery: " phở "}
	dec.normalize()
	if dec.Scope != AgentScopeInScope || dec.Tool != AgentToolLogMeal || dec.FoodQuery != "phở" {
		t.Fatalf("normalize failed: %+v", dec)
	}
	dec = &AgentDecision{Scope: "", Tool: "bịa"}
	dec.normalize()
	if dec.Scope != AgentScopeInScope || dec.Tool != AgentToolChat {
		t.Fatalf("normalize fallback failed: %+v", dec)
	}
	for alias, want := range map[string]string{
		"signup":         AgentToolSignUp,
		"register":       AgentToolSignUp,
		"account_help":   AgentToolSignUpHelp,
		"dailyreport":    AgentToolDailyReport,
		"today_summary":  AgentToolDailyReport,
		"change-email":   AgentToolChangeEmail,
		"changepassword": AgentToolChangePassword,
		"set_goal":       AgentToolUpdateGoal,
		"body_metrics":   AgentToolLogMetrics,
	} {
		d := &AgentDecision{Scope: AgentScopeInScope, Tool: alias}
		d.normalize()
		if d.Tool != want {
			t.Fatalf("alias %q must normalize to %q, got %q", alias, want, d.Tool)
		}
	}
}

// --- account tools ---

// setupAgentUnlinked dựng service có assistant mock nhưng chat chưa liên kết
// tài khoản — dùng để kiểm tra tool tài khoản chạy được trước khi login.
func setupAgentUnlinked(dec *AgentDecision) (*service, *fakeRepo, *fakeBot, *userStore) {
	asst := &fakeAssistant{decide: dec, related: true}
	svc, repo, _, bot, store := setupWithAssistant(asst, "test")
	svc.body = &fakeBodySvc{}
	svc.meals = &fakeNutritionSvc{}
	return svc, repo, bot, store
}

func TestAgentSignUpHelpUnlinked(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolSignUpHelp}
	svc, _, bot, _ := setupAgentUnlinked(dec)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "làm sao tạo tài khoản?")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	if got != agentAccountHelpReply {
		t.Fatalf("sign_up_help must return the canned guidance, got %q", got)
	}
	if !strings.Contains(got, "dễ vcl") || !strings.Contains(got, "/start") {
		t.Fatalf("guidance must keep the persona + /start hint, got %q", got)
	}
}

func TestAgentSignUpStartsFlow(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolSignUp}
	svc, repo, bot, _ := setupAgentUnlinked(dec)
	ctx := context.Background()
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "tao muốn tạo tài khoản")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "tên") {
		t.Fatalf("sign_up must open the flow and ask for name, got %q", got)
	}
	if _, err := repo.GetByTelegramID(ctx, 42); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("no account must exist before the flow completes")
	}
}

func TestAgentSignUpWithCredentialsCreatesAccount(t *testing.T) {
	dec := &AgentDecision{
		Scope: AgentScopeInScope, Tool: AgentToolSignUp,
		Name: "Nam", Email: "nam@example.com", Password: "secret123",
	}
	svc, repo, bot, store := setupAgentUnlinked(dec)
	ctx := context.Background()
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "tạo acc giúp tao")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "thành công") {
		t.Fatalf("sign_up with full credentials must register, got %q", got)
	}
	if _, err := repo.GetByTelegramID(ctx, 42); err != nil {
		t.Fatalf("telegram must be linked to the new account: %v", err)
	}
	store.mu.Lock()
	u := store.byEmail["nam@example.com"]
	store.mu.Unlock()
	if u == nil || u.Name != "Nam" || u.IsActive {
		t.Fatalf("new user must exist and be inactive, got %+v", u)
	}
}

func TestAgentLoginStartsFlow(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogin}
	svc, _, bot, _ := setupAgentUnlinked(dec)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "tao muốn đăng nhập")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "username") {
		t.Fatalf("login must open the flow and ask username, got %q", got)
	}
}

func TestAgentLoginWithCredentials(t *testing.T) {
	dec := &AgentDecision{
		Scope: AgentScopeInScope, Tool: AgentToolLogin,
		Email: "user@example.com", Password: "secret123",
	}
	svc, repo, bot, _ := setupAgentUnlinked(dec)
	ctx := context.Background()
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "đăng nhập giúp tao")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "thành công") {
		t.Fatalf("login with credentials must succeed, got %q", got)
	}
	if _, err := repo.GetByTelegramID(ctx, 42); err != nil {
		t.Fatalf("telegram must be linked after login: %v", err)
	}
}

func TestAgentActiveWithKey(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolActive, Key: "GOOD"}
	svc, repo, bot, store := setupAgentUnlinked(dec)
	ctx := context.Background()
	uid := addInactiveUser(t, store, "inactive-agent@example.com")
	if err := repo.Create(ctx, &TelegramAccount{UserID: uid, TelegramID: 42}); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "kích hoạt key GOOD")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Kích hoạt thành công") {
		t.Fatalf("active tool must activate the account, got %q", got)
	}
}

func TestAgentChangeUsernameInline(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolChangeUsername, Name: "Bin"}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "đổi tên tao thành Bin")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Bin") {
		t.Fatalf("change_username must rename inline, got %q", got)
	}
}

func TestAgentLogoutTool(t *testing.T) {
	asst := &fakeAssistant{decide: &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogout}, related: true}
	svc, repo, _, bot, store := setupWithAssistant(asst, "test")
	ctx := context.Background()
	if err := repo.Create(ctx, &TelegramAccount{UserID: uidOf(store), TelegramID: 42}); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleUpdate(ctx, bot, update(100, 42, "đăng xuất tao đi")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Đã đăng xuất") {
		t.Fatalf("logout tool must log out, got %q", got)
	}
	if _, err := repo.GetByTelegramID(ctx, 42); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("logout must remove the telegram link")
	}
}

func TestAgentHelpAndReadmeTools(t *testing.T) {
	for _, tc := range []struct {
		tool string
		want string
	}{
		{AgentToolHelp, "/daily-report"},
		{AgentToolReadme, "Calo Tracking"},
	} {
		dec := &AgentDecision{Scope: AgentScopeInScope, Tool: tc.tool}
		svc, _, bot, _ := setupAgentUnlinked(dec)
		if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "hướng dẫn tao với")); err != nil {
			t.Fatal(err)
		}
		got := bot.last()
		if !strings.Contains(got, tc.want) {
			t.Fatalf("%s must return %q, got %q", tc.tool, tc.want, got)
		}
		if strings.Contains(got, "/tools") {
			t.Fatalf("%s must not mention removed /tools, got %q", tc.tool, got)
		}
	}
}

func TestAgentDataToolRequiresLogin(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolDailyReport}
	svc, _, bot, _ := setupAgentUnlinked(dec)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, 42, "báo cáo hôm nay")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "đăng nhập") {
		t.Fatalf("data tool must gate on login, got %q", got)
	}
}

// Tool read-only xong trong đúng 1 turn: không mở flow.
func TestAgentReadOnlyToolSingleTurn(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogWeight, WeightKg: f64(70)}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	ctx := context.Background()
	if err := svc.HandleUpdate(ctx, bot, update(100, tgID, "tao 70kg")); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := svc.getFlowState(ctx, 100); ok {
		t.Fatal("read-only tool must not leave a flow open")
	}
}

func TestAgentUpdateProfileStartsFlow(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolUpdateProfile}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	ctx := context.Background()
	if err := svc.HandleUpdate(ctx, bot, update(100, tgID, "cập nhật hồ sơ cho tao")); err != nil {
		t.Fatal(err)
	}
	got := bot.last()
	if !strings.Contains(got, "Bước 1/4") || !strings.Contains(got, "giới tính") {
		t.Fatalf("update_profile must open the 4-step flow, got %q", got)
	}
	st, ok, _ := svc.getFlowState(ctx, 100)
	if !ok || st.Flow != "update-profile" || st.Step != "sex" || st.Turn != 1 {
		t.Fatalf("flow state must start at sex turn 1, got %+v ok=%v", st, ok)
	}
}

func TestAgentUpdateProfileFullFlow(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolUpdateProfile}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	ctx := context.Background()
	fp := svc.profiles.(*fakeProfileSvc)
	fp.resp = &profile.ProfileResponse{Targets: &profile.TargetsResponse{
		CalorieTarget: 2200, ProteinG: 150, CarbG: 220, FatG: 70,
	}}

	steps := []string{"cập nhật hồ sơ cho tao", "nam", "1995-05-01", "70.5", "175"}
	for i, text := range steps {
		if err := svc.HandleUpdate(ctx, bot, update(100, tgID, text)); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	got := bot.last()
	if !strings.Contains(got, "Cập nhật hồ sơ xong") || !strings.Contains(got, "2200") {
		t.Fatalf("profile flow must apply and report targets, got %q", got)
	}
	if fp.upserted == nil || fp.upserted.Sex == nil || *fp.upserted.Sex != "male" ||
		fp.upserted.WeightKg == nil || *fp.upserted.WeightKg != 70.5 ||
		fp.upserted.HeightCm == nil || *fp.upserted.HeightCm != 175 {
		t.Fatalf("profile must be upserted with flow values, got %+v", fp.upserted)
	}
	if _, ok, _ := svc.getFlowState(ctx, 100); ok {
		t.Fatal("profile flow must be cleared after the final turn")
	}
}

func TestAgentUpdateProfileDirect(t *testing.T) {
	dec := &AgentDecision{
		Scope: AgentScopeInScope, Tool: AgentToolUpdateProfile,
		Sex: "male", Birthdate: "1995-05-01", WeightKg: f64(70), HeightCm: f64(175),
	}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	ctx := context.Background()
	if err := svc.HandleUpdate(ctx, bot, update(100, tgID, "tao nam, sinh 1995-05-01, 70kg, 175cm")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Cập nhật hồ sơ xong") {
		t.Fatalf("full profile must apply in one turn, got %q", got)
	}
	if fp := svc.profiles.(*fakeProfileSvc); fp.upserted == nil {
		t.Fatal("profile must be upserted directly")
	}
	if _, ok, _ := svc.getFlowState(ctx, 100); ok {
		t.Fatal("direct profile apply must not open a flow")
	}
}

func TestAgentUpdateProfileRetryAndExit(t *testing.T) {
	asst := &fakeAssistant{
		decide: &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolUpdateProfile},
		exit:   true,
	}
	svc, _, _, bot, store := setupWithAssistant(asst, "test")
	ctx := context.Background()
	if err := svc.repo.Create(ctx, &TelegramAccount{UserID: uidOf(store), TelegramID: 42}); err != nil {
		t.Fatal(err)
	}
	// Mở flow rồi nhập giới tính sai: assistant báo muốn thoát → abort.
	for _, text := range []string{"cập nhật hồ sơ", "không rõ"} {
		if err := svc.HandleUpdate(ctx, bot, update(100, 42, text)); err != nil {
			t.Fatal(err)
		}
	}
	if got := bot.last(); !strings.Contains(got, "dẹp") {
		t.Fatalf("assistant exit must abort profile flow, got %q", got)
	}
	if asst.exitAsked == 0 {
		t.Fatal("assistant must be asked about exit intent")
	}
}

// --- goal & body metrics tools ---

func TestAgentUpdateGoalConfig(t *testing.T) {
	date := "2027-03-01"
	dec := &AgentDecision{
		Scope: AgentScopeInScope, Tool: AgentToolUpdateGoal,
		GoalType: "lose_weight", GoalMode: "training",
		TargetWeightKg: f64(70), GoalTargetDate: date,
		TrainingDaysPerWeek: fi(4), WeeklyRateKg: f64(0.5),
	}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	fp := svc.profiles.(*fakeProfileSvc)
	days := 76
	fp.resp = &profile.ProfileResponse{
		GoalType: profile.GoalLoseWeight, GoalMode: profile.GoalModeTraining,
		TargetWeightKg: f64(70), GoalTargetDate: &date, TrainingDaysPerWeek: 4,
		RemainingKg: f64(10), DaysToTarget: &days, RequiredWeeklyRateKg: f64(0.92),
	}
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "mục tiêu tao là giảm cân, target 70kg trước 2027-03-01, tập 4 buổi/tuần")); err != nil {
		t.Fatal(err)
	}
	req := fp.upserted
	if req == nil || req.GoalType == nil || *req.GoalType != profile.GoalLoseWeight {
		t.Fatalf("goal type must be persisted, got %+v", req)
	}
	if req.GoalMode == nil || *req.GoalMode != profile.GoalModeTraining {
		t.Fatalf("goal mode must be persisted, got %+v", req)
	}
	if req.TargetWeightKg == nil || *req.TargetWeightKg != 70 ||
		req.GoalTargetDate == nil || *req.GoalTargetDate != date ||
		req.TrainingDaysPerWeek == nil || *req.TrainingDaysPerWeek != 4 {
		t.Fatalf("goal detail must be persisted, got %+v", req)
	}
	got := bot.last()
	if !strings.Contains(got, "giảm cân") || !strings.Contains(got, "kèm tập") || !strings.Contains(got, "70kg") {
		t.Fatalf("goal reply must summarise the config, got %q", got)
	}
}

func TestAgentUpdateGoalInvalidType(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolUpdateGoal, GoalType: "gì đó"}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "đặt mục tiêu cho tao")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "giảm cân") || !strings.Contains(got, "bulking") {
		t.Fatalf("unknown goal must list options, got %q", got)
	}
}

func TestAgentUpdateGoalInvalidDate(t *testing.T) {
	dec := &AgentDecision{
		Scope: AgentScopeInScope, Tool: AgentToolUpdateGoal,
		GoalType: "cut", GoalTargetDate: "2020-01-01",
	}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	svc.profiles.(*fakeProfileSvc).upsertErr = profile.ErrInvalidTargetDate
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "siết trước 2020-01-01")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "YYYY-MM-DD") {
		t.Fatalf("invalid target date must be reported, got %q", got)
	}
}

func TestAgentLogBodyMetrics(t *testing.T) {
	dec := &AgentDecision{
		Scope: AgentScopeInScope, Tool: AgentToolLogMetrics,
		WeightKg: f64(70), WaistCm: f64(85), NeckCm: f64(37), ThighCm: f64(55), BicepCm: f64(35),
	}
	svc, bot, bd, _, tgID := setupAgent(dec, nil)
	bd.resp = &body.MeasurementResponse{
		WeightKg: 70, WaistCm: f64(85), NeckCm: f64(37), ThighCm: f64(55), BicepCm: f64(35),
		Derived: &body.DerivedMetrics{
			BodyFatPct: f64(17.7), LeanMassKg: f64(57.6), WaistHeightRatio: f64(0.49),
		},
	}
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "tao 70kg, bụng 85cm, cổ 37cm, đùi 55cm")); err != nil {
		t.Fatal(err)
	}
	if bd.logged == nil || bd.logged.WaistCm == nil || *bd.logged.WaistCm != 85 ||
		bd.logged.NeckCm == nil || *bd.logged.NeckCm != 37 {
		t.Fatalf("metrics must be logged, got %+v", bd.logged)
	}
	got := bot.last()
	for _, want := range []string{"bụng 85cm", "cổ 37cm", "Ước tính ~17.7% mỡ", "khối nạc ~57.6kg"} {
		if !strings.Contains(got, want) {
			t.Fatalf("metrics reply must contain %q, got %q", want, got)
		}
	}
}

func TestAgentLogBodyMetricsUsesLatestWeight(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogMetrics, WaistCm: f64(85)}
	svc, bot, bd, _, tgID := setupAgent(dec, nil)
	bd.latest = &body.MeasurementResponse{WeightKg: 72}
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "bụng tao 85cm")); err != nil {
		t.Fatal(err)
	}
	if bd.logged == nil || bd.logged.WeightKg != 72 {
		t.Fatalf("missing weight must fall back to latest measurement, got %+v", bd.logged)
	}
	if got := bot.last(); !strings.Contains(got, "cân 72kg") {
		t.Fatalf("reply must use the fallback weight, got %q", got)
	}
}

func TestAgentLogBodyMetricsNeedsWeight(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogMetrics, WaistCm: f64(85)}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "bụng tao 85cm")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "Cần cân nặng") {
		t.Fatalf("metrics without any weight must ask for it, got %q", got)
	}
}

func TestAgentLogBodyMetricsNeedsMetric(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolLogMetrics, WeightKg: f64(70)}
	svc, bot, _, _, tgID := setupAgent(dec, nil)
	if err := svc.HandleUpdate(context.Background(), bot, update(100, tgID, "tao 70kg")); err != nil {
		t.Fatal(err)
	}
	if got := bot.last(); !strings.Contains(got, "chưa đưa số đo") {
		t.Fatalf("metrics tool without metrics must ask for measurements, got %q", got)
	}
}
