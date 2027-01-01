package alerts

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func seedMorningBriefFixtures(t *testing.T, s *store.Store, now time.Time) {
	t.Helper()
	r5Codex := now.Add(2 * time.Hour)
	rWCodex := now.Add(120 * time.Hour)
	r5Gem := now.Add(3 * time.Hour)
	rWGem := now.Add(140 * time.Hour)
	r5OC := now.Add(4 * time.Hour)
	rWOC := now.Add(150 * time.Hour)
	rMOC := now.Add(15 * 24 * time.Hour)

	snaps := []store.QuotaSnapshot{
		{
			TS: now, Provider: "codex", BucketGroup: "codex", Source: "official_poll",
			Has5hWindow: true, Used5hPct: 60, Reset5hAt: &r5Codex,
			HasWeeklyWindow: true, UsedWeeklyPct: 80, ResetWeeklyAt: &rWCodex,
		},
		{
			TS: now, Provider: "antigravity", BucketGroup: "gemini-models", Source: "official_poll",
			Has5hWindow: true, Used5hPct: 45, Reset5hAt: &r5Gem,
			HasWeeklyWindow: true, UsedWeeklyPct: 55, ResetWeeklyAt: &rWGem,
		},
		{
			TS: now, Provider: "antigravity", BucketGroup: "claude-and-gpt-models", Source: "official_poll",
			Has5hWindow: true, Used5hPct: 0, HasWeeklyWindow: true, UsedWeeklyPct: 0,
		},
		{
			TS: now, Provider: "opencode", BucketGroup: "opencode-go", Source: "official_poll",
			Has5hWindow: true, Used5hPct: 0, Reset5hAt: &r5OC,
			HasWeeklyWindow: true, UsedWeeklyPct: 0, ResetWeeklyAt: &rWOC,
			HasMonthlyWindow: true, UsedMonthlyPct: 2, ResetMonthlyAt: &rMOC,
		},
	}
	for _, snap := range snaps {
		if _, err := s.InsertQuotaSnapshot(snap); err != nil {
			t.Fatal(err)
		}
	}
	// Seed >15m of active coding events for codex so coding-hours estimate appears.
	for i := 0; i < 4; i++ {
		if _, err := s.InsertUsageEvent(store.UsageEvent{
			Provider: "codex", EventID: "mb-" + string(rune('a'+i)),
			ClientApp: "cli", HostID: "t14", TS: now.Add(-time.Duration(40-i*10) * time.Minute),
			DurationMS: 600_000, Estimated5hPct: 10, EstimatedWeeklyPct: 2.5,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMorningBriefFormattingAndFilters(t *testing.T) {
	s, cfg, _, eng := newTestEngine(t)
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	seedMorningBriefFixtures(t, s, now)

	// Default style is Style 3 (executive): summary strip, 5-block color meters, collapsible burn plans.
	title, body, ok := eng.BuildMorningBrief(now, nil, nil)
	if !ok || !strings.Contains(title, "Morning status") {
		t.Fatalf("unexpected morning brief title=%q ok=%v", title, ok)
	}
	if strings.Contains(body, "claude-and-gpt-models") {
		t.Fatalf("expected inactive secondary bucket hidden, got:\n%s", body)
	}
	if !strings.Contains(body, "📊 ") || !strings.Contains(body, "Codex Plus · 5h 60%") || !strings.Contains(body, "▸ 📊 Burn Plans & Coding Hours") || !strings.Contains(body, "1w+6d") {
		t.Fatalf("unexpected default executive brief:\n%s", body)
	}
	execHTML := FormatTelegramHTML("info", "morning_brief", title, body)
	if !strings.Contains(execHTML, "<blockquote expandable>") || !strings.Contains(execHTML, "<code>Wk") {
		t.Fatalf("expected expandable blockquote and aligned color bar HTML in executive brief:\n%s", execHTML)
	}

	// Style 1: color_blocks (8-block emoji meters + expandable per-provider plans).
	ovColor := cfg.Alerts.MorningBrief
	ovColor.Format = "color_blocks"
	_, colorBody, ok := eng.BuildMorningBrief(now, &ovColor, nil)
	if !ok || !strings.Contains(colorBody, "🟧") || !strings.Contains(colorBody, "▸ Wk plan") {
		t.Fatalf("unexpected color_blocks brief:\n%s", colorBody)
	}
	colorHTML := FormatTelegramHTML("info", "morning_brief", title, colorBody)
	if !strings.Contains(colorHTML, "<blockquote expandable>") || !strings.Contains(colorHTML, "<code>5h</code>") {
		t.Fatalf("unexpected color_blocks HTML:\n%s", colorHTML)
	}

	// Style 2: cards (blockquote provider cards + pill bars).
	ovCards := cfg.Alerts.MorningBrief
	ovCards.Format = "cards"
	_, cardsBody, ok := eng.BuildMorningBrief(now, &ovCards, nil)
	if !ok || !strings.Contains(cardsBody, "┃ ") || !strings.Contains(cardsBody, "▰") {
		t.Fatalf("unexpected cards brief:\n%s", cardsBody)
	}
	cardsHTML := FormatTelegramHTML("info", "morning_brief", title, cardsBody)
	if !strings.Contains(cardsHTML, "<blockquote>") || !strings.Contains(cardsHTML, "<code>5h ▰▰▰▰▰▰▱▱▱▱") {
		t.Fatalf("unexpected cards HTML:\n%s", cardsHTML)
	}

	// Compact layout hides inactive secondary bucket, shows OpenCode monthly 1w+6d and codex coding hours.
	ovCompact := cfg.Alerts.MorningBrief
	ovCompact.Format = "compact"
	_, compactBody, ok := eng.BuildMorningBrief(now, &ovCompact, nil)
	if !ok || !strings.Contains(compactBody, "Codex Plus: 5h 60%") || !strings.Contains(compactBody, "coding") || !strings.Contains(compactBody, "1w+6d") || !strings.Contains(compactBody, "Mo 2%") {
		t.Fatalf("unexpected compact brief:\n%s", compactBody)
	}

	// Detailed layout + show inactive buckets + provider filter.
	ov := cfg.Alerts.MorningBrief
	ov.Format = "detailed"
	ov.HideInactiveBuckets = false
	ov.Providers = []string{"antigravity"}
	_, detBody, ok := eng.BuildMorningBrief(now, &ov, nil)
	if !ok || !strings.Contains(detBody, "claude-and-gpt-models") || !strings.Contains(detBody, "█") || strings.Contains(detBody, "Codex Plus") {
		t.Fatalf("unexpected detailed filtered brief:\n%s", detBody)
	}
}

func TestMorningBriefScheduleMergeDeferAndOutsideWindow(t *testing.T) {
	s, cfg, spy, eng := newTestEngine(t)
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	seedMorningBriefFixtures(t, s, day.Add(9*time.Hour))

	// Overnight queued alert at 03:00.
	if st, err := eng.Dispatch(context.Background(), day.Add(3*time.Hour), "ov-1", "codex", "threshold_5h_crit", "critical", "Codex 5h crit", "95% used", false); err != nil || st != "queued_quiet" {
		t.Fatalf("expected queued_quiet, got %s err=%v", st, err)
	}

	// Custom time 09:30 -> FlushQuietQueue at 09:05 defers to morning brief.
	cfg.Alerts.MorningBrief.ScheduleMode = "custom_time"
	cfg.Alerts.MorningBrief.CustomTime = "09:30"
	cfg.Alerts.MorningBrief.DelayMinutes = 0
	if flushed, err := eng.FlushQuietQueue(context.Background(), day.Add(9*time.Hour+5*time.Minute)); err != nil || flushed != 0 {
		t.Fatalf("expected quiet flush deferred until 09:30 brief, got flushed=%d err=%v", flushed, err)
	}

	// Afternoon (19:00) outside 2h window must NOT fire scheduled brief.
	if st, err := eng.SendMorningBriefIfDue(context.Background(), day.Add(19*time.Hour)); err != nil || st != "not_due" {
		t.Fatalf("expected not_due at 19:00, got %s err=%v", st, err)
	}

	// At 09:30 brief fires once, merges overnight alert, and flips audible due to critical overnight alert.
	st, err := eng.SendMorningBriefIfDue(context.Background(), day.Add(9*time.Hour+30*time.Minute))
	if err != nil || st != "sent" {
		t.Fatalf("expected sent at 09:30, got %s err=%v", st, err)
	}
	if len(spy.calls) != 1 || spy.calls[0].rule != "morning_brief" || spy.calls[0].silent {
		t.Fatalf("expected 1 audible merged morning_brief, got %+v", spy.calls)
	}
	if !strings.Contains(spy.calls[0].body, "Overnight alerts (1)") || !strings.Contains(spy.calls[0].body, "Codex 5h crit") {
		t.Fatalf("expected merged overnight alert in body:\n%s", spy.calls[0].body)
	}

	// Re-check same day -> duplicate; overnight queue already drained.
	if st2, _ := eng.SendMorningBriefIfDue(context.Background(), day.Add(9*time.Hour+35*time.Minute)); st2 != "duplicate" {
		t.Fatalf("expected duplicate on second call, got %s", st2)
	}
	if rem, _ := s.ListQueuedQuietAlerts(); len(rem) != 0 {
		t.Fatalf("expected overnight queue drained, got %d", len(rem))
	}

	// Manual trigger works independently and honors silent config.
	cfg.Alerts.MorningBrief.Silent = true
	if stM, err := eng.SendMorningBriefNow(context.Background(), day.Add(12*time.Hour), nil); err != nil || stM != "sent" {
		t.Fatalf("expected manual brief sent, got %s err=%v", stM, err)
	}
	if len(spy.calls) != 2 || !spy.calls[1].silent {
		t.Fatalf("expected 2nd call silent manual brief, got %+v", spy.calls)
	}
	_ = config.DefaultConfig()
}
