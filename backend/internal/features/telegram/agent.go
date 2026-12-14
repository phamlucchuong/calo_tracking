package telegram

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"chuongpl/calo-tracking/internal/features/body"
	"chuongpl/calo-tracking/internal/features/nutrition"
	"chuongpl/calo-tracking/internal/features/profile"

	"github.com/google/uuid"
)

// agent.go: nhánh agent đọc hiểu tin nhắn tự do qua Telegram.
//
// Luồng trong HandleUpdate:
//  1. pre-gate: tin nhắn "/" + khớp lệnh trong bảng commands → nhánh command.
//  2. flow nhiều-turn đang dở dang (login/signup/...) → nhánh flow.
//  3. còn lại (kể cả "/lạ" không khớp lệnh nào) → fall back sang nhánh agent
//     ở đây: hiểu yêu cầu, check scope, tự chọn tool (kể cả tool tài khoản
//     như sign_up/login/active/change-*) rồi thực thi như gõ command.
//
// Scope hệ thống chỉ chấp nhận: món ăn, bữa ăn, calo, cân nặng, dinh dưỡng,
// nước, tập luyện liên quan calo, tài khoản và cách dùng app. Ngoài phạm vi
// → từ chối bằng persona, không gọi tool.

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
	// Nhóm dữ liệu (cần đăng nhập + kích hoạt).
	AgentToolChat        = "chat"
	AgentToolLogWeight   = "log_weight"
	AgentToolLogMeal     = "log_meal"
	AgentToolLogWater    = "log_water"
	AgentToolDailyReport = "daily_report"
	AgentToolLogMetrics  = "log_body_metrics"
	AgentToolUpdateGoal  = "update_goal"
	// Nhóm tài khoản / trợ giúp (không cần kích hoạt).
	AgentToolSignUp         = "sign_up"
	AgentToolSignUpHelp     = "sign_up_help"
	AgentToolLogin          = "login"
	AgentToolLink           = "link"
	AgentToolActive         = "active"
	AgentToolLogout         = "logout"
	AgentToolUnlink         = "unlink"
	AgentToolChangeUsername = "change_username"
	AgentToolChangeEmail    = "change_email"
	AgentToolChangePassword = "change_password"
	AgentToolUpdateProfile  = "update_profile"
	AgentToolStart          = "start"
	AgentToolHelp           = "help"
	AgentToolReadme         = "readme"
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
	Name      string   `json:"name,omitempty"`
	Email     string   `json:"email,omitempty"`
	Password  string   `json:"password,omitempty"`
	Key       string   `json:"key,omitempty"`
	Sex       string   `json:"sex,omitempty"`
	Birthdate string   `json:"birthdate,omitempty"`
	HeightCm  *float64 `json:"height_cm,omitempty"`

	// Mục tiêu.
	GoalType            string   `json:"goal_type,omitempty"`
	GoalMode            string   `json:"goal_mode,omitempty"`
	TargetWeightKg      *float64 `json:"target_weight_kg,omitempty"`
	GoalTargetDate      string   `json:"goal_target_date,omitempty"`
	TrainingDaysPerWeek *int     `json:"training_days_per_week,omitempty"`
	WeeklyRateKg        *float64 `json:"weekly_rate_kg,omitempty"`

	// Số đo cơ thể (cm / %).
	NeckCm     *float64 `json:"neck_cm,omitempty"`
	WaistCm    *float64 `json:"waist_cm,omitempty"`
	ChestCm    *float64 `json:"chest_cm,omitempty"`
	HipCm      *float64 `json:"hip_cm,omitempty"`
	ThighCm    *float64 `json:"thigh_cm,omitempty"`
	BicepCm    *float64 `json:"bicep_cm,omitempty"`
	CalfCm     *float64 `json:"calf_cm,omitempty"`
	ForearmCm  *float64 `json:"forearm_cm,omitempty"`
	BodyFatPct *float64 `json:"body_fat_pct,omitempty"`
	MuscleKg   *float64 `json:"muscle_kg,omitempty"`

	Reply string `json:"reply,omitempty"`
}

