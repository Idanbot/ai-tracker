package alerts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

type spyNotifier struct {
	mu    sync.Mutex
	calls []string
}

func (n *spyNotifier) Send(_ context.Context, title, _ string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, title)
	return nil
}

func TestAlertDedupeAndQuietHoursFlush(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	cfg.Telegram.Enabled = true
	spy := &spyNotifier{}
	eng := NewEngine(s, func() *config.Config { return cfg }, spy)

	quietTime := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	st, err := eng.Dispatch(context.Background(), quietTime, "k1", "codex", "reset_weekly", "info", "Weekly reset", "Fresh quota", false)
	if err != nil || st != "queued_quiet" {
		t.Fatalf("expected queued_quiet during quiet hours, got %s err=%v", st, err)
	}
	st2, err := eng.Dispatch(context.Background(), quietTime, "k1", "codex", "reset_weekly", "info", "Weekly reset", "Fresh quota", false)
	if err != nil || st2 != "duplicate" {
		t.Fatalf("expected duplicate, got %s err=%v", st2, err)
	}
	st3, err := eng.Dispatch(context.Background(), quietTime, "k2", "codex", "auth_expired", "critical", "Auth expired", "Re-login", true)
	if err != nil || st3 != "sent" {
		t.Fatalf("expected urgent sent immediately, got %s err=%v", st3, err)
	}
	if len(spy.calls) != 1 {
		t.Fatalf("expected 1 sent call so far, got %d", len(spy.calls))
	}

	activeTime := time.Date(2026, 12, 20, 9, 5, 0, 0, time.UTC)
	flushed, err := eng.FlushQuietQueue(context.Background(), activeTime)
	if err != nil || flushed != 1 {
		t.Fatalf("expected 1 flushed alert, got %d err=%v", flushed, err)
	}
	if len(spy.calls) != 2 {
		t.Fatalf("expected 2 total telegram sends, got %d", len(spy.calls))
	}
}

func TestTelegramHTMLFormattingAndEscaping(t *testing.T) {
	msg := FormatTelegramHTML("warning", "weekly_48h_underuse", "[Codex] <5% goal", "Left: 40% & resets in 30h")
	if !strings.Contains(msg, "🤖 <b>AI-Tracker</b>") {
		t.Fatalf("missing AI-Tracker header: %q", msg)
	}
	if !strings.Contains(msg, "📉") {
		t.Fatalf("missing underuse emoji: %q", msg)
	}
	if !strings.Contains(msg, "&lt;5% goal") || !strings.Contains(msg, "&amp;") {
		t.Fatalf("HTML escaping failed: %q", msg)
	}
	if !strings.Contains(FormatTelegramHTML("critical", "auth_expired", "Re-login", "Token expired"), "🔐") {
		t.Fatal("expected auth_expired emoji")
	}

	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := &TelegramClient{BotToken: "tok123", ChatID: "999", APIBaseURL: srv.URL, HTTPClient: srv.Client()}
	if err := client.SendStyled(context.Background(), "info", "test_alert", "Hello", "World"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/bottok123/sendMessage" {
		t.Fatalf("unexpected path %q", gotPath)
	}
	if gotBody["chat_id"] != "999" || gotBody["parse_mode"] != "HTML" {
		t.Fatalf("unexpected body %+v", gotBody)
	}
	text, _ := gotBody["text"].(string)
	if !strings.Contains(text, "🤖 <b>AI-Tracker</b>") || !strings.Contains(text, "✅") {
		t.Fatalf("unexpected formatted text: %q", text)
	}
}
