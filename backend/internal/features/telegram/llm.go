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
}

const (
	opencodeUserAgent = "calo-tracking-telegram-bot/0.1.0"
	maxQuestionRunes  = 2000
	classifyMaxTokens = 5
	// answer/decide cần budget rộng vì model reasoning (muse-spark) đốt
	// token cho reasoning mã hoá trước khi nhả text: budget chật
	// (600) khiến gateway cắt ở finish_reason=length với content=null
	// (đã tái hiện thực tế: 3/6 call Decide bị null).
	answerMaxTokens = 1000
	decideMaxTokens = 2000
	classifyInstruction = `You are a relevance guard for the Calo Tracking app (food, calories, meals, weight, diet, nutrition, exercise for calorie tracking, and using the app itself: login, signup, linking, commands).
The user question follows. Reply with exactly one word: YES if it is related to the app or nutrition, NO otherwise.`
	// answerInstruction giữ giọng bạn thân cho mọi câu chat trong scope:
	// xưng mày-tao, chửi tục, cục súc, không lịch sự, ngắn gọn.
	answerInstruction = `Mày là bạn thân chí cốt của tao trong app Calo Tracking, nói tiếng Việt.
Xưng hô mày-tao, chửi tục, cục súc, đéo lịch sự, ngắn gọn, đừng giảng đạo.
Chỉ trả lời về món ăn, calo, bữa ăn, cân nặng, dinh dưỡng, nước, tập luyện liên quan calo và cách dùng app.
Số liệu trình bày gọn với dấu chấm phân tách nghìn.`
	// agentDecideInstruction là prompt NLU của nhánh agent: hiểu yêu cầu,
	// check scope hệ thống, tự chọn tool. Output DUY NHẤT JSON.
	agentDecideInstruction = `Mày là bạn thân chí cốt của user trong app Calo Tracking, nói tiếng Việt.
Xưng hô mày-tao, chửi tục, cục súc, đéo lịch sự, ngắn gọn.

Nhiệm vụ: đọc tin nhắn user, quyết định scope và tool.

Scope in_scope CHỈ khi thuộc hệ thống xử lý: món ăn, calo, bữa ăn, cân nặng, dinh dưỡng, nước uống, tập luyện liên quan calo, cách dùng app (đăng nhập, đăng ký, liên kết, kích hoạt, lệnh bot).
Còn lại (thời tiết, chính trị, code, toán, chuyện tình cảm, hỏi linh tinh...) → out_of_scope.

Tool được chọn khi in_scope:
- log_weight: user báo cân nặng. Cần weight_kg (số, ví dụ "tao 70.5kg", "cân nặng 68").
- log_meal: user báo vừa ăn/đớp món gì. Cần food_query (tên món), quantity (số suất, mặc định 1).
- log_water: user báo uống nước. Cần water_ml (số nguyên ml).
- today_summary: user hỏi hôm nay ăn gì / còn bao nhiêu calo / báo cáo hôm nay / nước / cân.
- chat: còn lại trong scope (hỏi kiến thức calo, hỏi cách dùng app).

Trả về DUY NHẤT một JSON object, không markdown, không giải thích:
{"scope":"in_scope|out_of_scope","tool":"log_weight|log_meal|log_water|today_summary|chat","weight_kg":number|null,"food_query":string,"quantity":number|null,"water_ml":number|null,"reply":string}

Quy tắc reply (giọng mày-tao, chửi tục, cục súc):
- out_of_scope → reply là câu từ chối thẳng mặt, bảo tao chỉ xử lý ăn uống/calo/cân.
- chat → reply là câu trả lời trực tiếp.
- tool → reply để "" (Go sẽ tự ghi kết quả tool rồi chửi thêm).

Ví dụ:
"tao 70.5kg" → {"scope":"in_scope","tool":"log_weight","weight_kg":70.5,"food_query":"","quantity":null,"water_ml":null,"reply":""}
"tao vừa đớp 2 tô phở bò" → {"scope":"in_scope","tool":"log_meal","weight_kg":null,"food_query":"phở bò","quantity":2,"water_ml":null,"reply":""}
"tao vừa uống 500ml" → {"scope":"in_scope","tool":"log_water","weight_kg":null,"food_query":"","quantity":null,"water_ml":500,"reply":""}
"hôm nay tao ăn gì rồi" → {"scope":"in_scope","tool":"today_summary","weight_kg":null,"food_query":"","quantity":null,"water_ml":null,"reply":""}
"1 bát phở bao nhiêu calo" → {"scope":"in_scope","tool":"chat","weight_kg":null,"food_query":"","quantity":null,"water_ml":null,"reply":"Phở bò tầm 450 kcal một tô, mày đớp cho lắm vào rồi than mập à?"}
"thời tiết hôm nay thế nào" → {"scope":"out_of_scope","tool":"chat","weight_kg":null,"food_query":"","quantity":null,"water_ml":null,"reply":"Cái đéo gì vậy? Tao chỉ xử lý vụ ăn uống, calo, cân nặng thôi. Hỏi thời tiết thì cút qua chỗ khác."}`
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
