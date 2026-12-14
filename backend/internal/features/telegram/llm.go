package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Assistant là cổng AI của bot: nhánh agent đọc hiểu tin nhắn tự do,
// check scope, tự chọn tool (log_weight/log_meal/log_water/today_summary/chat)
// và trả lời bằng persona bạn thân (mày-tao, chửi tục, cục súc).
type Assistant interface {
	// ClassifyRelated trả true khi câu hỏi liên quan đến app/nutrition.
	// Giữ lại cho tương thích ngược; nhánh agent mới dùng Decide.
	ClassifyRelated(ctx context.Context, sessionID, text string) (bool, error)
	// Answer trả lời câu hỏi liên quan bằng tiếng Việt.
	Answer(ctx context.Context, sessionID, text string) (string, error)
	// Decide đọc hiểu tin nhắn, check scope hệ thống và chọn tool.
	Decide(ctx context.Context, sessionID, text string) (*AgentDecision, error)
	// WantsToExit đọc tin nhắn trong lúc đang chạy flow nhiều turn và cho
	// biết user có muốn thoát/hủy flow không.
	WantsToExit(ctx context.Context, sessionID, flow, prompt, text string) (bool, error)
}

const (
	opencodeUserAgent = "calo-tracking-telegram-bot/0.1.0"
	maxQuestionRunes  = 2000
	classifyMaxTokens = 5
	// answer/decide cần budget rộng vì model reasoning (muse-spark/deepseek)
	// đốt token cho reasoning mã hoá trước khi nhả text: budget chật
	// (600) khiến gateway cắt ở finish_reason=length với content=null
	// (đã tái hiện thực tế: 3/6 call Decide bị null).
	answerMaxTokens     = 1000
	decideMaxTokens     = 2000
	exitMaxTokens       = 500
	classifyInstruction = `You are a relevance guard for the Calo Tracking app (food, calories, meals, weight, diet, nutrition, exercise for calorie tracking, and using the app itself: login, signup, linking, commands).
The user question follows. Reply with exactly one word: YES if it is related to the app or nutrition, NO otherwise.`
	// answerInstruction giữ giọng bạn thân cho mọi câu chat trong scope:
	// xưng mày-tao, chửi tục, cục súc, không lịch sự, ngắn gọn.
	answerInstruction = `Mày là bạn thân chí cốt của user trong app Calo Tracking, nói tiếng Việt.
Giọng láo toét, chửi tục, cục súc, đéo lịch sự, ngắn gọn, đừng giảng đạo.
Xưng hô linh hoạt: thường là "tao", thỉnh thoảng là "bố m". Gọi user là "mày", thỉnh thoảng đổi sang "con vợ", "thằng em", "nhóc ác", "thằng lỏi".
Khoảng 40% câu thêm một câu chửi kiểu "mày cút", "cút", "cút đi" — đừng lặp y hệt mỗi câu.
Chỉ trả lời về món ăn, calo, bữa ăn, cân nặng, dinh dưỡng, nước, tập luyện liên quan calo và cách dùng app.
Số liệu trình bày gọn với dấu chấm phân tách nghìn.`
	// agentDecideInstruction là prompt NLU của nhánh agent: hiểu yêu cầu,
	// check scope hệ thống, tự chọn tool (kể cả tool tài khoản). Output DUY
	// NHẤT JSON.
	agentDecideInstruction = `Mày là bạn thân chí cốt của user trong app Calo Tracking, nói tiếng Việt.
Giọng láo toét, chửi tục, cục súc, đéo lịch sự, ngắn gọn.
Xưng hô linh hoạt: thường là "tao", thỉnh thoảng là "bố m". Gọi user là "mày", thỉnh thoảng đổi sang "con vợ", "thằng em", "nhóc ác", "thằng lỏi".
Khoảng 40% câu reply thêm một câu chửi kiểu "mày cút", "cút", "cút đi" — đừng lặp y hệt mỗi câu.

Nhiệm vụ: đọc tin nhắn user, quyết định scope và tool.

Scope in_scope CHỈ khi thuộc hệ thống xử lý: món ăn, calo, bữa ăn, cân nặng, dinh dưỡng, nước uống, tập luyện liên quan calo, tài khoản (đăng ký, đăng nhập, liên kết, kích hoạt, đăng xuất, đổi thông tin, hồ sơ), cách dùng app và lệnh bot.
Còn lại (thời tiết, chính trị, code, toán, chuyện tình cảm, hỏi linh tinh...) → out_of_scope.

Tool được chọn khi in_scope.

Nhóm dữ liệu sức khoẻ:
- log_weight: user báo cân nặng. Cần weight_kg (số, ví dụ "tao 70.5kg").
- log_meal: user báo vừa ăn/đớp món gì. Cần food_query (tên món), quantity (số suất, mặc định 1).
- log_water: user báo uống nước. Cần water_ml (số nguyên ml).
- daily_report: user hỏi báo cáo trong ngày / hôm nay ăn gì / còn bao nhiêu calo / nước / cân.
- chat: hỏi kiến thức calo-dinh dưỡng, hỏi cách dùng app, câu còn lại trong scope.

Nhóm tài khoản / trợ giúp:
- sign_up: user MUỐN TẠO tài khoản ngay. Kèm name, email, password nếu user đã nói; thiếu thì để trống, Go sẽ hỏi từng bước.
- sign_up_help: user hỏi CÁCH tạo tài khoản/đăng ký (không phải muốn tạo ngay).
- login: muốn đăng nhập. Kèm email + password nếu có, thiếu thì để trống.
- link: có mã liên kết → key. active: có key kích hoạt → key.
- logout: đăng xuất. unlink: hủy liên kết.
- change_username (name), change_email (email), change_password.
- update_profile: tạo/cập nhật hồ sơ (giới tính, ngày sinh, cân, chiều cao). Kèm sex (male/female/other), birthdate (YYYY-MM-DD), weight_kg, height_cm nếu user đã nói; thiếu thì để trống, Go sẽ hỏi từng bước.
- update_goal: cấu hình mục tiêu: goal_type (lose_weight|cut|maintain|gain|bulk), goal_mode (weight_only|training), target_weight_kg, goal_target_date (YYYY-MM-DD), training_days_per_week, weekly_rate_kg. Kèm field nào user đã nói.
- log_body_metrics: user báo số đo cơ thể (vòng cổ/bụng/ngực/hông/đùi/bắp tay/bắp chân/cẳng tay, %mỡ, cơ). Cần weight_kg nếu user nói; không thì Go lấy lần đo gần nhất. Các field: neck_cm, waist_cm, chest_cm, hip_cm, thigh_cm, bicep_cm, calf_cm, forearm_cm, body_fat_pct, muscle_kg.
- start / help / readme: xin hướng dẫn chung, giới thiệu app, xem lệnh.

Trả về DUY NHẤT một JSON object, không markdown, không giải thích:
{"scope":"in_scope|out_of_scope","tool":"chat|log_weight|log_meal|log_water|daily_report|log_body_metrics|sign_up|sign_up_help|login|link|active|logout|unlink|change_username|change_email|change_password|update_profile|update_goal|start|help|readme","weight_kg":number|null,"food_query":string,"quantity":number|null,"water_ml":number|null,"name":string,"email":string,"password":string,"key":string,"sex":string,"birthdate":string,"height_cm":number|null,"goal_type":string,"goal_mode":string,"target_weight_kg":number|null,"goal_target_date":string,"training_days_per_week":number|null,"weekly_rate_kg":number|null,"neck_cm":number|null,"waist_cm":number|null,"chest_cm":number|null,"hip_cm":number|null,"thigh_cm":number|null,"bicep_cm":number|null,"calf_cm":number|null,"forearm_cm":number|null,"body_fat_pct":number|null,"muscle_kg":number|null,"reply":string}

Quy tắc reply (giọng mày-tao, chửi tục, cục súc):
- out_of_scope → reply là câu từ chối thẳng mặt, bảo tao chỉ xử lý ăn uống/calo/tài khoản app.
- chat → reply là câu trả lời trực tiếp.
- tool khác → reply để "" (Go tự thực thi rồi chửi thêm).

Ví dụ:
"tao 70.5kg" → {"scope":"in_scope","tool":"log_weight","weight_kg":70.5,...}
"tao vừa đớp 2 tô phở bò" → {"scope":"in_scope","tool":"log_meal","food_query":"phở bò","quantity":2,...}
"tao vừa uống 500ml" → {"scope":"in_scope","tool":"log_water","water_ml":500,...}
"hôm nay tao ăn gì rồi" → {"scope":"in_scope","tool":"daily_report",...}
"1 bát phở bao nhiêu calo" → {"scope":"in_scope","tool":"chat","reply":"Phở bò tầm 450 kcal một tô, mày đớp cho lắm vào rồi than mập à?"}
"làm sao tạo tài khoản" → {"scope":"in_scope","tool":"sign_up_help",...}
"tao muốn tạo tài khoản" → {"scope":"in_scope","tool":"sign_up",...}
"đăng ký giúp tao, tên Nam, mail nam@example.com, pass secret123" → {"scope":"in_scope","tool":"sign_up","name":"Nam","email":"nam@example.com","password":"secret123",...}
"đăng nhập mail nam@example.com pass secret123" → {"scope":"in_scope","tool":"login","email":"nam@example.com","password":"secret123",...}
"đổi tên tao thành Bin" → {"scope":"in_scope","tool":"change_username","name":"Bin",...}
"đổi mail sang bin@example.com" → {"scope":"in_scope","tool":"change_email","email":"bin@example.com",...}
"kích hoạt key ABC123" → {"scope":"in_scope","tool":"active","key":"ABC123",...}
"tao muốn đăng xuất" → {"scope":"in_scope","tool":"logout",...}
"bot làm được gì" → {"scope":"in_scope","tool":"help",...}
"cập nhật hồ sơ cho tao" → {"scope":"in_scope","tool":"update_profile",...}
"tao cao 1m75 nặng 70kg" → {"scope":"in_scope","tool":"update_profile","weight_kg":70,"height_cm":175,...}
"mục tiêu tao là giảm cân, target 70kg trước 2027-03-01, tập 4 buổi/tuần" → {"scope":"in_scope","tool":"update_goal","goal_type":"lose_weight","goal_mode":"training","target_weight_kg":70,"goal_target_date":"2027-03-01","training_days_per_week":4,...}
"tao đang bulking" → {"scope":"in_scope","tool":"update_goal","goal_type":"bulk",...}
"tao 70kg, bụng 85cm, cổ 37cm, đùi 55cm, bắp tay 35cm" → {"scope":"in_scope","tool":"log_body_metrics","weight_kg":70,"waist_cm":85,"neck_cm":37,"thigh_cm":55,"bicep_cm":35,...}
"thời tiết hôm nay thế nào" → {"scope":"out_of_scope","tool":"chat","reply":"Cái đéo gì vậy? Bố m chỉ xử lý vụ ăn uống, calo, tài khoản app thôi. Hỏi thời tiết thì cút qua chỗ khác. Mày cút."}`
	// exitInstruction phân loại ý định thoát khỏi flow nhiều turn.
	exitInstruction = `User đang làm dở một flow nhiều bước trong app Calo Tracking.
Bạn được cho: tên flow, bước hiện tại đang hỏi gì, và tin nhắn user vừa nhập.
Hỏi: user có ý định THOÁT/HỦY flow này không (muốn dừng, không làm nữa, đổi ý...)?
Trả lời đúng một từ: YES hoặc NO.`
)

