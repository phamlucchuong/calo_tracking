package telegram

import (
	"context"
	"strconv"
	"strings"
	"time"

	"chuongpl/calo-tracking/internal/features/body"
	"chuongpl/calo-tracking/internal/features/nutrition"

	"github.com/google/uuid"
)

// agent.go: nhánh agent đọc hiểu tin nhắn tự do qua Telegram.
//
// Luồng trong HandleUpdate:
//  1. pre-gate: tin nhắn "/" + khớp lệnh trong bảng commands → nhánh command.
//  2. flow nhiều-turn đang dở dang (login/signup/...) → nhánh flow.
//  3. còn lại (kể cả "/lạ" không khớp lệnh nào) → fall back sang nhánh agent
//     ở đây: hiểu yêu cầu, check scope, tự chọn tool, trả lời.
//
// Scope hệ thống chỉ chấp nhận: món ăn, bữa ăn, calo, cân nặng, dinh dưỡng,
// nước, tập luyện liên quan calo, cách dùng app (login/signup/link/active/
// lệnh). Ngoài phạm vi → từ chối bằng persona, không gọi tool.

// --- Pre-gate ------------------------------------------------------------

// isCommandMessage nhận diện tin nhắn dạng lệnh (mở đầu bằng "/").
func isCommandMessage(text string) bool {
	t := strings.TrimSpace(text)
	return strings.HasPrefix(t, "/")
}

// lookupCommand tra cứu lệnh trong bảng commands (đã bỏ "/" và "@bot",
// so không phân biệt hoa thường).
func lookupCommand(text string) (commandDef, bool) {
	cmd, _ := splitCommand(strings.TrimSpace(text))
	for _, c := range commands {
		if c.name == cmd {
			return c, true
		}
	}
	return commandDef{}, false
}

// isKnownCommand là pre-gate: true khi tin nhắn rơi vào một command hệ
// thống hỗ trợ, false thì caller fall back sang nhánh agent.
func isKnownCommand(text string) bool {
	if !isCommandMessage(text) {
		return false
	}
	_, ok := lookupCommand(text)
	return ok
}

// --- Agent decision ------------------------------------------------------

// Scope hệ thống chấp nhận.
const (
	AgentScopeInScope    = "in_scope"
	AgentScopeOutOfScope = "out_of_scope"
)

// Tool hệ thống mà agent được phép tự chọn.
const (
	AgentToolChat         = "chat"
	AgentToolLogWeight    = "log_weight"
	AgentToolLogMeal      = "log_meal"
	AgentToolLogWater     = "log_water"
	AgentToolTodaySummary = "today_summary"
)

// AgentDecision là kết quả NLU của assistant: tin nhắn có thuộc phạm vi
// hệ thống không, cần tool nào, kèm tham số và bản nháp trả lời.
type AgentDecision struct {
	Scope     string   `json:"scope"`
	Tool      string   `json:"tool"`
	WeightKg  *float64 `json:"weight_kg,omitempty"`
	FoodQuery string   `json:"food_query,omitempty"`
	Quantity  *float64 `json:"quantity,omitempty"`
	WaterMl   *int     `json:"water_ml,omitempty"`
	Reply     string   `json:"reply,omitempty"`
}

// normalize chuẩn hoá decision từ LLM: scope/tool viết thường, fallback về
// chat khi thiếu, cắt khoảng trắng reply.
func (d *AgentDecision) normalize() {
	d.Scope = strings.ToLower(strings.TrimSpace(d.Scope))
	d.Tool = strings.ToLower(strings.TrimSpace(d.Tool))
	d.FoodQuery = strings.TrimSpace(d.FoodQuery)
	d.Reply = strings.TrimSpace(d.Reply)
	if d.Scope != AgentScopeOutOfScope {
		d.Scope = AgentScopeInScope
	}
	switch d.Tool {
	case AgentToolLogWeight, AgentToolLogMeal, AgentToolLogWater, AgentToolTodaySummary, AgentToolChat:
	default:
		d.Tool = AgentToolChat
	}
}

// --- Persona -------------------------------------------------------------

// Persona bạn thân: xưng hô mày-tao, chửi tục, cục súc, không lịch sự.
// Mọi reply từ nhánh agent (chat/tool/out-of-scope) đều dùng giọng này,
// kể cả câu từ chối ngoài phạm vi.
const agentOutOfScopeReply = "Cái đéo gì vậy? Tao chỉ xử lý vụ ăn uống, calo, cân nặng, nước nôi với mấy cái lệnh của app này thôi. Mày hỏi linh tinh thì tao chịu, cút qua chỗ khác mà hỏi. Muốn biết tao làm được gì thì gõ /tools."