// normalize chuẩn hoá decision từ LLM: scope/tool viết thường, map alias
// tool về tên chuẩn, fallback chat khi thiếu, cắt khoảng trắng tham số.
func (d *AgentDecision) normalize() {
	d.Scope = strings.ToLower(strings.TrimSpace(d.Scope))
	d.Tool = canonicalAgentTool(strings.ToLower(strings.TrimSpace(d.Tool)))
	d.FoodQuery = strings.TrimSpace(d.FoodQuery)
	d.Name = strings.TrimSpace(d.Name)
	d.Email = strings.TrimSpace(d.Email)
	d.Key = strings.TrimSpace(d.Key)
	d.Sex = strings.TrimSpace(d.Sex)
	d.Birthdate = strings.TrimSpace(d.Birthdate)
	d.GoalType = strings.TrimSpace(d.GoalType)
	d.GoalMode = strings.TrimSpace(d.GoalMode)
	d.GoalTargetDate = strings.TrimSpace(d.GoalTargetDate)
	d.Reply = strings.TrimSpace(d.Reply)
	if d.Scope != AgentScopeOutOfScope {
		d.Scope = AgentScopeInScope
	}
	if !agentToolKnown(d.Tool) {
		d.Tool = AgentToolChat
	}
}

// canonicalAgentTool map các biến thể tên tool LLM hay trả về về tên chuẩn.
func canonicalAgentTool(tool string) string {
	switch tool {
	case AgentToolSignUp, "signup", "sign-up", "register":
		return AgentToolSignUp
	case AgentToolSignUpHelp, "signup_help", "sign-up-help", "account_help", "create_account_help":
		return AgentToolSignUpHelp
	case AgentToolLogWeight, "logweight", "log-weight", "weight":
		return AgentToolLogWeight
	case AgentToolLogMeal, "logmeal", "log-meal", "meal":
		return AgentToolLogMeal
	case AgentToolLogWater, "logwater", "log-water", "water":
		return AgentToolLogWater
	case AgentToolDailyReport, "dailyreport", "daily-report", "report", "today_summary", "homnay":
		return AgentToolDailyReport
	case AgentToolChangeUsername, "changeusername", "change-username":
		return AgentToolChangeUsername
	case AgentToolChangeEmail, "changeemail", "change-email":
		return AgentToolChangeEmail
	case AgentToolChangePassword, "changepassword", "change-password":
		return AgentToolChangePassword
	case AgentToolUpdateProfile, "updateprofile", "update-profile", "profile", "create_profile", "cap_nhat_profile":
		return AgentToolUpdateProfile
	case AgentToolUpdateGoal, "updategoal", "update-goal", "goal", "set_goal", "muc_tieu":
		return AgentToolUpdateGoal
	case AgentToolLogMetrics, "logmetrics", "log-metrics", "body_metrics", "body_measurements", "measurements", "so_do":
		return AgentToolLogMetrics
	}
	return tool
}

func agentToolKnown(tool string) bool {
	switch tool {
	case AgentToolChat, AgentToolLogWeight, AgentToolLogMeal, AgentToolLogWater,
		AgentToolDailyReport, AgentToolSignUp, AgentToolSignUpHelp, AgentToolLogin,
		AgentToolLink, AgentToolActive, AgentToolLogout, AgentToolUnlink,
		AgentToolChangeUsername, AgentToolChangeEmail, AgentToolChangePassword,
		AgentToolUpdateProfile, AgentToolUpdateGoal, AgentToolLogMetrics,
		AgentToolStart, AgentToolHelp, AgentToolReadme:
		return true
	}
	return false
}

// agentToolNeedsActive: các tool đọc/ghi dữ liệu sức khoẻ bắt buộc user đã
// đăng nhập và kích hoạt. Tool tài khoản/trợ giúp tự gate trong handler.

// --- Persona -------------------------------------------------------------

// Persona bạn thân: xưng hô mày-tao, chửi tục, cục súc, không lịch sự.
// Mọi reply từ nhánh agent (chat/tool/out-of-scope) đều dùng giọng này,
// kể cả câu từ chối ngoài phạm vi.
const agentOutOfScopeReply = "Cái đéo gì vậy? Bố m chỉ xử lý vụ ăn uống, calo, cân nặng, nước nôi với mấy cái lệnh của app này thôi. Mày hỏi linh tinh thì bố m chịu, cút qua chỗ khác mà hỏi. Muốn biết bố m làm được gì thì gõ /help. Mày cút."

