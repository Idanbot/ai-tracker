package analytics

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func TestUtilizationScoreBoundariesAndCostWeighting(t *testing.T) {
	cfg := config.DefaultConfig()
	// Keep 2 enabled providers: codex ($20) and opencode ($10).
	for k, p := range cfg.Providers {
		p.Enabled = k == "codex" || k == "opencode"
		cfg.Providers[k] = p
	}
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	billing := ComputeBillingSummary(cfg, nil, now)

	// 1. Completely maxed out every weekly & monthly limit => 100.0% (Grade S), $0 unused.
	maxedHist := []BucketPeriodHistory{
		{
			Provider: "codex", DisplayName: "Codex Plus", BucketGroup: "codex", HasWeeklyWindow: true,
			WeeklyCycles: []QuotaPeriodEntry{
				{PeriodKey: "2026-12-21", StartAt: now.AddDate(0, 0, -14), EndAt: now.AddDate(0, 0, -7), PeakUsedPct: 100, UnusedPct: 0},
				{PeriodKey: "2026-12-14", StartAt: now.AddDate(0, 0, -21), EndAt: now.AddDate(0, 0, -14), PeakUsedPct: 100, UnusedPct: 0},
			},
		},
		{
			Provider: "opencode", DisplayName: "OpenCode Go", BucketGroup: "opencode-go", HasWeeklyWindow: true, HasMonthlyWindow: true,
			WeeklyCycles: []QuotaPeriodEntry{
				{PeriodKey: "2026-12-21", StartAt: now.AddDate(0, 0, -14), EndAt: now.AddDate(0, 0, -7), PeakUsedPct: 0, UnusedPct: 100, MonthlyMaxedOut: true},
				{PeriodKey: "2026-12-14", StartAt: now.AddDate(0, 0, -21), EndAt: now.AddDate(0, 0, -14), PeakUsedPct: 100, UnusedPct: 0},
			},
			MonthlyCycles: []QuotaPeriodEntry{
				{PeriodKey: "2026-11", StartAt: now.AddDate(0, -1, -10), EndAt: now.AddDate(0, 0, -10), PeakUsedPct: 100, UnusedPct: 0},
			},
		},
	}
	repMax := ComputeUtilizationReport(cfg, billing, maxedHist, map[string]BucketEvaluation{}, nil, now)
	if math.Abs(repMax.OverallScorePct-100.0) > 0.1 || repMax.Grade != "S" || repMax.UnusedCostUSD != 0 {
		t.Fatalf("expected 100%% Grade S and $0 unused when maxed out, got %+v", repMax)
	}

	// 2. Completely idle => 0.0%, $30 unused.
	idleHist := []BucketPeriodHistory{
		{
			Provider: "codex", DisplayName: "Codex Plus", BucketGroup: "codex", HasWeeklyWindow: true,
			WeeklyCycles: []QuotaPeriodEntry{
				{PeriodKey: "2026-12-21", StartAt: now.AddDate(0, 0, -14), EndAt: now.AddDate(0, 0, -7), PeakUsedPct: 0, UnusedPct: 100},
			},
		},
		{
			Provider: "opencode", DisplayName: "OpenCode Go", BucketGroup: "opencode-go", HasWeeklyWindow: true, HasMonthlyWindow: true,
			WeeklyCycles: []QuotaPeriodEntry{
				{PeriodKey: "2026-12-21", StartAt: now.AddDate(0, 0, -14), EndAt: now.AddDate(0, 0, -7), PeakUsedPct: 0, UnusedPct: 100},
			},
			MonthlyCycles: []QuotaPeriodEntry{
				{PeriodKey: "2026-11", StartAt: now.AddDate(0, -1, -10), EndAt: now.AddDate(0, 0, -10), PeakUsedPct: 0, UnusedPct: 100},
			},
		},
	}
	repIdle := ComputeUtilizationReport(cfg, billing, idleHist, map[string]BucketEvaluation{}, nil, now)
	if repIdle.OverallScorePct != 0 || repIdle.Grade != "—" || math.Abs(repIdle.UnusedCostUSD-30.0) > 0.01 {
		t.Fatalf("expected 0%% idle and $30 unused, got %+v", repIdle)
	}

	// 3. Cost-weighted check: Codex ($20) at 100% + OpenCode ($10) at 40% => (20*100 + 10*40)/30 = 80.0% (unweighted 70.0%).
	mixedHist := []BucketPeriodHistory{
		{
			Provider: "codex", DisplayName: "Codex Plus", BucketGroup: "codex", HasWeeklyWindow: true,
			WeeklyCycles: []QuotaPeriodEntry{
				{PeriodKey: "2026-12-21", StartAt: now.AddDate(0, 0, -14), EndAt: now.AddDate(0, 0, -7), PeakUsedPct: 100, UnusedPct: 0},
			},
		},
		{
			Provider: "opencode", DisplayName: "OpenCode Go", BucketGroup: "opencode-go", HasWeeklyWindow: true, HasMonthlyWindow: true,
			WeeklyCycles: []QuotaPeriodEntry{
				{PeriodKey: "2026-12-21", StartAt: now.AddDate(0, 0, -14), EndAt: now.AddDate(0, 0, -7), PeakUsedPct: 40, UnusedPct: 60},
			},
			MonthlyCycles: []QuotaPeriodEntry{
				{PeriodKey: "2026-11", StartAt: now.AddDate(0, -1, -10), EndAt: now.AddDate(0, 0, -10), PeakUsedPct: 40, UnusedPct: 60},
			},
		},
	}
	repMix := ComputeUtilizationReport(cfg, billing, mixedHist, map[string]BucketEvaluation{}, nil, now)
	if math.Abs(repMix.OverallScorePct-80.0) > 0.1 || math.Abs(repMix.UnweightedScorePct-70.0) > 0.1 {
		t.Fatalf("expected cost-weighted 80%% and unweighted 70%%, got %+v", repMix)
	}
}

