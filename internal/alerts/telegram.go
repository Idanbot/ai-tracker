package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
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

// FormatTelegramHTML renders a clean, HTML-escaped Telegram message with AI-Tracker branding and emojis.
func FormatTelegramHTML(severity, rule, title, body string) string {
	badge := alertEmoji(severity, rule)
	cleanTitle := strings.TrimSpace(title)
	cleanBody := strings.TrimSpace(body)

	var b strings.Builder
	b.WriteString("🤖 <b>AI-Tracker</b>")
	if rule != "" {
		b.WriteString("  ·  <code>")
		b.WriteString(html.EscapeString(rule))
		b.WriteString("</code>")
	}
	b.WriteString("\n━━━━━━━━━━━━━━━━━━\n")
	b.WriteString(badge)
	b.WriteString(" <b>")
	b.WriteString(html.EscapeString(cleanTitle))
	b.WriteString("</b>")
	if cleanBody != "" {
		b.WriteString("\n\n")
		b.WriteString(html.EscapeString(cleanBody))
	}
	return b.String()
}

func alertEmoji(severity, rule string) string {
	switch strings.ToLower(strings.TrimSpace(rule)) {
	case "auth_expired":
		return "🔐"
	case "schema_drift":
		return "🧩"
	case "threshold_5h_crit":
		return "🚨"
	case "threshold_5h_warn", "threshold_weekly_warn":
		return "⚠️"
	case "weekly_48h_underuse":
		return "📉"
	case "reset_weekly", "reset_monthly", "reset_5h", "reset_group":
		return "🔄"
	case "reset_5h_fast":
		return "⚡"
	case "alert_group":
		return "📬"
	case "idle_unused":
		return "💤"
	case "start_clock_nudge":
		return "⏱️"
	case "cli_update_available":
		return "⬆️"
	case "test_alert":
		return "✅"
	case "overnight_digest":
		return "🌙"
	case "morning_brief":
		return "🌅"
	}
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		return "🚨"
	case "warning":
		return "⚠️"
	default:
		return "ℹ️"
	}
}

// SendStyledWithOptions sends an HTML-formatted message with optional silent delivery (disable_notification).
func (c *TelegramClient) SendStyledWithOptions(ctx context.Context, severity, rule, title, body string, silent bool) error {
	return c.sendHTML(ctx, FormatTelegramHTML(severity, rule, title, body), silent)
}

// SendStyled sends an HTML-formatted message with AI-Tracker header, rule badge, and severity emoji.
func (c *TelegramClient) SendStyled(ctx context.Context, severity, rule, title, body string) error {
	return c.SendStyledWithOptions(ctx, severity, rule, title, body, false)
}

// Send posts a styled HTML message using default info styling (satisfies Notifier).
func (c *TelegramClient) Send(ctx context.Context, title, body string) error {
	return c.SendStyledWithOptions(ctx, "info", "", title, body, false)
}

func (c *TelegramClient) sendHTML(ctx context.Context, htmlText string, silent bool) error {
	if c.BotToken == "" || c.ChatID == "" {
		return &configError{msg: "telegram bot_token and chat_id must be configured"}
	}
	base := strings.TrimRight(c.APIBaseURL, "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	endpoint := base + "/bot" + c.BotToken + "/sendMessage"
	payload, err := json.Marshal(map[string]any{
		"chat_id":                  c.ChatID,
		"text":                     htmlText,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
		"disable_notification":     silent,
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
		return &httpStatusError{code: resp.StatusCode}
	}
	return nil
}

type configError struct{ msg string }

func (e *configError) Error() string { return e.msg }

type httpStatusError struct{ code int }

func (e *httpStatusError) Error() string {
	return http.StatusText(e.code)
}