// agentAccountHelpReply là câu trả lời cố định cho câu hỏi "tạo tài khoản
// thế nào", giữ đúng giọng điệu yêu cầu.
const agentAccountHelpReply = "Muốn tạo acc thì vào chỗ đăng ký, nhập mail với pass rồi bấm cái là xong, dễ vcl mà cũng hỏi à? Hoặc gõ /start rồi làm theo hướng dẫn để tạo tài khoản, dễ vcl mà mày cũng hỏi à? Mày cút."

const agentLegacyNoAIReply = "Tao đéo hiểu mày nói gì. Gõ /help mà xem bố m làm được gì rồi nhắn lại cho tử tế, mày cút."
const agentTooLongReply = "Nhắn dài dòng vãi lồn, rút gọn lại coi. Bố m lười đọc lắm, mày cút."

func rudeWeightReply(weight float64, bmi *float64) string {
	msg := "Ghi rồi đấy, mày " + fmtNum(weight) + " kg."
	if bmi != nil {
		msg += " (BMI " + fmtNum(*bmi) + ")"
	}
	return msg + " Nhớ ăn cho tử tế vào, đừng để bố m phải chửi. Mày cút."
}

func rudeMealReply(qty float64, serving, name string, kcal float64, label string) string {
	return "Ghi rồi, mày đớp " + fmtNum(qty) + " " + serving + " " + name +
		" (~" + fmtNum(kcal) + " kcal) vào bữa " + label + ". Ăn cho lắm vào rồi than mập, đéo ai cứu được mày đâu. Mày cút."
}

func rudeMealNotFoundReply(query string) string {
	return "Đéo tìm thấy món \"" + query + "\" trong từ điển. Vào app thêm món custom rồi nhắn lại, đừng có bịa món ra, mày cút."
}

func rudeWaterReply(ml int) string {
	return "Ghi rồi, mày nốc " + strconv.Itoa(ml) + "ml nước. Uống cho đủ vào, đừng để bố m phải nhắc. Mày cút."
}

// agentCommand dựng câu lệnh để tái dùng handleCommand cho tool tài khoản,
// nhờ vậy text chat và gõ command cho cùng một hành vi.
func agentCommand(name, arg string) string {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return "/" + name
	}
	return "/" + name + " " + arg
}

// --- Agent branch --------------------------------------------------------

