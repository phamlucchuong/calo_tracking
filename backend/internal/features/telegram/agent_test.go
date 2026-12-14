package telegram

import (
	"context"
	"strings"
	"testing"

	"chuongpl/calo-tracking/internal/features/nutrition"

	"github.com/google/uuid"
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
	if !strings.Contains(got, "đéo") && !strings.Contains(got, "/tools") {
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

func TestAgentTodaySummary(t *testing.T) {
	dec := &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolTodaySummary}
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
	for _, want := range []string{"1100/2000", "còn 900", "800/2000", "70.5"} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary must contain %q, got %q", want, got)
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
}
