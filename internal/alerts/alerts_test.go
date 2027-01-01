package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

type spyCall struct {
	severity string
	rule     string
	title    string
	body     string
	silent   bool
}

type spyNotifier struct {
	mu    sync.Mutex
	calls []spyCall
}

func (n *spyNotifier) Send(_ context.Context, title, body string) error {
	return n.SendStyledWithOptions(context.Background(), "info", "", title, body, false)
}

func (n *spyNotifier) SendStyledWithOptions(_ context.Context, severity, rule, title, body string, silent bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, spyCall{severity: severity, rule: rule, title: title, body: body, silent: silent})
	return nil
}

func newTestEngine(t *testing.T) (*store.Store, *config.Config, *spyNotifier, *Engine) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cfg := config.DefaultConfig()
	cfg.Telegram.Enabled = true
	spy := &spyNotifier{}
	return s, cfg, spy, NewEngine(s, func() *config.Config { return cfg }, spy)
}

func TestAlertDedupeAndQuietHoursFlush(t *testing.T) {
	_, _, spy, eng := newTestEngine(t)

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
	if len(spy.calls) != 1 || spy.calls[0].silent {
		t.Fatalf("expected 1 audible sent call so far, got %+v", spy.calls)
	}

	activeTime := time.Date(2026, 12, 20, 9, 5, 0, 0, time.UTC)
	flushed, err := eng.FlushQuietQueue(context.Background(), activeTime)
	if err != nil || flushed != 1 {
		t.Fatalf("expected 1 flushed alert, got %d err=%v", flushed, err)
	}
	if len(spy.calls) != 2 || !spy.calls[1].silent {
		t.Fatalf("expected 2 total telegram sends with silent overnight digest, got %+v", spy.calls)
	}
}