// handleAgentMessage là nhánh fall back khi pre-gate không khớp command nào:
//  1. gọi assistant.Decide để hiểu yêu cầu + chọn tool;
//  2. ngoài phạm vi → trả lời từ chối, không gọi tool;
//  3. tool tài khoản/trợ giúp → thực thi ngay như gõ command;
//  4. tool dữ liệu → gate đăng nhập + kích hoạt rồi mới ghi/báo cáo.
func (s *service) handleAgentMessage(ctx context.Context, client BotClient, chatID, telegramID int64, username, text string) error {
	if s.assistant == nil {
		// Không có AI: giữ behavior cũ — gate tài khoản rồi báo chưa hiểu.
		if _, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID); err != nil || !ok {
			return err
		}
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

	// Nhóm tài khoản / trợ giúp: chạy được cả khi chưa đăng nhập.
	switch dec.Tool {
	case AgentToolSignUpHelp:
		return client.SendMessage(ctx, chatID, agentAccountHelpReply)
	case AgentToolStart:
		return s.handleCommand(ctx, client, chatID, telegramID, username, "/start")
	case AgentToolHelp:
		return client.SendMessage(ctx, chatID, helpText)
	case AgentToolReadme:
		return client.SendMessage(ctx, chatID, readmeText)
	case AgentToolSignUp:
		return s.execAgentSignUp(ctx, client, chatID, telegramID, username, dec)
	case AgentToolLogin:
		return s.execAgentLogin(ctx, client, chatID, telegramID, username, dec)
	case AgentToolLink:
		return s.handleCommand(ctx, client, chatID, telegramID, username, agentCommand("link", dec.Key))
	case AgentToolActive:
		return s.handleCommand(ctx, client, chatID, telegramID, username, agentCommand("active", dec.Key))
	case AgentToolLogout:
		return s.handleCommand(ctx, client, chatID, telegramID, username, "/logout")
	case AgentToolUnlink:
		return s.handleCommand(ctx, client, chatID, telegramID, username, "/unlink")
	case AgentToolChangeUsername:
		return s.handleCommand(ctx, client, chatID, telegramID, username, agentCommand("change-username", dec.Name))
	case AgentToolChangeEmail:
		return s.handleCommand(ctx, client, chatID, telegramID, username, agentCommand("change-email", dec.Email))
	case AgentToolChangePassword:
		return s.handleCommand(ctx, client, chatID, telegramID, username, "/change-password")
	}

	// Nhóm dữ liệu: bắt buộc đăng nhập + kích hoạt.
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	switch dec.Tool {
	case AgentToolLogWeight:
		return s.execAgentLogWeight(ctx, client, chatID, userID, dec)
	case AgentToolLogMeal:
		return s.execAgentLogMeal(ctx, client, chatID, userID, dec)
	case AgentToolLogWater:
		return s.execAgentLogWater(ctx, client, chatID, userID, dec)
	case AgentToolDailyReport:
		return s.execAgentDailyReport(ctx, client, chatID, userID)
	case AgentToolUpdateProfile:
		return s.execAgentUpdateProfile(ctx, client, chatID, telegramID, dec)
	case AgentToolUpdateGoal:
		return s.execAgentUpdateGoal(ctx, client, chatID, userID, dec)
	case AgentToolLogMetrics:
		return s.execAgentLogMetrics(ctx, client, chatID, userID, dec)
	default:
		if dec.Reply != "" {
			return client.SendMessage(ctx, chatID, dec.Reply)
		}
		return client.SendMessage(ctx, chatID, agentLegacyNoAIReply)
	}
}

// execAgentSignUp chạy tool sign_up: đủ name+email+password thì tạo luôn,
// thiếu thì mở flow /sign-up tại field đầu tiên còn thiếu (giữ dữ liệu đã có).
func (s *service) execAgentSignUp(ctx context.Context, client BotClient, chatID, telegramID int64, username string, dec *AgentDecision) error {
	name := strings.TrimSpace(dec.Name)
	email := strings.TrimSpace(dec.Email)
	if done, err := s.alreadyLinked(ctx, client, chatID, telegramID); err != nil || done {
		return err
	}
	if name != "" && validEmail(email) && len(dec.Password) >= minPasswordLength {
		return s.finishSignup(ctx, client, chatID, telegramID, username, name, email, dec.Password)
	}
	st := flowState{Flow: "signup", Name: name}
	if validEmail(email) {
		st.Email = email
	}
	return s.startSignupAt(ctx, client, chatID, st)
}

// execAgentLogin chạy tool login: có email+password thì đăng nhập luôn,
// thiếu thì mở flow /login hỏi từng bước.
func (s *service) execAgentLogin(ctx context.Context, client BotClient, chatID, telegramID int64, username string, dec *AgentDecision) error {
	email := strings.TrimSpace(dec.Email)
	if email != "" && dec.Password != "" {
		if done, err := s.alreadyLinked(ctx, client, chatID, telegramID); err != nil || done {
			return err
		}
		return s.finishLogin(ctx, client, chatID, telegramID, username, email, dec.Password)
	}
	return s.startLogin(ctx, client, chatID, telegramID)
}