const agentLegacyNoAIReply = "Tao đéo hiểu mày nói gì. Gõ /tools mà xem tao làm được gì rồi nhắn lại cho tử tế."
const agentTooLongReply = "Nhắn dài dòng vãi lồn, rút gọn lại coi. Tao lười đọc lắm."

func rudeWeightReply(weight float64, bmi *float64) string {
	msg := "Ghi rồi đấy, mày " + fmtNum(weight) + " kg."
	if bmi != nil {
		msg += " (BMI " + fmtNum(*bmi) + ")"
	}
	return msg + " Nhớ ăn cho tử tế vào, đừng để tao phải chửi."
}

func rudeMealReply(qty float64, serving, name string, kcal float64, label string) string {
	return "Ghi rồi, mày đớp " + fmtNum(qty) + " " + serving + " " + name +
		" (~" + fmtNum(kcal) + " kcal) vào bữa " + label + ". Ăn cho lắm vào rồi than mập, đéo ai cứu được mày đâu."
}

func rudeMealNotFoundReply(query string) string {
	return "Đéo tìm thấy món \"" + query + "\" trong từ điển. Vào app thêm món custom rồi nhắn lại, đừng có bịa món ra."
}

func rudeWaterReply(ml int) string {
	return "Ghi rồi, mày nốc " + strconv.Itoa(ml) + "ml nước. Uống cho đủ vào, đừng để tao phải nhắc."
}

// --- Agent branch --------------------------------------------------------

// handleAgentMessage là nhánh fall back khi pre-gate không khớp command nào:
//  1. gate đăng nhập + kích hoạt (giống lệnh tracking);
//  2. gọi assistant.Decide để hiểu yêu cầu + chọn tool;
//  3. ngoài phạm vi → trả lời từ chối, không gọi tool;
//  4. trong phạm vi → tự thực thi tool rồi trả lời bằng persona.
func (s *service) handleAgentMessage(ctx context.Context, client BotClient, chatID, telegramID int64, text string) error {
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	if s.assistant == nil {
		return client.SendMessage(ctx, chatID, agentLegacyNoAIReply)
	}
	if n := len([]rune(text)); n > maxQuestionRunes {
		return client.SendMessage(ctx, chatID, agentTooLongReply)
	}
	sessionID := "tg:" + strconv.FormatInt(telegramID, 10)
	dec, err := s.assistant.Decide(ctx, sessionID, text)
	if err != nil {
		return err
	}
	if dec == nil {
		return client.SendMessage(ctx, chatID, agentOutOfScopeReply)
	}
	dec.normalize()

	if dec.Scope == AgentScopeOutOfScope {
		if dec.Reply != "" {
			return client.SendMessage(ctx, chatID, dec.Reply)
		}
		return client.SendMessage(ctx, chatID, agentOutOfScopeReply)
	}

	switch dec.Tool {
	case AgentToolLogWeight:
		return s.execAgentLogWeight(ctx, client, chatID, userID, dec)
	case AgentToolLogMeal:
		return s.execAgentLogMeal(ctx, client, chatID, userID, dec)
	case AgentToolLogWater:
		return s.execAgentLogWater(ctx, client, chatID, userID, dec)
	case AgentToolTodaySummary:
		return s.execAgentTodaySummary(ctx, client, chatID, userID)
	default:
		if dec.Reply != "" {
			return client.SendMessage(ctx, chatID, dec.Reply)
		}
		return client.SendMessage(ctx, chatID, agentLegacyNoAIReply)
	}
}

// execAgentLogWeight thực thi tool log_weight từ decision của agent.
func (s *service) execAgentLogWeight(ctx context.Context, client BotClient, chatID int64, userID uuid.UUID, dec *AgentDecision) error {
	w, ok := agentWeight(dec)
	if !ok {
		return client.SendMessage(ctx, chatID, "Cân nặng đâu? Nhắn kiểu \"tao 70.5kg\" hoặc gõ /can <kg>. Ví dụ: /can 70.5. Đừng có nhắn nhảm.")
	}
	if w < 20 || w > 300 {
		return client.SendMessage(ctx, chatID, "Mày bịa à, cân nặng phải từ 20-300kg. Nhắn lại cho tử tế: \"tao 70.5kg\".")
	}
	if s.body == nil {
		return client.SendMessage(ctx, chatID, "Tính năng cân đéo khả dụng lúc này, thử lại sau.")
	}
	src := body.SourceTelegram
	m, err := s.body.Log(ctx, userID, body.LogMeasurementRequest{WeightKg: w, Source: &src})
	if err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, rudeWeightReply(m.WeightKg, m.BMI))
}

