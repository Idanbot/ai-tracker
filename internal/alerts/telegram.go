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

	"github.com/Idanbot/ai-tracker/internal/config"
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
// When GetConfig is set, credentials and API base URL are resolved dynamically on each send
// so Web UI settings edits take effect immediately without restarting the hub.
type TelegramClient struct {
	BotToken       string
	ChatID         string
	APIBaseURL     string
	GetConfig      func() config.TelegramConfig
	HTTPClient     *http.Client
	maxAttempts    int
	retryBaseDelay time.Duration
}

func (c *TelegramClient) resolvedConfig() (botToken, chatID, apiBase string) {
	if c.GetConfig != nil {
		live := c.GetConfig()
		return live.BotToken, live.ChatID, live.APIBaseURL
	}
	return c.BotToken, c.ChatID, c.APIBaseURL
}

// FormatTelegramHTML renders a clean, mobile-friendly, HTML-escaped Telegram message
// with monospace progress bars, bold section headers, tap-to-copy commands, and callout blocks.
func FormatTelegramHTML(severity, rule, title, body string) string {
	badge := alertEmoji(severity, rule)
	cleanTitle := strings.TrimSpace(title)
	cleanBody := strings.TrimSpace(body)

	var b strings.Builder
	b.WriteString("🤖 <b>AI-Tracker</b>")
	if label := alertRuleLabel(rule); label != "" {
		b.WriteString("  ·  <i>")
		b.WriteString(html.EscapeString(label))
		b.WriteString("</i>")
	}
	b.WriteString("\n")
	b.WriteString(badge)
	b.WriteString(" <b>")
	b.WriteString(html.EscapeString(cleanTitle))
	b.WriteString("</b>")
	if cleanBody != "" {
		b.WriteString("\n\n")
		b.WriteString(formatTelegramBodyHTML(cleanBody))
	}
	return b.String()
}

var telegramMetaKeys = []string{
	"Machine",
	"Version",
	"Installed",
	"Update",
	"Need",
	"Pace",
	"Waste",
	"Timing",
	"Credits",
	"Bucket",
	"Previous peak",
	"Morning brief",
	"Quiet hours",
	"Status",
}

func formatTelegramBodyHTML(body string) string {
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	for _, raw := range lines {
		out = append(out, formatTelegramLineHTML(raw))
	}
	return strings.Join(out, "\n")
}

func formatTelegramLineHTML(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ""
	}
	indentLen := len(line) - len(strings.TrimLeft(line, " \t"))
	indent := ""
	if indentLen > 0 {
		indent = "  "
	}

	// Section header lines (provider blocks, overnight digest section).
	for _, prefix := range []string{"🔷 ", "🌙 "} {
		if strings.HasPrefix(trimmed, prefix) {
			rest := strings.TrimPrefix(trimmed, prefix)
			return indent + prefix + "<b>" + html.EscapeString(rest) + "</b>"
		}
	}

	// Tip / action callout lines rendered as Telegram blockquotes.
	if strings.HasPrefix(trimmed, "💡 ") {
		return "<blockquote>" + html.EscapeString(trimmed) + "</blockquote>"
	}

	// Monospace progress bar lines: keep bar + percentage aligned inside <code>,
	// with trailing metadata cleanly formatted outside.
	if strings.Contains(trimmed, "[") && strings.Contains(trimmed, "]") &&
		(strings.Contains(trimmed, "█") || strings.Contains(trimmed, "░")) {
		if left, right, ok := strings.Cut(trimmed, " · "); ok {
			return indent + "<code>" + html.EscapeString(left) + "</code> · " + html.EscapeString(right)
		}
		return indent + "<code>" + html.EscapeString(trimmed) + "</code>"
	}

	// Plan / sub-item lines.
	if strings.HasPrefix(trimmed, "↳ ") {
		rest := strings.TrimPrefix(trimmed, "↳ ")
		if head, tail, ok := strings.Cut(rest, ": "); ok && len(head) <= 28 {
			return indent + "↳ <b>" + html.EscapeString(head) + ":</b> " + html.EscapeString(tail)
		}
		return indent + "↳ <i>" + html.EscapeString(rest) + "</i>"
	}

	// Bullet items: bold provider names in compact briefs or alert titles in digests.
	if strings.HasPrefix(trimmed, "• ") {
		rest := strings.TrimPrefix(trimmed, "• ")
		if !strings.HasPrefix(rest, "[") {
			if head, tail, ok := strings.Cut(rest, ": "); ok && len(head) <= 45 {
				return indent + "• <b>" + html.EscapeString(head) + ":</b> " + html.EscapeString(tail)
			}
		}
		return indent + "• <b>" + html.EscapeString(rest) + "</b>"
	}

	// Structured metadata lines (with tap-to-copy <code> for Update commands).
	for _, key := range telegramMetaKeys {
		pfx := key + ": "
		if strings.HasPrefix(trimmed, pfx) {
			val := strings.TrimPrefix(trimmed, pfx)
			if key == "Update" {
				return indent + "<b>Update:</b> <code>" + html.EscapeString(val) + "</code>"
			}
			return indent + "<b>" + html.EscapeString(key) + ":</b> " + html.EscapeString(val)
		}
	}

	return html.EscapeString(line)
}

func alertRuleLabel(rule string) string {
	switch strings.ToLower(strings.TrimSpace(rule)) {
	case "":
		return ""
	case "auth_expired":
		return "Auth Required"
	case "schema_drift":
		return "Schema Drift"
	case "threshold_5h_crit":
		return "5h Critical"
	case "threshold_5h_warn":
		return "5h Warning"
	case "threshold_weekly_warn":
		return "Weekly Warning"
	case "threshold_monthly_warn":
		return "Monthly Warning"
	case "weekly_48h_underuse":
		return "Underuse Risk"
	case "reset_weekly":
		return "Weekly Reset"
	case "reset_monthly":
		return "Monthly Reset"
	case "reset_5h":
		return "5h Reset"
	case "reset_5h_fast":
		return "Fast Unblock"
	case "reset_goodwill":
		return "Goodwill Reset"
	case "reset_consumed_credit":
		return "Credit Reset"
	case "reset_early_unscheduled":
		return "Early Reset"
	case "reset_group":
		return "Reset Summary"
	case "alert_group":
		return "Alert Digest"
	case "idle_unused":
		return "Idle Notice"
	case "start_clock_nudge":
		return "Start Clock"
	case "cli_update_available":
		return "CLI Update"
	case "test_alert":
		return "Test Alert"
	case "overnight_digest":
		return "Overnight Digest"
	case "morning_brief":
		return "Morning Brief"
	default:
		return strings.TrimSpace(rule)
	}
}

func alertEmoji(severity, rule string) string {
	switch strings.ToLower(strings.TrimSpace(rule)) {
	case "auth_expired":
		return "🔐"
	case "schema_drift":
		return "🧩"
	case "threshold_5h_crit":
		return "🚨"
	case "threshold_5h_warn", "threshold_weekly_warn", "threshold_monthly_warn":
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
	botToken, chatID, apiBase := c.resolvedConfig()
	if botToken == "" || chatID == "" {
		return &configError{msg: "telegram bot_token and chat_id must be configured"}
	}
	base := strings.TrimRight(apiBase, "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	endpoint := base + "/bot" + botToken + "/sendMessage"
	payload, err := json.Marshal(map[string]any{
		"chat_id":                  chatID,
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
			return redactTelegramError(err, botToken)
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
			lastErr = redactTelegramError(err, botToken)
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
			return redactTelegramError(ctx.Err(), botToken)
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