// execAgentLogWeight thực thi tool log_weight từ decision của agent.
func (s *service) execAgentLogWeight(ctx context.Context, client BotClient, chatID int64, userID uuid.UUID, dec *AgentDecision) error {
	w, ok := agentWeight(dec)
	if !ok {
		return client.SendMessage(ctx, chatID, "Cân nặng đâu? Nhắn kiểu \"tao 70.5kg\" hoặc gõ /can <kg>. Ví dụ: /can 70.5. Đừng có nhắn nhảm, thằng em.")
	}
	if w < 20 || w > 300 {
		return client.SendMessage(ctx, chatID, "Mày bịa à, cân nặng phải từ 20-300kg. Nhắn lại cho tử tế: \"tao 70.5kg\". Mày cút.")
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
		return client.SendMessage(ctx, chatID, "Mày đớp món gì thì nói tên ra, ví dụ \"tao vừa ăn phở bò\". Đừng có ú ớ, mày cút.")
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
		return client.SendMessage(ctx, chatID, "Uống bao nhiêu ml thì nói rõ ra, ví dụ \"tao vừa uống 500ml\". Từ 10-3000ml thôi, đừng có xạo lồn, nhóc ác.")
	}
	if s.meals == nil {
		return client.SendMessage(ctx, chatID, "Tính năng ghi nước đéo khả dụng lúc này, thử lại sau.")
	}
	if _, err := s.meals.LogWater(ctx, userID, nutrition.LogWaterRequest{AmountMl: ml}); err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, rudeWaterReply(ml))
}

// execAgentDailyReport thực thi tool daily_report: báo cáo đầy đủ trong ngày.
func (s *service) execAgentDailyReport(ctx context.Context, client BotClient, chatID int64, userID uuid.UUID) error {
	text, err := s.buildDailyReport(ctx, userID)
	if err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, text+"\n\nNhìn cái bảng đó mà tự sửa đi, đừng để bố m nhắc. Mày cút.")
}

// execAgentUpdateProfile thực thi tool update_profile: field nào agent đã
// bắt được thì dùng, còn thiếu thì mở flow 4 turn (giới tính → ngày sinh →
// cân → cao) với retry/exit như các flow khác.
func (s *service) execAgentUpdateProfile(ctx context.Context, client BotClient, chatID, telegramID int64, dec *AgentDecision) error {
	if s.profiles == nil {
		return client.SendMessage(ctx, chatID, "Tính năng hồ sơ đéo khả dụng lúc này, thử lại sau. Mày cút.")
	}
	st := flowState{Flow: "update-profile"}
	if sex, ok := parseSex(dec.Sex); ok {
		st.Sex = sex
	}
	if bd, err := parseBirthdate(dec.Birthdate); err == nil {
		st.Birthdate = bd
	}
	if dec.WeightKg != nil && *dec.WeightKg >= 20 && *dec.WeightKg <= 300 {
		st.WeightKg = dec.WeightKg
	}
	if dec.HeightCm != nil && *dec.HeightCm >= 100 && *dec.HeightCm <= 250 {
		st.HeightCm = dec.HeightCm
	}
	if st.Sex != "" && st.Birthdate != "" && st.WeightKg != nil && st.HeightCm != nil {
		return s.applyProfile(ctx, client, chatID, telegramID, st)
	}
	st = profileNextStep(st)
	return s.advanceFlow(ctx, client, chatID, st, profilePrompt(st))
}

// --- Goal & body metrics tools ------------------------------------------

func canonicalGoalType(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case profile.GoalLoseWeight, "lose", "lose-weight", "weight_loss", "giam_can", "giảm cân":
		return profile.GoalLoseWeight, true
	case profile.GoalCut, "siết", "siet", "fat_loss":
		return profile.GoalCut, true
	case profile.GoalMaintain, "duy trì", "duy tri", "maintain_weight":
		return profile.GoalMaintain, true
	case profile.GoalGain, "tăng cân", "tang can", "gain_weight":
		return profile.GoalGain, true
	case profile.GoalBulk, "bulking", "tăng cơ", "tang co":
		return profile.GoalBulk, true
	}
	return "", false
}

func canonicalGoalMode(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case profile.GoalModeTraining, "tap", "tập", "workout", "gym":
		return profile.GoalModeTraining, true
	case profile.GoalModeWeightOnly, "weight-only", "chi_can", "chỉ cân":
		return profile.GoalModeWeightOnly, true
	}
	return "", false
}

func goalLabel(goal string) string {
	switch goal {
	case profile.GoalLoseWeight:
		return "giảm cân"
	case profile.GoalCut:
		return "siết"
	case profile.GoalGain:
		return "tăng cân"
	case profile.GoalBulk:
		return "bulking"
	default:
		return "duy trì"
	}
}

