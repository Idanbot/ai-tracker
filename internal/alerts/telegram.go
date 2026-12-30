package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const (
	defaultTelegramMaxAttempts    = 3
	defaultTelegramRetryBaseDelay = 500 * time.Millisecond
)

var defaultTelegramHTTPClient = newDefaultTelegramHTTPClient()

func newDefaultTelegramHTTPClient() *http.Client {
	var tr *http.Transport
	if dt, ok := http.DefaultTransport.(*http.Transport); ok && dt != nil {
		tr = dt.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.DisableKeepAlives = true
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: tr,
	}
}

// Notifier sends outbound alert messages.
type Notifier interface {
	Send(ctx context.Context, title, body string) error
}

// TelegramClient is an outbound-only Telegram Bot API client (zero webhooks or polling).
type TelegramClient struct {
	BotToken       string
	ChatID         string
	APIBaseURL     string
	HTTPClient     *http.Client
	maxAttempts    int
	retryBaseDelay time.Duration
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
	case "reset_goodwill":
		return "🎁"
	case "reset_consumed_credit":
		return "🎟️"
	case "reset_early_unscheduled":
		return "✨"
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
	client := c.HTTPClient
	if client == nil {
		client = defaultTelegramHTTPClient
	}
	attempts := c.maxAttempts
	if attempts <= 0 {
		attempts = defaultTelegramMaxAttempts
	}
	baseDelay := c.retryBaseDelay
	if baseDelay <= 0 {
		baseDelay = defaultTelegramRetryBaseDelay
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return redactTelegramError(err, c.BotToken)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Close = true

		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil
			}
			lastErr = &httpStatusError{code: resp.StatusCode}
			if !isRetryableTelegramStatus(resp.StatusCode) {
				return lastErr
			}
		} else {
			lastErr = redactTelegramError(err, c.BotToken)
			if !isRetryableTelegramError(ctx, err) {
				return lastErr
			}
		}

		if attempt+1 == attempts {
			break
		}
		timer := time.NewTimer(baseDelay << attempt)
		select {
		case <-ctx.Done():
			timer.Stop()
			return redactTelegramError(ctx.Err(), c.BotToken)
		case <-timer.C:
		}
	}
	return lastErr
}

func isRetryableTelegramStatus(code int) bool {
	return code == http.StatusTooManyRequests || (code >= 500 && code <= 599)
}

func isRetryableTelegramError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	if errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection reset by peer") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "unexpected eof")
}

func containsTelegramToken(s, token string) bool {
	if token == "" {
		return false
	}
	if strings.Contains(s, token) {
		return true
	}
	if esc := url.PathEscape(token); esc != "" && esc != token && strings.Contains(s, esc) {
		return true
	}
	return false
}

func redactTelegramString(s, token string) string {
	if token == "" {
		return s
	}
	s = strings.ReplaceAll(s, token, "[REDACTED]")
	if esc := url.PathEscape(token); esc != "" && esc != token {
		s = strings.ReplaceAll(s, esc, "[REDACTED]")
	}
	return s
}

func redactTelegramError(err error, token string) error {
	if err == nil || token == "" {
		return err
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		redacted := &url.Error{
			Op:  ue.Op,
			URL: redactTelegramString(ue.URL, token),
			Err: redactTelegramError(ue.Err, token),
		}
		if containsTelegramToken(redacted.Error(), token) {
			return errors.New(redactTelegramString(err.Error(), token))
		}
		return redacted
	}
	if containsTelegramToken(err.Error(), token) {
		return errors.New(redactTelegramString(err.Error(), token))
	}
	return err
}

type configError struct{ msg string }

func (e *configError) Error() string { return e.msg }

type httpStatusError struct{ code int }

func (e *httpStatusError) Error() string {
	return http.StatusText(e.code)
}