func TestQuantizedDedupeAndCooldownAndQuietCrit(t *testing.T) {
	_, cfg, spy, eng := newTestEngine(t)
	cfg.Alerts.SameRuleCooldownMinutes = 120
	cfg.Alerts.BatchWindowSeconds = 60

	w1 := time.Date(2026, 12, 27, 12, 0, 14, 0, time.UTC)
	w2 := time.Date(2026, 12, 27, 12, 0, 13, 0, time.UTC) // 1s drift
	r5 := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	snap1 := store.QuotaSnapshot{
		TS: now, Provider: "codex", BucketGroup: "codex",
		Has5hWindow: true, Reset5hAt: &r5,
		HasWeeklyWindow: true, ResetWeeklyAt: &w1,
	}
	eng.EvaluateSnapshot(context.Background(), now, snap1, 50, 80, analytics.WeeklyPlan{})

	// 1s drift + after cooldown must STILL dedupe via quantized windowWKey.
	snap2 := snap1
	snap2.ResetWeeklyAt = &w2
	eng.EvaluateSnapshot(context.Background(), now.Add(3*time.Hour), snap2, 50, 85, analytics.WeeklyPlan{})

	if _, err := eng.FlushPending(context.Background(), now.Add(90*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.FlushPending(context.Background(), now.Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(spy.calls) != 1 || spy.calls[0].rule != "threshold_weekly_warn" {
		t.Fatalf("expected 1 weekly warning across 1s drift, got %+v", spy.calls)
	}

	// Cooldown blocks repeat threshold_5h_warn in a different quantized window inside 120m.
	r5Next := r5.Add(5 * time.Hour)
	eng.EvaluateSnapshot(context.Background(), now.Add(5*time.Hour), snap1, 78, 50, analytics.WeeklyPlan{})
	if _, err := eng.FlushPending(context.Background(), now.Add(5*time.Hour+90*time.Second)); err != nil {
		t.Fatal(err)
	}
	snapNext := snap1
	snapNext.Reset5hAt = &r5Next
	eng.EvaluateSnapshot(context.Background(), now.Add(5*time.Hour+30*time.Minute), snapNext, 79, 50, analytics.WeeklyPlan{})
	if _, err := eng.FlushPending(context.Background(), now.Add(5*time.Hour+32*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// After cooldown expires (121m), it fires again.
	eng.EvaluateSnapshot(context.Background(), now.Add(7*time.Hour+10*time.Minute), snapNext, 79, 50, analytics.WeeklyPlan{})
	if _, err := eng.FlushPending(context.Background(), now.Add(7*time.Hour+12*time.Minute)); err != nil {
		t.Fatal(err)
	}
	warnCount := 0
	for _, c := range spy.calls {
		if c.rule == "threshold_5h_warn" {
			warnCount++
		}
	}
	if warnCount != 2 {
		t.Fatalf("expected 2 threshold_5h_warn calls (cooldown suppressed middle), got %d: %+v", warnCount, spy.calls)
	}

	// threshold_5h_crit MUST respect quiet hours (queued_quiet instead of waking user).
	quiet := time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)
	rQuiet := quiet.Add(3 * time.Hour)
	snapQuiet := store.QuotaSnapshot{TS: quiet, Provider: "codex", BucketGroup: "codex", Has5hWindow: true, Reset5hAt: &rQuiet}
	callsBefore := len(spy.calls)
	eng.EvaluateSnapshot(context.Background(), quiet, snapQuiet, 94, 50, analytics.WeeklyPlan{})
	if len(spy.calls) != callsBefore {
		t.Fatalf("threshold_5h_crit must not wake user during quiet hours, got %+v", spy.calls[callsBefore:])
	}
}

func TestResetGroupingAndFastUnblockAndBatchCollapse(t *testing.T) {
	s, cfg, spy, eng := newTestEngine(t)
	cfg.Alerts.ResetGroupWindowMinutes = 45
	cfg.Alerts.BatchWindowSeconds = 60
	cfg.Polling.PostResetDelayMaxMinutes = 5

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	rCodex := now.Add(30 * time.Minute)
	rGem := now.Add(2 * time.Hour)
	// Seed authoritative snapshot for codex resetting in 30 minutes (within 45m window).
	if _, err := s.InsertQuotaSnapshot(store.QuotaSnapshot{
		TS: now, Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 45, Reset5hAt: &rCodex,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertQuotaSnapshot(store.QuotaSnapshot{
		TS: now, Provider: "antigravity", BucketGroup: "gemini-models", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 0, Reset5hAt: &rGem,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Gemini resets at 12:00 (prev=40%) -> held because Codex is expected at 12:30.
	eng.HandlePollEvent(context.Background(), now, "antigravity", analytics.ReconciliationResult{
		BucketEvents: []analytics.BucketResetEvent{{
			Provider: "antigravity", BucketGroup: "gemini-models",
			FiveHourReset: true, Prev5hUsedPct: 40, PrevReset5hAt: &now,
		}},
	}, store.ProviderHealth{AuthOK: true})
	_, _ = eng.FlushPending(context.Background(), now.Add(2*time.Minute))
	if len(spy.calls) != 0 {
		t.Fatalf("expected gemini reset held waiting for codex within 45m, got %+v", spy.calls)
	}

	// 2. Codex resets at 12:32 (prev=45%) -> no more resets expected, settles 60s then sends ONE grouped silent message.
	tCodex := now.Add(32 * time.Minute)
	if _, err := s.InsertQuotaSnapshot(store.QuotaSnapshot{
		TS: tCodex, Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 0, Reset5hAt: &rGem,
	}); err != nil {
		t.Fatal(err)
	}
	eng.HandlePollEvent(context.Background(), tCodex, "codex", analytics.ReconciliationResult{
		BucketEvents: []analytics.BucketResetEvent{{
			Provider: "codex", BucketGroup: "codex",
			FiveHourReset: true, Prev5hUsedPct: 45, PrevReset5hAt: &rCodex,
		}},
	}, store.ProviderHealth{AuthOK: true})
	_, _ = eng.FlushPending(context.Background(), tCodex.Add(65*time.Second))
	if len(spy.calls) != 1 || spy.calls[0].rule != "reset_group" || !spy.calls[0].silent {
		t.Fatalf("expected 1 silent reset_group message, got %+v", spy.calls)
	}

	// 3. Fast unblock (95% used) bypasses 45m wait even when another bucket resets soon, and is audible.
	tFast := now.Add(2 * time.Hour)
	rSoon := tFast.Add(25 * time.Minute)
	if _, err := s.InsertQuotaSnapshot(store.QuotaSnapshot{
		TS: tFast, Provider: "antigravity", BucketGroup: "gemini-models", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 50, Reset5hAt: &rSoon,
	}); err != nil {
		t.Fatal(err)
	}
	eng.HandlePollEvent(context.Background(), tFast, "codex", analytics.ReconciliationResult{
		BucketEvents: []analytics.BucketResetEvent{{
			Provider: "codex", BucketGroup: "codex",
			FiveHourReset: true, Prev5hUsedPct: 95, PrevReset5hAt: &tFast,
		}},
	}, store.ProviderHealth{AuthOK: true})
	if len(spy.calls) != 2 || spy.calls[1].rule != "reset_5h_fast" || spy.calls[1].silent {
		t.Fatalf("expected immediate audible reset_5h_fast, got %+v", spy.calls)
	}

	// 4. Warn + crit in same batch collapse to crit only.
	tBatch := now.Add(6 * time.Hour)
	rBatch := tBatch.Add(4 * time.Hour)
	snapB := store.QuotaSnapshot{TS: tBatch, Provider: "codex", BucketGroup: "codex", Has5hWindow: true, Reset5hAt: &rBatch}
	eng.EvaluateSnapshot(context.Background(), tBatch, snapB, 78, 20, analytics.WeeklyPlan{})
	eng.EvaluateSnapshot(context.Background(), tBatch.Add(20*time.Second), snapB, 94, 20, analytics.WeeklyPlan{})
	_, _ = eng.FlushPending(context.Background(), tBatch.Add(90*time.Second))
	if len(spy.calls) != 3 || spy.calls[2].rule != "threshold_5h_crit" || spy.calls[2].silent {
		t.Fatalf("expected warn collapsed into single audible crit, got %+v", spy.calls)
	}
}

func TestIdleOnceWeeklyLatchAndProviderMute(t *testing.T) {
	s, cfg, spy, eng := newTestEngine(t)
	cfg.Alerts.IdleStreakResets = 2
	cfg.Alerts.Idle5hThresholdPct = 5
	cfg.Alerts.BatchWindowSeconds = 0

	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	wReset := now.Add(5 * 24 * time.Hour)
	if _, err := s.InsertQuotaSnapshot(store.QuotaSnapshot{
		TS: now, Provider: "opencode", BucketGroup: "opencode-go", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 0, HasWeeklyWindow: true, UsedWeeklyPct: 10, ResetWeeklyAt: &wReset,
	}); err != nil {
		t.Fatal(err)
	}

	// Idle reset #1 -> silent (no alert yet).
	eng.HandlePollEvent(context.Background(), now, "opencode", analytics.ReconciliationResult{
		BucketEvents: []analytics.BucketResetEvent{{Provider: "opencode", BucketGroup: "opencode-go", FiveHourReset: true, Prev5hUsedPct: 0}},
	}, store.ProviderHealth{AuthOK: true})
	if len(spy.calls) != 0 {
		t.Fatalf("expected 0 alerts after 1 idle cycle, got %+v", spy.calls)
	}

	// Idle reset #2 -> ONE idle_unused alert (silent).
	eng.HandlePollEvent(context.Background(), now.Add(5*time.Hour), "opencode", analytics.ReconciliationResult{
		BucketEvents: []analytics.BucketResetEvent{{Provider: "opencode", BucketGroup: "opencode-go", FiveHourReset: true, Prev5hUsedPct: 2}},
	}, store.ProviderHealth{AuthOK: true})
	if len(spy.calls) != 1 || spy.calls[0].rule != "idle_unused" || !spy.calls[0].silent {
		t.Fatalf("expected 1 silent idle_unused after 2 idle cycles, got %+v", spy.calls)
	}

	// Idle reset #3 -> suppressed.
	eng.HandlePollEvent(context.Background(), now.Add(10*time.Hour), "opencode", analytics.ReconciliationResult{
		BucketEvents: []analytics.BucketResetEvent{{Provider: "opencode", BucketGroup: "opencode-go", FiveHourReset: true, Prev5hUsedPct: 1}},
	}, store.ProviderHealth{AuthOK: true})
	if len(spy.calls) != 1 {
		t.Fatalf("expected idle_unused fired only once, got %+v", spy.calls)
	}

	// Weekly reset notes previous period was idle and stays latched.
	wNext := wReset.Add(7 * 24 * time.Hour)
	eng.HandlePollEvent(context.Background(), wReset, "opencode", analytics.ReconciliationResult{
		BucketEvents: []analytics.BucketResetEvent{{Provider: "opencode", BucketGroup: "opencode-go", WeeklyReset: true, PrevWeeklyUsedPct: 10, CurrResetWeeklyAt: &wNext}},
	}, store.ProviderHealth{AuthOK: true})
	if len(spy.calls) != 2 || !strings.Contains(spy.calls[1].body, "previous period was idle") {
		t.Fatalf("expected weekly reset noting idle period, got %+v", spy.calls)
	}

	// Per-provider mute: Mute5hAlerts silences 5h warn but allows auth_expired.
	pc := cfg.Providers["opencode"]
	pc.Mute5hAlerts = true
	cfg.Providers["opencode"] = pc
	r5 := now.Add(15 * time.Hour)
	eng.EvaluateSnapshot(context.Background(), now.Add(12*time.Hour), store.QuotaSnapshot{
		TS: now.Add(12 * time.Hour), Provider: "opencode", BucketGroup: "opencode-go", Has5hWindow: true, Reset5hAt: &r5,
	}, 85, 10, analytics.WeeklyPlan{})
	if len(spy.calls) != 2 {
		t.Fatalf("expected Mute5hAlerts to silence threshold_5h_warn, got %+v", spy.calls)
	}
	eng.HandlePollEvent(context.Background(), now.Add(12*time.Hour), "opencode", analytics.ReconciliationResult{}, store.ProviderHealth{CircuitOpen: true, AuthOK: false})
	if len(spy.calls) != 3 || spy.calls[2].rule != "auth_expired" || spy.calls[2].silent {
		t.Fatalf("expected auth_expired to bypass mute and remain audible, got %+v", spy.calls)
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
	if !strings.Contains(FormatTelegramHTML("warning", "reset_5h_fast", "Ready", "Go"), "⚡") {
		t.Fatal("expected reset_5h_fast emoji")
	}
	if !strings.Contains(FormatTelegramHTML("info", "idle_unused", "Idle", "Sleep"), "💤") {
		t.Fatal("expected idle_unused emoji")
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
	if err := client.SendStyledWithOptions(context.Background(), "info", "test_alert", "Hello", "World", true); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/bottok123/sendMessage" {
		t.Fatalf("unexpected path %q", gotPath)
	}
	if gotBody["chat_id"] != "999" || gotBody["parse_mode"] != "HTML" || gotBody["disable_notification"] != true {
		t.Fatalf("unexpected body %+v", gotBody)
	}
	text, _ := gotBody["text"].(string)
	if !strings.Contains(text, "🤖 <b>AI-Tracker</b>") || !strings.Contains(text, "✅") {
		t.Fatalf("unexpected formatted text: %q", text)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestTelegramDefaultClientDisablesKeepAlives(t *testing.T) {
	tr, ok := defaultTelegramHTTPClient.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("expected *http.Transport on defaultTelegramHTTPClient, got %T", defaultTelegramHTTPClient.Transport)
	}
	if !tr.DisableKeepAlives {
		t.Fatal("expected DisableKeepAlives=true on defaultTelegramHTTPClient")
	}
	if defaultTelegramHTTPClient.Timeout != 10*time.Second {
		t.Fatalf("expected 10s timeout, got %v", defaultTelegramHTTPClient.Timeout)
	}
}

func TestTelegramRetriesTransientResetAndPreservesBody(t *testing.T) {
	var attempts atomic.Int32
	var gotBody map[string]any
	var sawClose bool

	client := &TelegramClient{
		BotToken:       "8405845454:AAHCQAc_secret",
		ChatID:         "999",
		APIBaseURL:     "https://api.telegram.test",
		maxAttempts:    3,
		retryBaseDelay: time.Millisecond,
		HTTPClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				n := attempts.Add(1)
				sawClose = r.Close
				if n <= 2 {
					return nil, &url.Error{Op: "Post", URL: r.URL.String(), Err: syscall.ECONNRESET}
				}
				if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
					t.Errorf("failed to decode retry body on attempt %d: %v", n, err)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       http.NoBody,
					Request:    r,
				}, nil
			}),
		},
	}

	if err := client.SendStyledWithOptions(context.Background(), "info", "reset_5h", "Reset", "Ready", false); err != nil {
		t.Fatalf("expected retry to succeed, got %v", err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts.Load())
	}
	if !sawClose {
		t.Fatal("expected req.Close=true on outbound Telegram request")
	}
	if gotBody["chat_id"] != "999" || gotBody["parse_mode"] != "HTML" {
		t.Fatalf("expected intact JSON body on retry, got %+v", gotBody)
	}
	text, _ := gotBody["text"].(string)
	if !strings.Contains(text, "Reset") || !strings.Contains(text, "Ready") {
		t.Fatalf("unexpected retry message text: %q", text)
	}
}

func TestTelegramStatusRetryPolicy(t *testing.T) {
	tests := []struct {
		name         string
		statuses     []int
		wantErr      bool
		wantAttempts int32
	}{
		{name: "502 retries then succeeds", statuses: []int{http.StatusBadGateway, http.StatusOK}, wantErr: false, wantAttempts: 2},
		{name: "429 retries then succeeds", statuses: []int{http.StatusTooManyRequests, http.StatusOK}, wantErr: false, wantAttempts: 2},
		{name: "400 does not retry", statuses: []int{http.StatusBadRequest, http.StatusOK}, wantErr: true, wantAttempts: 1},
		{name: "401 does not retry", statuses: []int{http.StatusUnauthorized, http.StatusOK}, wantErr: true, wantAttempts: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				idx := int(attempts.Add(1)) - 1
				if !r.Close {
					t.Errorf("expected Connection: close on attempt %d", idx+1)
				}
				code := tc.statuses[len(tc.statuses)-1]
				if idx < len(tc.statuses) {
					code = tc.statuses[idx]
				}
				w.WriteHeader(code)
			}))
			defer srv.Close()

			client := &TelegramClient{
				BotToken:       "tok123",
				ChatID:         "999",
				APIBaseURL:     srv.URL,
				HTTPClient:     srv.Client(),
				maxAttempts:    3,
				retryBaseDelay: time.Millisecond,
			}
			err := client.Send(context.Background(), "Title", "Body")
			if (err != nil) != tc.wantErr {
				t.Fatalf("got err=%v, wantErr=%v", err, tc.wantErr)
			}
			if got := attempts.Load(); got != tc.wantAttempts {
				t.Fatalf("got %d attempts, want %d", got, tc.wantAttempts)
			}
		})
	}
}

func TestTelegramRedactsBotTokenOnError(t *testing.T) {
	token := "8405845454:AAHCQAc_secret"
	escaped := url.PathEscape(token)
	var attempts atomic.Int32

	client := &TelegramClient{
		BotToken:       token,
		ChatID:         "999",
		APIBaseURL:     "https://api.telegram.test",
		maxAttempts:    2,
		retryBaseDelay: time.Millisecond,
		HTTPClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				attempts.Add(1)
				return nil, &url.Error{Op: "Post", URL: r.URL.String(), Err: syscall.ECONNRESET}
			}),
		},
	}

	err := client.Send(context.Background(), "Title", "Body")
	if err == nil {
		t.Fatal("expected error")
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts.Load())
	}
	msg := err.Error()
	if strings.Contains(msg, token) || strings.Contains(msg, escaped) {
		t.Fatalf("bot token leaked in error: %q", msg)
	}
	if !strings.Contains(msg, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in error: %q", msg)
	}
	if !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("expected errors.Is(err, syscall.ECONNRESET), got %v", err)
	}
}