func TestPeriodHistoryReconstructsAndArchivesCycles(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hist.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	// Two completed weeks + current active week for codex via raw snapshots & reset reconciliation.
	w1Reset := now.AddDate(0, 0, -10)
	w2Reset := now.AddDate(0, 0, -3)
	w3Reset := now.AddDate(0, 0, 4)

	snap1 := store.QuotaSnapshot{
		TS: w1Reset.Add(-12 * time.Hour), Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 60, HasWeeklyWindow: true, UsedWeeklyPct: 82, ResetWeeklyAt: &w1Reset,
	}
	snap2 := store.QuotaSnapshot{
		TS: w2Reset.Add(-6 * time.Hour), Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 40, HasWeeklyWindow: true, UsedWeeklyPct: 94, ResetWeeklyAt: &w2Reset,
	}
	snap3 := store.QuotaSnapshot{
		TS: now.Add(-1 * time.Hour), Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 30, HasWeeklyWindow: true, UsedWeeklyPct: 45, ResetWeeklyAt: &w3Reset,
	}
	for _, sn := range []store.QuotaSnapshot{snap1, snap2, snap3} {
		if _, err := s.InsertQuotaSnapshot(sn); err != nil {
			t.Fatal(err)
		}
	}
	// Trigger reconciliation across weekly reset so snap2 is archived in quota_period_history.
	if _, err := ReconcileSnapshot(s, &snap2, snap3); err != nil {
		t.Fatal(err)
	}

	// Add a usage event inside week 2 to verify token/USD enrichment.
	_, _ = s.InsertUsageEvent(store.UsageEvent{
		Provider: "codex", EventID: "h-ev-1", TS: w2Reset.Add(-24 * time.Hour),
		Model: "gpt-6.3-astra", InputTokens: 500_000, OutputTokens: 50_000, APIEquivUSD: 2.0, DurationMS: 120_000,
	})

	archived, err := s.ListQuotaPeriodRecords("codex", "codex", "weekly")
	if err != nil || len(archived) == 0 || archived[0].PeakUsedPct != 94 {
		t.Fatalf("expected archived weekly record with peak=94, got %+v err=%v", archived, err)
	}

	evals := map[string]BucketEvaluation{
		"codex|codex": {Has5hWindow: true, Estimated5hPct: 30, EstimatedWeeklyPct: 48},
	}
	hist := BuildQuotaPeriodHistory(s, cfg, []store.QuotaSnapshot{snap3}, evals, now, 12)
	if len(hist) != 1 {
		t.Fatalf("expected 1 bucket history, got %d", len(hist))
	}
	bh := hist[0]
	if len(bh.WeeklyCycles) != 3 {
		t.Fatalf("expected 3 weekly cycles (current + 2 past), got %d: %+v", len(bh.WeeklyCycles), bh.WeeklyCycles)
	}
	if !bh.WeeklyCycles[0].IsCurrent || bh.WeeklyCycles[0].PeakUsedPct != 48 {
		t.Fatalf("expected newest cycle current with live est=48, got %+v", bh.WeeklyCycles[0])
	}
	if bh.WeeklyCycles[1].PeakUsedPct != 94 || bh.WeeklyCycles[1].TrackedTokens != 550_000 {
		t.Fatalf("expected week 2 peak=94 and 550k tokens, got %+v", bh.WeeklyCycles[1])
	}
	if len(bh.MonthlyCycles) == 0 || !bh.MonthlyCycles[0].IsDerived {
		t.Fatalf("expected derived monthly rollup for weekly-only plan, got %+v", bh.MonthlyCycles)
	}
}
