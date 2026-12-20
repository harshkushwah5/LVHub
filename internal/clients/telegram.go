package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// InlineButton represents a Telegram inline keyboard button.
type InlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data"`
}

// TelegramUpdate represents a single incoming Telegram update from getUpdates.
type TelegramUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		Text string `json:"text"`
	} `json:"message,omitempty"`
}

// TelegramClient wraps the Telegram Bot HTTP API with long polling support.
type TelegramClient struct {
	botToken   string
	baseURL    string
	httpClient *http.Client
}

// NewTelegramClient creates a TelegramClient.
func NewTelegramClient(botToken, baseURL string, httpClient *http.Client) *TelegramClient {
	if baseURL == "" {
		baseURL = "https://api.telegram.org"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 35 * time.Second}
	}
	return &TelegramClient{
		botToken:   botToken,
		baseURL:    baseURL,
		httpClient: httpClient,
	}
}

// SendMessage sends a plain/Markdown message to chatID.
func (c *TelegramClient) SendMessage(ctx context.Context, chatID, text string) error {
	return c.SendMessageWithKeyboard(ctx, chatID, text, nil)
}

// SendMessageWithKeyboard sends a message with an optional inline keyboard grid.
func (c *TelegramClient) SendMessageWithKeyboard(ctx context.Context, chatID, text string, keyboard [][]InlineButton) error {
	if c.botToken == "" || chatID == "" {
		return nil
	}
	payload := map[string]any{
		"chat_id": chatID,
		"text":    text,
	}
	if len(keyboard) > 0 {
		payload["reply_markup"] = map[string]any{"inline_keyboard": keyboard}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/bot%s/sendMessage", c.baseURL, c.botToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() // response already read: nothing to do if Close fails
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(resp.Body) // best effort: only used in the error text
		return fmt.Errorf("telegram sendMessage HTTP %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

// GetUpdates performs long polling against Telegram getUpdates.
func (c *TelegramClient) GetUpdates(ctx context.Context, offset int64) ([]TelegramUpdate, error) {
	if c.botToken == "" {
		return nil, fmt.Errorf("telegram bot token not configured")
	}
	url := fmt.Sprintf("%s/bot%s/getUpdates?timeout=25&offset=%d", c.baseURL, c.botToken, offset)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() // response already read: nothing to do if Close fails
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("telegram getUpdates HTTP %d: %s", resp.StatusCode, string(b))
	}
	var parsed struct {
		OK     bool             `json:"ok"`
		Result []TelegramUpdate `json:"result"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		return nil, err
	}
	return parsed.Result, nil
}