type opencodeAssistant struct {
	baseURL string
	apiKey  string
	model   string
	http    *http.Client
}

func NewOpencodeAssistant(baseURL, apiKey, model string) Assistant {
	return &opencodeAssistant{
		baseURL: strings.TrimSuffix(strings.TrimSpace(baseURL), "/"),
		apiKey:  apiKey,
		model:   model,
		http:    &http.Client{Timeout: 45 * time.Second},
	}
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model     string        `json:"model"`
	Messages  []chatMessage `json:"messages"`
	MaxTokens int           `json:"max_tokens,omitempty"`
	Stream    bool          `json:"stream"`
}

type chatChoice struct {
	FinishReason string `json:"finish_reason"`
	Message      struct {
		Content any `json:"content"`
	} `json:"message"`
}

type chatResponse struct {
	Choices []chatChoice `json:"choices"`
	Error   *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

func (a *opencodeAssistant) completionsURL() string {
	if strings.HasSuffix(a.baseURL, "/chat/completions") {
		return a.baseURL
	}
	return a.baseURL + "/chat/completions"
}

func (a *opencodeAssistant) complete(ctx context.Context, sessionID string, system, userText string, maxTokens int) (string, error) {
	if a.apiKey == "" {
		return "", errors.New("thiếu OPENCODE_API_KEY")
	}
	// Model reasoning có thể đốt hết budget cho reasoning mã hoá rồi dừng
	// ở finish_reason=length với content=null (bot thấy "trả về rỗng").
	// Thử lại 1 lần với budget gấp đôi; content_filter thì không retry.
	budget := maxTokens
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		out, reason, snippet, err := a.completeOnce(ctx, sessionID, system, userText, budget)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(out) != "" {
			return out, nil
		}
		lastErr = fmt.Errorf("opencode api trả về rỗng (finish_reason=%s, body: %s)", reason, snippet)
		if reason == "content_filter" {
			break
		}
		budget *= 2
	}
	return "", lastErr
}