func TestTelegramCancelDuringBackoff(t *testing.T) {
	var attempts atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := &TelegramClient{
		BotToken:       "8405845454:AAHCQAc_secret",
		ChatID:         "999",
		APIBaseURL:     "https://api.telegram.test",
		maxAttempts:    3,
		retryBaseDelay: 5 * time.Second,
		HTTPClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				attempts.Add(1)
				return nil, &url.Error{Op: "Post", URL: r.URL.String(), Err: syscall.ECONNRESET}
			}),
		},
	}

	go func() {
		time.Sleep(15 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	err := client.Send(ctx, "Title", "Body")
	elapsed := time.Since(start)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if attempts.Load() != 1 {
		t.Fatalf("expected 1 attempt before cancel during backoff, got %d", attempts.Load())
	}
	if elapsed > time.Second {
		t.Fatalf("expected prompt cancellation during backoff, took %v", elapsed)
	}
}

func TestSpecialResetAlertsAndSuppressDuplicate(t *testing.T) {
	_, cfg, spy, eng := newTestEngine(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	currReset := now.Add(6 * 24 * time.Hour)

	// 1. User-consumed reset credit fires reset_consumed_credit (audible) and suppresses generic reset_weekly.
	srCred := &store.SpecialResetEvent{
		TS: now, Provider: "codex", BucketGroup: "codex", WindowType: "weekly",
		ResetKind: analytics.SpecialResetUserCredit, Confidence: "confirmed",
		PrevUsedPct: 90, NewUsedPct: 3, FreedPct: 87, EarlyByHours: 124,
		PrevCreditsCount: 1, NewCreditsCount: 0, CreditSummary: "Full reset (Weekly + 5 hr)",
		Reason: "credit consumed",
	}
	eng.HandlePollEvent(context.Background(), now, "codex", analytics.ReconciliationResult{
		WeeklyResetDetected: true,
		BucketEvents: []analytics.BucketResetEvent{{
			Provider: "codex", BucketGroup: "codex", WeeklyReset: true,
			PrevWeeklyUsedPct: 90, NewWeeklyUsedPct: 3, CurrResetWeeklyAt: &currReset,
			SpecialReset: srCred,
		}},
		SpecialResets: []store.SpecialResetEvent{*srCred},
	}, store.ProviderHealth{Provider: "codex", AuthOK: true})

	// 2. Sudden goodwill reset fires reset_goodwill (audible) and suppresses generic reset_weekly.
	srGW := &store.SpecialResetEvent{
		TS: now.Add(time.Minute), Provider: "codex", BucketGroup: "codex", WindowType: "weekly",
		ResetKind: analytics.SpecialResetGoodwill, Confidence: "confirmed",
		PrevUsedPct: 80, NewUsedPct: 1, FreedPct: 79, EarlyByHours: 58.5,
		Reason: "goodwill",
	}
	eng.HandlePollEvent(context.Background(), now.Add(time.Minute), "codex", analytics.ReconciliationResult{
		WeeklyResetDetected: true,
		BucketEvents: []analytics.BucketResetEvent{{
			Provider: "codex", BucketGroup: "codex", WeeklyReset: true,
			PrevWeeklyUsedPct: 80, NewWeeklyUsedPct: 1, CurrResetWeeklyAt: &currReset,
			SpecialReset: srGW,
		}},
		SpecialResets: []store.SpecialResetEvent{*srGW},
	}, store.ProviderHealth{Provider: "codex", AuthOK: true})

	// 3. Fallback early_unscheduled reset fires reset_early_unscheduled with ">=1h early".
	srEarly := &store.SpecialResetEvent{
		TS: now.Add(2 * time.Minute), Provider: "antigravity", BucketGroup: "gemini-models", WindowType: "weekly",
		ResetKind: analytics.SpecialResetEarlyUnscheduled, Confidence: "inferred",
		PrevUsedPct: 34, NewUsedPct: 12, FreedPct: 22, EarlyByHours: 42,
		Reason: "fallback >=1h early",
	}
	eng.HandlePollEvent(context.Background(), now.Add(2*time.Minute), "antigravity", analytics.ReconciliationResult{
		WeeklyResetDetected: true,
		BucketEvents: []analytics.BucketResetEvent{{
			Provider: "antigravity", BucketGroup: "gemini-models", WeeklyReset: true,
			PrevWeeklyUsedPct: 34, NewWeeklyUsedPct: 12, CurrResetWeeklyAt: &currReset,
			SpecialReset: srEarly,
		}},
		SpecialResets: []store.SpecialResetEvent{*srEarly},
	}, store.ProviderHealth{Provider: "antigravity", AuthOK: true})

	_, _ = eng.FlushPending(context.Background(), now.Add(10*time.Minute))

	if len(spy.calls) != 3 {
		t.Fatalf("expected exactly 3 special alerts (zero duplicate scheduled reset_weekly), got %d: %+v", len(spy.calls), spy.calls)
	}
	if spy.calls[0].rule != "reset_consumed_credit" || spy.calls[0].silent {
		t.Fatalf("unexpected call[0]: %+v", spy.calls[0])
	}
	if spy.calls[1].rule != "reset_goodwill" || spy.calls[1].silent {
		t.Fatalf("unexpected call[1]: %+v", spy.calls[1])
	}
	if spy.calls[2].rule != "reset_early_unscheduled" || !strings.Contains(spy.calls[2].body, "≥1h early") {
		t.Fatalf("unexpected call[2]: %+v", spy.calls[2])
	}
	if alertEmoji("warning", "reset_goodwill") != "🎁" || alertEmoji("info", "reset_consumed_credit") != "🎟️" || alertEmoji("warning", "reset_early_unscheduled") != "✨" {
		t.Fatal("unexpected emojis for special reset rules")
	}

	// 4. Respects EnableSpecialResetAlerts=false toggle.
	cfg.Alerts.EnableSpecialResetAlerts = false
	cfg.Alerts.EnableWeeklyMonthlyReset = false
	before := len(spy.calls)
	srOff := *srGW
	srOff.TS = now.Add(5 * time.Minute)
	eng.HandlePollEvent(context.Background(), now.Add(5*time.Minute), "codex", analytics.ReconciliationResult{
		BucketEvents: []analytics.BucketResetEvent{{Provider: "codex", BucketGroup: "codex", SpecialReset: &srOff}},
	}, store.ProviderHealth{Provider: "codex", AuthOK: true})
	if len(spy.calls) != before {
		t.Fatalf("expected no special alert when EnableSpecialResetAlerts=false, got %+v", spy.calls[before:])
	}
}

func TestTelegramRichHTMLFormattingAndDynamicConfig(t *testing.T) {
	body := strings.Join([]string{
		"🔷 Codex Plus",
		"5h [██████████] 100% · resets in 3h32m",
		"Wk [███░░░░░░░]  27% · 73% left · 6d14h",
		"↳ Wk plan (<5%): ~5×5h blocks · 21h span",
		"Update: npm i -g @openai/codex@latest",
		"💡 Fresh capacity & bonus ready.",
	}, "\n")
	rendered := FormatTelegramHTML("info", "morning_brief", "Morning status · Fri Jan 1", body)
	for _, want := range []string{
		"🤖 <b>AI-Tracker</b>  ·  <i>Morning Brief</i>",
		"🌅 <b>Morning status · Fri Jan 1</b>",
		"🔷 <b>Codex Plus</b>",
		"<code>5h [██████████] 100%</code> · resets in 3h32m",
		"<code>Wk [███░░░░░░░]  27%</code> · 73% left · 6d14h",
		"↳ <b>Wk plan (&lt;5%):</b> ~5×5h blocks · 21h span",
		"<b>Update:</b> <code>npm i -g @openai/codex@latest</code>",
		"<blockquote>💡 Fresh capacity &amp; bonus ready.</blockquote>",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered Telegram HTML missing %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "<code>morning_brief</code>") {
		t.Fatalf("expected human-readable rule label instead of raw snake_case:\n%s", rendered)
	}

	// Dynamic GetConfig picks up updated ChatID without recreating TelegramClient.
	var gotChatIDs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if id, ok := payload["chat_id"].(string); ok {
			gotChatIDs = append(gotChatIDs, id)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	liveCfg := config.TelegramConfig{
		Enabled:    true,
		BotToken:   "tok123",
		ChatID:     "111",
		APIBaseURL: srv.URL,
	}
	client := &TelegramClient{
		GetConfig:  func() config.TelegramConfig { return liveCfg },
		HTTPClient: srv.Client(),
	}
	if err := client.Send(context.Background(), "First", "Msg"); err != nil {
		t.Fatal(err)
	}
	liveCfg.ChatID = "222"
	if err := client.Send(context.Background(), "Second", "Msg"); err != nil {
		t.Fatal(err)
	}
	if len(gotChatIDs) != 2 || gotChatIDs[0] != "111" || gotChatIDs[1] != "222" {
		t.Fatalf("expected dynamic chat_id update [111 222], got %v", gotChatIDs)
	}

	// Verify all 5 notification styles render valid Telegram HTML.
	execMsg := FormatTelegramHTML("warning", "threshold_5h_crit", "[Codex] 5h hit", FormatQuotaLine("executive", "5h", 100, "resets in 3h"))
	if !strings.Contains(execMsg, "🟥🟥🟥🟥🟥 <code>5h 100%</code> · resets in 3h") {
		t.Fatalf("unexpected executive quota alert HTML:\n%s", execMsg)
	}
	cbMsg := FormatTelegramHTML("info", "threshold_weekly_warn", "[Codex] Wk", FormatQuotaLine("color_blocks", "Wk", 82, "18% left"))
	if !strings.Contains(cbMsg, "<code>Wk</code> 🟧🟧🟧🟧🟧🟧🟧⬜ <code>82%</code> · 18% left") {
		t.Fatalf("unexpected color_blocks quota alert HTML:\n%s", cbMsg)
	}
	cardBody := formatAlertBodyForStyle("cards", []string{
		FormatQuotaLine("cards", "Wk", 55, "45% left"),
		"Need: ~2×5h blocks",
	})
	cardMsg := FormatTelegramHTML("warning", "weekly_48h_underuse", "[Gemini] Underuse", cardBody)
	if !strings.Contains(cardMsg, "<blockquote>🟢 <code>Wk ▰▰▰▰▰▰▱▱▱▱  55%</code> · 45% left\n<b>Need:</b> ~2×5h blocks</blockquote>") {
		t.Fatalf("unexpected cards quota alert HTML:\n%s", cardMsg)
	}
}
