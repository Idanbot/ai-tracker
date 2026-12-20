package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Notifier sends outbound alert messages.
type Notifier interface {
	Send(ctx context.Context, title, body string) error
}

// TelegramClient is an outbound-only Telegram Bot API client (zero webhooks or polling).
type TelegramClient struct {
	BotToken   string
	ChatID     string
	APIBaseURL string
	HTTPClient *http.Client
}

// Send posts a plain formatted message to Telegram's sendMessage endpoint.
func (c *TelegramClient) Send(ctx context.Context, title, body string) error {
	if c.BotToken == "" || c.ChatID == "" {
		return fmt.Errorf("telegram bot_token and chat_id must be configured")
	}
	base := strings.TrimRight(c.APIBaseURL, "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", base, c.BotToken)
	text := title
	if body != "" {
		text = title + "\n" + body
	}
	payload, err := json.Marshal(map[string]any{
		"chat_id":                  c.ChatID,
		"text":                     text,
		"disable_web_page_preview": true,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telegram returned HTTP %d", resp.StatusCode)
	}
	return nil
}
