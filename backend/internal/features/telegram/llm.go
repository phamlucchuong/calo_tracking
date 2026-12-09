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

// Assistant là cổng hỏi-đáp AI của bot: phân loại mức liên quan của câu hỏi
// tự do và trả lời các câu liên quan đến theo dõi calo.
type Assistant interface {
	// ClassifyRelated trả true khi câu hỏi liên quan đến app/nutrition.
	ClassifyRelated(ctx context.Context, sessionID, text string) (bool, error)
	// Answer trả lời câu hỏi liên quan bằng tiếng Việt.
	Answer(ctx context.Context, sessionID, text string) (string, error)
}

const (
	opencodeUserAgent   = "calo-tracking-telegram-bot/0.1.0"
	maxQuestionRunes    = 2000
	classifyMaxTokens   = 5
	answerMaxTokens     = 500
	classifyInstruction = `You are a relevance guard for the Calo Tracking app (food, calories, meals, weight, diet, nutrition, exercise for calorie tracking, and using the app itself: login, signup, linking, commands).
The user question follows. Reply with exactly one word: YES if it is related to the app or nutrition, NO otherwise.`
	answerInstruction = `Bạn là trợ lý theo dõi calo Calo Tracking, trả lời bằng tiếng Việt, ngắn gọn.
Chỉ trả lời các câu hỏi về món ăn, calo, bữa ăn, cân nặng, dinh dưỡng, tập luyện liên quan đến calo và cách dùng app.
Số liệu trình bày gọn với dấu chấm phân tách nghìn.`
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

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content any `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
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
	body, err := json.Marshal(chatRequest{
		Model:     a.model,
		Messages:  []chatMessage{{Role: "system", Content: system}, {Role: "user", Content: userText}},
		MaxTokens: maxTokens,
		Stream:    false,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.completionsURL(), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	req.Header.Set("x-opencode-session", sessionID)
	req.Header.Set("User-Agent", opencodeUserAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := a.http.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var data chatResponse
	if err := json.Unmarshal(raw, &data); err != nil {
		return "", fmt.Errorf("opencode api http %d: %s", resp.StatusCode, truncate(string(raw), 200))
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
		return "", fmt.Errorf("opencode api: %s", msg)
	}
	if len(data.Choices) == 0 {
		return "", errors.New("opencode api trả về rỗng")
	}
	return contentText(data.Choices[0].Message.Content), nil
}

func contentText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var b strings.Builder
		for _, part := range c {
			if m, ok := part.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					b.WriteString(t)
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
