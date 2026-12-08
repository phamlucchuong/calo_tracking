package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// BotClient is the subset of the Telegram Bot API the chatbot needs.
// HTTPBotClient is the production implementation; tests fake this.
//
// Updates arrive via webhook POSTs (see Handler.Webhook), so there is no
// long-polling here: no GetUpdates loop.
type BotClient interface {
	GetMe(ctx context.Context) (id int64, username string, err error)
	SetWebhook(ctx context.Context, webhookURL, secretToken string) error
	DeleteWebhook(ctx context.Context) error
	GetWebhookInfo(ctx context.Context) (*WebhookInfo, error)
	SendMessage(ctx context.Context, chatID int64, text string) error
}

type HTTPBotClient struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

func NewHTTPBotClient(apiBase, token string) *HTTPBotClient {
	return &HTTPBotClient{
		baseURL: apiBase,
		token:   token,
		httpClient: &http.Client{
			Timeout: 70 * time.Second,
		},
	}
}

func (c *HTTPBotClient) endpoint(method string) string {
	return c.baseURL + "/bot" + c.token + "/" + method
}

func (c *HTTPBotClient) do(ctx context.Context, httpMethod, apiMethod string, body any, out any) error {
	var reqBody io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reqBody = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, httpMethod, c.endpoint(apiMethod), reqBody)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram api %s: http %d: %s", apiMethod, resp.StatusCode, string(raw))
	}

	var envelope apiResponse[json.RawMessage]
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return err
	}
	if !envelope.OK {
		return fmt.Errorf("telegram api %s: %s", apiMethod, envelope.Description)
	}
	if out != nil {
		return json.Unmarshal(envelope.Result, out)
	}
	return nil
}

func (c *HTTPBotClient) GetMe(ctx context.Context) (int64, string, error) {
	var info botInfo
	if err := c.do(ctx, http.MethodGet, "getMe", nil, &info); err != nil {
		return 0, "", err
	}
	return info.ID, info.Username, nil
}

// SetWebhook registers the public HTTPS URL Telegram POSTs updates to.
// drop_pending_updates clears the queue left over from polling so the
// cutover doesn't replay stale updates.
func (c *HTTPBotClient) SetWebhook(ctx context.Context, webhookURL, secretToken string) error {
	payload := map[string]any{
		"url":                  webhookURL,
		"allowed_updates":      []string{"message"},
		"drop_pending_updates": true,
	}
	if secretToken != "" {
		payload["secret_token"] = secretToken
	}
	return c.do(ctx, http.MethodPost, "setWebhook", payload, nil)
}

func (c *HTTPBotClient) DeleteWebhook(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "deleteWebhook", map[string]any{
		"drop_pending_updates": true,
	}, nil)
}

func (c *HTTPBotClient) GetWebhookInfo(ctx context.Context) (*WebhookInfo, error) {
	var info WebhookInfo
	if err := c.do(ctx, http.MethodGet, "getWebhookInfo", nil, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func (c *HTTPBotClient) SendMessage(ctx context.Context, chatID int64, text string) error {
	var sent sentMessage
	return c.do(ctx, http.MethodPost, "sendMessage", map[string]any{
		"chat_id": chatID,
		"text":    text,
	}, &sent)
}