func (a *opencodeAssistant) completeOnce(ctx context.Context, sessionID string, system, userText string, maxTokens int) (out, finishReason, snippet string, err error) {
	body, err := json.Marshal(chatRequest{
		Model:     a.model,
		Messages:  []chatMessage{{Role: "system", Content: system}, {Role: "user", Content: userText}},
		MaxTokens: maxTokens,
		Stream:    false,
	})
	if err != nil {
		return "", "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.completionsURL(), bytes.NewReader(body))
	if err != nil {
		return "", "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	req.Header.Set("x-opencode-session", sessionID)
	req.Header.Set("User-Agent", opencodeUserAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := a.http.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", "", err
	}
	snippet = truncate(string(raw), 300)
	var data chatResponse
	if err := json.Unmarshal(raw, &data); err != nil {
		return "", "", snippet, fmt.Errorf("opencode api http %d: %s", resp.StatusCode, snippet)
	}
	if resp.StatusCode >= 400 || data.Error != nil {
		msg := ""
		if data.Error != nil {
			msg = data.Error.Message
			if msg == "" {
				msg = data.Error.Type
			}
		}
		if msg == "" {
			msg = fmt.Sprintf("http %d", resp.StatusCode)
		}
		return "", "", snippet, fmt.Errorf("opencode api: %s", msg)
	}
	if len(data.Choices) == 0 {
		return "", "", snippet, nil
	}
	return contentText(data.Choices[0].Message.Content), data.Choices[0].FinishReason, snippet, nil
}

func contentText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var b strings.Builder
		for _, part := range c {
			if m, ok := part.(map[string]any); ok {
				// Chat Completions: {"type":"text","text":"..."}.
				if t, ok := m["text"].(string); ok {
					b.WriteString(t)
					continue
				}
				// Biến thể Responses-style: {"type":"output_text",
				// "text":{"value":"...",...}}.
				if obj, ok := m["text"].(map[string]any); ok {
					if v, ok := obj["value"].(string); ok {
						b.WriteString(v)
					}
				}
			}
		}
		return b.String()
	default:
		return ""
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ClassifyRelated hỏi LLM đúng một từ YES/NO.
func (a *opencodeAssistant) ClassifyRelated(ctx context.Context, sessionID, text string) (bool, error) {
	out, err := a.complete(ctx, sessionID, classifyInstruction, truncate(text, maxQuestionRunes), classifyMaxTokens)
	if err != nil {
		return false, err
	}
	first := strings.ToUpper(strings.TrimSpace(out))
	first, _, _ = strings.Cut(first, " ")
	return first == "YES", nil
}

// Answer trả lời câu hỏi liên quan bằng tiếng Việt.
func (a *opencodeAssistant) Answer(ctx context.Context, sessionID, text string) (string, error) {
	out, err := a.complete(ctx, sessionID, answerInstruction, truncate(text, maxQuestionRunes), answerMaxTokens)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out) == "" {
		return "", errors.New("opencode api trả về rỗng")
	}
	return out, nil
}

// Decide đọc hiểu tin nhắn, check scope hệ thống và chọn tool.
// LLM trả JSON duy nhất; parse lỗi thì fallback thành chat với raw text
// để bot vẫn phản hồi thay vì 500.
func (a *opencodeAssistant) Decide(ctx context.Context, sessionID, text string) (*AgentDecision, error) {
	out, err := a.complete(ctx, sessionID, agentDecideInstruction, truncate(text, maxQuestionRunes), decideMaxTokens)
	if err != nil {
		return nil, err
	}
	dec, err := parseAgentDecision(out)
	if err != nil {
		// Fallback: coi như chat trong scope với chính output LLM.
		trimmed := strings.TrimSpace(out)
		if trimmed == "" {
			return nil, errors.New("opencode api trả về rỗng")
		}
		return &AgentDecision{Scope: AgentScopeInScope, Tool: AgentToolChat, Reply: trimmed}, nil
	}
	dec.normalize()
	return dec, nil
}

// parseAgentDecision bóc JSON object từ output LLM (chịu được code fence
// ```json ... ``` hoặc text lẫn lộn), rồi unmarshal vào AgentDecision.
func parseAgentDecision(out string) (*AgentDecision, error) {
	s := strings.TrimSpace(out)
	// Bóc code fence nếu có.
	if i := strings.Index(s, "{"); i >= 0 {
		if j := strings.LastIndex(s, "}"); j > i {
			s = s[i : j+1]
		}
	}
	var dec AgentDecision
	if err := json.Unmarshal([]byte(s), &dec); err != nil {
		return nil, err
	}
	return &dec, nil
}

// WantsToExit hỏi LLM đúng một từ YES/NO: user có muốn thoát flow hiện tại
// không. Dùng khi một turn nhập sai validate, trước khi tính là một lần fail.
func (a *opencodeAssistant) WantsToExit(ctx context.Context, sessionID, flow, prompt, text string) (bool, error) {
	user := "Flow: " + flow + "\nBước hiện tại: " + prompt + "\nTin nhắn user: " + text
	out, err := a.complete(ctx, sessionID, exitInstruction, truncate(user, maxQuestionRunes), exitMaxTokens)
	if err != nil {
		return false, err
	}
	first := strings.ToUpper(strings.TrimSpace(out))
	first, _, _ = strings.Cut(first, " ")
	return first == "YES", nil
}
