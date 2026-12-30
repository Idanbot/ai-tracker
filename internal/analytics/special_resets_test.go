package analytics

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func TestDetectLargestWindowSpecialReset(t *testing.T) {
	base := time.Date(2026, 12, 26, 7, 10, 0, 0, time.UTC)
	prevReset := base.Add(58*time.Hour + 30*time.Minute)
	shiftedReset := prevReset.Add(101 * time.Hour)

	// 1. User-consumed reset credit (1 -> 0 credits, 90% -> 3%, 124h early).
	prevCred := store.QuotaSnapshot{
		TS: base.Add(-time.Hour), Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 95,
		HasWeeklyWindow: true, UsedWeeklyPct: 90, ResetWeeklyAt: &prevReset,
		ResetCreditsCount: 1, ResetCreditsSummary: "Full reset (Weekly + 5 hr)",
	}
	currCred := store.QuotaSnapshot{
		TS: base, Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 3,
		HasWeeklyWindow: true, UsedWeeklyPct: 3, ResetWeeklyAt: &shiftedReset,
		ResetCreditsCount: 0,
	}
	ev := DetectLargestWindowSpecialReset(prevCred, currCred)
	if ev == nil || ev.ResetKind != SpecialResetUserCredit || ev.Confidence != "confirmed" || ev.WindowType != "weekly" || ev.FreedPct != 87.0 {
		t.Fatalf("expected confirmed user_credit weekly reset (+87%%), got %+v", ev)
	}

	// 2. Confirmed provider goodwill reset (0 -> 0 credits, 80% -> 1%, schedule shifted forward 58.5h early).
	prevGW := store.QuotaSnapshot{
		TS: base.Add(-time.Hour), Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 80, ResetWeeklyAt: &prevReset,
	}
	currGW := store.QuotaSnapshot{
		TS: base, Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 1, ResetWeeklyAt: &shiftedReset,
	}
	evGW := DetectLargestWindowSpecialReset(prevGW, currGW)
	if evGW == nil || evGW.ResetKind != SpecialResetGoodwill || evGW.Confidence != "confirmed" || evGW.FreedPct != 79.0 {
		t.Fatalf("expected confirmed goodwill reset (+79%%), got %+v", evGW)
	}

	// 3. Fallback early_unscheduled rule: partial drop (34% -> 12%) with >=1h left and unchanged reset anchor.
	prevFall := store.QuotaSnapshot{
		TS: base.Add(-time.Hour), Provider: "antigravity", BucketGroup: "gemini-models", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 34, ResetWeeklyAt: &prevReset,
	}
	currFall := store.QuotaSnapshot{
		TS: base, Provider: "antigravity", BucketGroup: "gemini-models", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 12, ResetWeeklyAt: &prevReset,
	}
	evFall := DetectLargestWindowSpecialReset(prevFall, currFall)
	if evFall == nil || evFall.ResetKind != SpecialResetEarlyUnscheduled || evFall.Confidence != "inferred" || !strings.Contains(evFall.Reason, "≥1h early") {
		t.Fatalf("expected inferred early_unscheduled fallback, got %+v", evFall)
	}

	// 4. Normal scheduled reset (< 1h away) must NOT trigger a special reset.
	soonReset := base.Add(35 * time.Minute)
	nextWeekReset := soonReset.Add(7 * 24 * time.Hour)
	prevSched := store.QuotaSnapshot{
		TS: base.Add(-time.Hour), Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 88, ResetWeeklyAt: &soonReset,
	}
	currSched := store.QuotaSnapshot{
		TS: base, Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 0, ResetWeeklyAt: &nextWeekReset,
	}
	if got := DetectLargestWindowSpecialReset(prevSched, currSched); got != nil {
		t.Fatalf("expected scheduled reset (<1h away) ignored, got %+v", got)
	}

	// 5. 5h-only bucket must NEVER be tracked as a special reset.
	r5 := base.Add(3 * time.Hour)
	prev5h := store.QuotaSnapshot{
		TS: base.Add(-time.Hour), Provider: "codex", BucketGroup: "5h-only", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 90, Reset5hAt: &r5,
	}
	curr5h := store.QuotaSnapshot{
		TS: base, Provider: "codex", BucketGroup: "5h-only", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 0, Reset5hAt: &r5,
	}
	if got := DetectLargestWindowSpecialReset(prev5h, curr5h); got != nil {
		t.Fatalf("expected 5h reset ignored, got %+v", got)
	}

	// 6. Bucket with monthly + weekly (OpenCode Go): ONLY largest window (monthly) counts!
	moReset := base.Add(15 * 24 * time.Hour)
	prevOC := store.QuotaSnapshot{
		TS: base.Add(-time.Hour), Provider: "opencode", BucketGroup: "opencode-go", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 80, ResetWeeklyAt: &prevReset,
		HasMonthlyWindow: true, UsedMonthlyPct: 45, ResetMonthlyAt: &moReset,
	}
	// Weekly drops 48h early, monthly unchanged -> NOT a largest-window reset!
	currOCWeeklyOnly := store.QuotaSnapshot{
		TS: base, Provider: "opencode", BucketGroup: "opencode-go", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 0, ResetWeeklyAt: &shiftedReset,
		HasMonthlyWindow: true, UsedMonthlyPct: 45, ResetMonthlyAt: &moReset,
	}
	if got := DetectLargestWindowSpecialReset(prevOC, currOCWeeklyOnly); got != nil {
		t.Fatalf("expected non-largest weekly reset ignored on monthly bucket, got %+v", got)
	}
	// Monthly itself wipes 15 days early -> tracked on monthly window!
	currOCMonthly := store.QuotaSnapshot{
		TS: base, Provider: "opencode", BucketGroup: "opencode-go", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 0, ResetWeeklyAt: &shiftedReset,
		HasMonthlyWindow: true, UsedMonthlyPct: 0, ResetMonthlyAt: &moReset,
	}
	evMo := DetectLargestWindowSpecialReset(prevOC, currOCMonthly)
	if evMo == nil || evMo.WindowType != "monthly" || evMo.ResetKind != SpecialResetGoodwill {
		t.Fatalf("expected monthly goodwill reset on OpenCode Go, got %+v", evMo)
	}

	// 7. Idle 0% -> 0% rolling reset drift must NOT trigger.
	prevIdle := store.QuotaSnapshot{
		TS: base.Add(-time.Hour), Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 0, ResetWeeklyAt: &prevReset,
	}
	currIdle := store.QuotaSnapshot{
		TS: base, Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		HasWeeklyWindow: true, UsedWeeklyPct: 0, ResetWeeklyAt: &shiftedReset,
	}
	if got := DetectLargestWindowSpecialReset(prevIdle, currIdle); got != nil {
		t.Fatalf("expected 0%%->0%% idle shift ignored, got %+v", got)
	}
}