func agentWeight(dec *AgentDecision) (float64, bool) {
	if dec == nil || dec.WeightKg == nil {
		return 0, false
	}
	return *dec.WeightKg, true
}

// execAgentLogMeal thực thi tool log_meal: tìm món rồi ghi bữa hiện tại.
func (s *service) execAgentLogMeal(ctx context.Context, client BotClient, chatID int64, userID uuid.UUID, dec *AgentDecision) error {
	query := strings.TrimSpace(dec.FoodQuery)
	qty := 1.0
	if dec.Quantity != nil && *dec.Quantity > 0 && *dec.Quantity <= 20 {
		qty = *dec.Quantity
	}
	if query == "" {
		return client.SendMessage(ctx, chatID, "Mày đớp món gì thì nói tên ra, ví dụ \"tao vừa ăn phở bò\". Đừng có ú ớ.")
	}
	if s.meals == nil {
		return client.SendMessage(ctx, chatID, "Tính năng ghi món đéo khả dụng lúc này, thử lại sau.")
	}
	foods, err := s.meals.ListFoods(ctx, userID, query, 3)
	if err != nil {
		return err
	}
	if len(foods) == 0 {
		return client.SendMessage(ctx, chatID, rudeMealNotFoundReply(query))
	}
	f := foods[0]
	mealType := mealTypeByHour(time.Now())
	m, err := s.meals.LogMeal(ctx, userID, nutrition.LogMealRequest{
		FoodID:   &f.ID,
		Quantity: qty,
		MealType: mealType,
	})
	if err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, rudeMealReply(qty, f.ServingDesc, m.Name, m.Kcal, mealLabel(mealType)))
}

// execAgentLogWater thực thi tool log_water.
func (s *service) execAgentLogWater(ctx context.Context, client BotClient, chatID int64, userID uuid.UUID, dec *AgentDecision) error {
	ml := 0
	if dec.WaterMl != nil {
		ml = *dec.WaterMl
	}
	if ml < 10 || ml > 3000 {
		return client.SendMessage(ctx, chatID, "Uống bao nhiêu ml thì nói rõ ra, ví dụ \"tao vừa uống 500ml\". Từ 10-3000ml thôi, đừng có xạo lồn.")
	}
	if s.meals == nil {
		return client.SendMessage(ctx, chatID, "Tính năng ghi nước đéo khả dụng lúc này, thử lại sau.")
	}
	if _, err := s.meals.LogWater(ctx, userID, nutrition.LogWaterRequest{AmountMl: ml}); err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, rudeWaterReply(ml))
}

// execAgentTodaySummary thực thi tool today_summary: báo cáo hôm nay.
func (s *service) execAgentTodaySummary(ctx context.Context, client BotClient, chatID int64, userID uuid.UUID) error {
	if s.meals == nil {
		return client.SendMessage(ctx, chatID, "Tính năng báo cáo đéo khả dụng lúc này, thử lại sau.")
	}
	sum, err := s.meals.Summary(ctx, userID, time.Now().UTC())
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("Hôm nay (" + sum.Date + "), mày đớp thế này:\n")
	b.WriteString("Calo: " + fmtNum(sum.Kcal) + "/" + fmtNum(sum.Targets.KcalTarget) +
		" kcal (còn " + fmtNum(sum.RemainKcal) + ")\n")
	b.WriteString("Đạm " + fmtNum(sum.ProteinG) + "/" + fmtNum(sum.Targets.ProteinG) + "g" +
		" • Bột " + fmtNum(sum.CarbG) + "/" + fmtNum(sum.Targets.CarbG) + "g" +
		" • Béo " + fmtNum(sum.FatG) + "/" + fmtNum(sum.Targets.FatG) + "g\n")
	b.WriteString("Nước: " + strconv.Itoa(sum.WaterMl) + "/" + strconv.Itoa(sum.Targets.WaterMlTarget) + " ml")
	if sum.WeightKg != nil {
		b.WriteString("\nCân mới nhất: " + fmtNum(*sum.WeightKg) + " kg")
	}
	b.WriteString("\nLiệu mà ăn cho tử tế vào, đừng để tao chửi thêm.")
	return client.SendMessage(ctx, chatID, b.String())
}