// execAgentUpdateGoal thực thi tool update_goal: ghi cấu hình mục tiêu vào
// hồ sơ (gộp profile vì nó lái calorie/macro targets).
func (s *service) execAgentUpdateGoal(ctx context.Context, client BotClient, chatID int64, userID uuid.UUID, dec *AgentDecision) error {
	if s.profiles == nil {
		return client.SendMessage(ctx, chatID, "Tính năng mục tiêu đéo khả dụng lúc này, thử lại sau.")
	}
	goal, ok := canonicalGoalType(dec.GoalType)
	if !ok {
		return client.SendMessage(ctx, chatID, "Mục tiêu đéo rõ. Chọn một cái: giảm cân, siết, duy trì, tăng cân, bulking. Nhắn lại kiểu \"mục tiêu tao là giảm cân, target 70kg trước 2027-03-01, tập 4 buổi/tuần\", đừng có ú ớ.")
	}
	req := profile.UpdateProfileRequest{GoalType: &goal}
	if mode, ok := canonicalGoalMode(dec.GoalMode); ok {
		req.GoalMode = &mode
	}
	if dec.TargetWeightKg != nil {
		req.TargetWeightKg = dec.TargetWeightKg
	}
	if dec.GoalTargetDate != "" {
		req.GoalTargetDate = &dec.GoalTargetDate
	}
	if dec.TrainingDaysPerWeek != nil {
		req.TrainingDaysPerWeek = dec.TrainingDaysPerWeek
	}
	if dec.WeeklyRateKg != nil {
		req.WeeklyRateKg = dec.WeeklyRateKg
	}
	p, err := s.profiles.Upsert(ctx, userID, req)
	if err != nil {
		if errors.Is(err, profile.ErrInvalidTargetDate) {
			return client.SendMessage(ctx, chatID, "Ngày hoàn thành phải từ hôm nay trở đi, định dạng YYYY-MM-DD. Nhắn lại tử tế, mày cút.")
		}
		s.log.Error("telegram update goal failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Cập nhật mục tiêu thất bại: lỗi hệ thống, thử lại sau. Đéo phải tại mày, đừng có khóc.")
	}
	return client.SendMessage(ctx, chatID, goalReply(p))
}

func goalReply(p *profile.ProfileResponse) string {
	var b strings.Builder
	b.WriteString("Mục tiêu của mày: " + goalLabel(p.GoalType))
	if p.GoalMode == profile.GoalModeTraining {
		b.WriteString(", kèm tập")
		if p.TrainingDaysPerWeek > 0 {
			b.WriteString(" " + strconv.Itoa(p.TrainingDaysPerWeek) + " buổi/tuần")
		}
	} else {
		b.WriteString(", chỉ theo dõi cân nặng")
	}
	if p.TargetWeightKg != nil {
		b.WriteString(", target " + fmtNum(*p.TargetWeightKg) + "kg")
	}
	if p.GoalTargetDate != nil {
		b.WriteString(" trước " + *p.GoalTargetDate)
	}
	b.WriteString(".")
	if p.GoalReached {
		b.WriteString(" Mục tiêu xong rồi, đừng có lười.")
	} else if p.RemainingKg != nil {
		b.WriteString(" Còn " + fmtNum(*p.RemainingKg) + "kg")
		if p.DaysToTarget != nil {
			b.WriteString(" trong " + strconv.Itoa(*p.DaysToTarget) + " ngày")
		}
		if p.RequiredWeeklyRateKg != nil {
			b.WriteString(", cần ~" + fmtNum(*p.RequiredWeeklyRateKg) + "kg/tuần")
		}
		b.WriteString(".")
	}
	return b.String()
}

func inRange(v *float64, min, max float64) bool {
	return v == nil || (*v >= min && *v <= max)
}