func TestSpecialResetsBackfillAndUtilizationBoost(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "sr-util.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)

	// Simulate Codex holiday goodwill resets: 3 consecutive 1-day sprints (~31% burned each day) cut short by provider!
	r1 := time.Date(2027, 1, 1, 22, 0, 0, 0, time.UTC)
	r2 := time.Date(2027, 1, 3, 7, 0, 0, 0, time.UTC)
	r3 := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)
	r4 := time.Date(2027, 1, 4, 23, 0, 0, 0, time.UTC)

	snaps := []store.QuotaSnapshot{
		{TS: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC), Provider: "codex", BucketGroup: "codex", Source: "official_poll", HasWeeklyWindow: true, UsedWeeklyPct: 5, ResetWeeklyAt: &r1},
		{TS: time.Date(2026, 12, 26, 22, 0, 0, 0, time.UTC), Provider: "codex", BucketGroup: "codex", Source: "official_poll", HasWeeklyWindow: true, UsedWeeklyPct: 32, ResetWeeklyAt: &r1},
		{TS: time.Date(2026, 12, 27, 7, 0, 0, 0, time.UTC), Provider: "codex", BucketGroup: "codex", Source: "official_poll", HasWeeklyWindow: true, UsedWeeklyPct: 0, ResetWeeklyAt: &r2},
		{TS: time.Date(2026, 12, 27, 22, 0, 0, 0, time.UTC), Provider: "codex", BucketGroup: "codex", Source: "official_poll", HasWeeklyWindow: true, UsedWeeklyPct: 29, ResetWeeklyAt: &r2},
		{TS: time.Date(2026, 12, 28, 7, 0, 0, 0, time.UTC), Provider: "codex", BucketGroup: "codex", Source: "official_poll", HasWeeklyWindow: true, UsedWeeklyPct: 2, ResetWeeklyAt: &r3},
		{TS: time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC), Provider: "codex", BucketGroup: "codex", Source: "official_poll", HasWeeklyWindow: true, UsedWeeklyPct: 31, ResetWeeklyAt: &r3},
		{TS: time.Date(2026, 12, 29, 7, 0, 0, 0, time.UTC), Provider: "codex", BucketGroup: "codex", Source: "official_poll", HasWeeklyWindow: true, UsedWeeklyPct: 6, ResetWeeklyAt: &r4},
		{TS: time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC), Provider: "codex", BucketGroup: "codex", Source: "official_poll", HasWeeklyWindow: true, UsedWeeklyPct: 18, ResetWeeklyAt: &r4},
	}
	for _, sn := range snaps {
		if _, err := s.InsertQuotaSnapshot(sn); err != nil {
			t.Fatal(err)
		}
	}

	n1, err := BackfillSpecialResetsFromSnapshots(s, now.AddDate(0, 0, -30))
	if err != nil || n1 != 3 {
		t.Fatalf("expected 3 backfilled goodwill resets, got n=%d err=%v", n1, err)
	}
	// Idempotent second run must insert 0.
	n2, err := BackfillSpecialResetsFromSnapshots(s, now.AddDate(0, 0, -30))
	if err != nil || n2 != 0 {
		t.Fatalf("expected idempotent 0 on second backfill, got n=%d err=%v", n2, err)
	}

	latest := []store.QuotaSnapshot{snaps[len(snaps)-1]}
	evals := map[string]BucketEvaluation{
		"codex|codex": {EstimatedWeeklyPct: 18},
	}
	history := BuildQuotaPeriodHistory(s, cfg, latest, evals, now, 24)
	if len(history) != 1 {
		t.Fatalf("expected 1 codex bucket history, got %+v", history)
	}

	interruptedCount := 0
	for _, wc := range history[0].WeeklyCycles {
		if wc.InterruptedEarly {
			interruptedCount++
			if wc.PaceNormalizedPct <= wc.PeakUsedPct {
				t.Fatalf("expected interrupted 1-day sprint cycle pace_normalized_pct > peak_used_pct, got %+v", wc)
			}
		}
	}
	if interruptedCount < 2 {
		t.Fatalf("expected interrupted early cycles flagged, got %d cycles=%+v", interruptedCount, history[0].WeeklyCycles)
	}

	report := ComputeUtilizationReport(cfg, BillingSummary{}, history, evals, nil, now)
	if report.SpecialResets.GoodwillCount != 3 || report.SpecialResets.TotalFreedPct < 80 {
		t.Fatalf("expected 3 goodwill resets & >=80%% bonus freed in utilization report, got %+v", report.SpecialResets)
	}
	for _, b := range report.ByBucket {
		if b.Provider == "codex" && b.WeeklyScorePct < 75.0 {
			t.Fatalf("expected pace-normalized codex score >= 75%% (not penalized as ~30%%), got %.1f%%", b.WeeklyScorePct)
		}
	}
}