// execAgentLogMetrics thực thi tool log_body_metrics: ghi vòng đo + %mỡ/cơ.
// Nếu user không nói cân, lấy cân ở lần đo gần nhất.
func (s *service) execAgentLogMetrics(ctx context.Context, client BotClient, chatID int64, userID uuid.UUID, dec *AgentDecision) error {
	if s.body == nil {
		return client.SendMessage(ctx, chatID, "Tính năng số đo đéo khả dụng lúc này, thử lại sau.")
	}
	hasMetric := dec.NeckCm != nil || dec.WaistCm != nil || dec.ChestCm != nil || dec.HipCm != nil ||
		dec.ThighCm != nil || dec.BicepCm != nil || dec.CalfCm != nil || dec.ForearmCm != nil ||
		dec.BodyFatPct != nil || dec.MuscleKg != nil
	if !hasMetric {
		return client.SendMessage(ctx, chatID, "Mày chưa đưa số đo nào. Nhắn kiểu \"tao 70kg, bụng 85cm, cổ 37cm, đùi 55cm\", mày cút.")
	}
	if !inRange(dec.NeckCm, 10, 100) || !inRange(dec.WaistCm, 20, 250) ||
		!inRange(dec.ChestCm, 20, 250) || !inRange(dec.HipCm, 20, 250) ||
		!inRange(dec.ThighCm, 20, 150) || !inRange(dec.BicepCm, 10, 100) ||
		!inRange(dec.CalfCm, 15, 100) || !inRange(dec.ForearmCm, 10, 80) ||
		!inRange(dec.BodyFatPct, 2, 70) || !inRange(dec.MuscleKg, 0, 200) {
		return client.SendMessage(ctx, chatID, "Số đo có cái vô lý rồi, kiểm tra lại đơn vị (cm/kg/%). Đừng có xạo lồn, nhóc ác.")
	}

	weight := 0.0
	if dec.WeightKg != nil {
		weight = *dec.WeightKg
	}
	if weight < 20 || weight > 300 {
		if m, err := s.body.Latest(ctx, userID); err == nil {
			weight = m.WeightKg
		}
	}
	if weight < 20 || weight > 300 {
		return client.SendMessage(ctx, chatID, "Cần cân nặng để ghi số đo (20-300kg). Nhắn kèm cân, ví dụ \"tao 70kg, bụng 85cm, cổ 37cm\", đừng có lười.")
	}

	src := body.SourceTelegram
	m, err := s.body.Log(ctx, userID, body.LogMeasurementRequest{
		WeightKg:   weight,
		NeckCm:     dec.NeckCm,
		WaistCm:    dec.WaistCm,
		ChestCm:    dec.ChestCm,
		HipCm:      dec.HipCm,
		ThighCm:    dec.ThighCm,
		BicepCm:    dec.BicepCm,
		CalfCm:     dec.CalfCm,
		ForearmCm:  dec.ForearmCm,
		BodyFatPct: dec.BodyFatPct,
		MuscleKg:   dec.MuscleKg,
		Source:     &src,
	})
	if err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, metricsReply(m))
}

func metricsReply(m *body.MeasurementResponse) string {
	var parts []string
	add := func(label string, v *float64, unit string) {
		if v != nil {
			parts = append(parts, label+" "+fmtNum(*v)+unit)
		}
	}
	add("cổ", m.NeckCm, "cm")
	add("bụng", m.WaistCm, "cm")
	add("ngực", m.ChestCm, "cm")
	add("mông", m.HipCm, "cm")
	add("đùi", m.ThighCm, "cm")
	add("bắp tay", m.BicepCm, "cm")
	add("bắp chân", m.CalfCm, "cm")
	add("cẳng tay", m.ForearmCm, "cm")
	add("%mỡ", m.BodyFatPct, "%")
	add("cơ", m.MuscleKg, "kg")

	var b strings.Builder
	b.WriteString("Ghi số đo xong (cân " + fmtNum(m.WeightKg) + "kg): ")
	b.WriteString(strings.Join(parts, ", ") + ".")
	if d := m.Derived; d != nil {
		if d.BodyFatPct != nil {
			b.WriteString(" Ước tính ~" + fmtNum(*d.BodyFatPct) + "% mỡ")
			if d.LeanMassKg != nil {
				b.WriteString(", khối nạc ~" + fmtNum(*d.LeanMassKg) + "kg")
			}
			b.WriteString(".")
		}
		if d.WaistHeightRatio != nil {
			b.WriteString(" WHtR " + fmtNum(*d.WaistHeightRatio) + ".")
		}
	}
	b.WriteString(" Theo dõi tiếp đi, đừng có bỏ giữa chừng. Mày cút.")
	return b.String()
}
