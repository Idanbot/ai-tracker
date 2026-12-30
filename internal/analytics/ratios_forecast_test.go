package analytics

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func TestForwardEstimateExcludesPreResetEvents(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "fwd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	t0 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	r5 := t0.Add(1 * time.Hour) // 11:00
	rW := t0.Add(2 * time.Hour) // 12:00
	rM := t0.Add(3 * time.Hour) // 13:00

	snap := store.QuotaSnapshot{
		TS:               t0,
		Provider:         "opencode",
		BucketGroup:      "opencode-go",
		Source:           "official_poll",
		Has5hWindow:      true,
		Used5hPct:        80,
		Reset5hAt:        &r5,
		HasWeeklyWindow:  true,
		UsedWeeklyPct:    60,
		ResetWeeklyAt:    &rW,
		HasMonthlyWindow: true,
		UsedMonthlyPct:   40,
		ResetMonthlyAt:   &rM,
	}

	// Pre-5h-reset event at 10:30 (must be excluded from 5h after 11:00, included in weekly/monthly before their resets).
	_, _ = s.InsertUsageEvent(store.UsageEvent{
		Provider: "opencode", EventID: "pre-5h", TS: t0.Add(30 * time.Minute),
		Estimated5hPct: 15, EstimatedWeeklyPct: 4,
	})
	// Post-5h-reset event at 11:20 (must count in 5h, weekly, monthly at 11:30).
	_, _ = s.InsertUsageEvent(store.UsageEvent{
		Provider: "opencode", EventID: "post-5h", TS: t0.Add(80 * time.Minute),
		Estimated5hPct: 12, EstimatedWeeklyPct: 3,
	})

	// At 11:30: 5h reset happened at 11:00 -> only post-5h (12%) counts for 5h; weekly is 60+4+3=67; monthly is 40 + (4+3)*0.5 = 43.5.
	e5, eW, eM, err := ForwardEstimateAll(s, snap, 50, t0.Add(90*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(e5-12.0) > 0.01 {
		t.Fatalf("expected post-reset 5h=12.0 (excluding pre-reset 15%%), got %.2f", e5)
	}
	if math.Abs(eW-67.0) > 0.01 {
		t.Fatalf("expected weekly=67.0, got %.2f", eW)
	}
	if math.Abs(eM-43.5) > 0.01 {
		t.Fatalf("expected monthly=43.5, got %.2f", eM)
	}

	// At 12:30: weekly also reset at 12:00 -> weekly must be 0 (no events after 12:00).
	_, eW2, _, err := ForwardEstimateAll(s, snap, 50, t0.Add(150*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if eW2 != 0 {
		t.Fatalf("expected weekly=0 after weekly reset with no post-reset events, got %.2f", eW2)
	}
}

func TestCycleBoundaryRatioLearningUnderHourlyPolls(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "cycle.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	r5 := t0.Add(5 * time.Hour)
	rW := t0.Add(6 * 24 * time.Hour)
	rM := t0.Add(20 * 24 * time.Hour)

	// Hourly polls with +18% 5h per poll (previously NEVER learned because each poll was < 25%).
	// True ratio: 1 full 5h = 25% weekly, 1 full weekly = 50% monthly (so 1 full 5h = 12.5% monthly).
	steps := []struct {
		offH        int
		u5, uW, uM  float64
		reset5h     time.Time
		expectReset bool
	}{
		{0, 0, 20, 10, r5, false},
		{1, 18, 24.5, 12.25, r5, false},
		{2, 36, 29.0, 14.5, r5, false},
		{3, 54, 33.5, 16.75, r5, false},
		{4, 72, 38.0, 19.0, r5, false},
		{5, 96, 44.0, 22.0, r5, false},                  // triggers early cycle_boundary at >= 95%
		{6, 0, 44.0, 22.0, r5.Add(5 * time.Hour), true}, // reset should not duplicate already-emitted cycle
	}

	var prev *store.QuotaSnapshot
	for _, st := range steps {
		r5Copy := st.reset5h
		curr := store.QuotaSnapshot{
			TS:               t0.Add(time.Duration(st.offH) * time.Hour),
			Provider:         "opencode",
			BucketGroup:      "opencode-go",
			Source:           "official_poll",
			Has5hWindow:      true,
			Used5hPct:        st.u5,
			Reset5hAt:        &r5Copy,
			HasWeeklyWindow:  true,
			UsedWeeklyPct:    st.uW,
			ResetWeeklyAt:    &rW,
			HasMonthlyWindow: true,
			UsedMonthlyPct:   st.uM,
			ResetMonthlyAt:   &rM,
		}
		_, err := ReconcileSnapshot(s, prev, curr)
		if err != nil {
			t.Fatal(err)
		}
		c := curr
		prev = &c
	}

	samples5hW, err := s.ListWindowRatioSamples("opencode", "opencode-go", RatioPair5hToWeekly, 40)
	if err != nil {
		t.Fatal(err)
	}
	cycleCount := 0
	for _, sm := range samples5hW {
		if sm.Source == "cycle_boundary" {
			cycleCount++
			if math.Abs(sm.RatioPer100-25.0) > 0.2 {
				t.Fatalf("expected cycle_boundary 5h->weekly ratio ~25%%, got %.2f", sm.RatioPer100)
			}
		}
	}
	if cycleCount != 1 {
		t.Fatalf("expected exactly 1 cycle_boundary sample (no duplicate on reset), got %d (total=%d)", cycleCount, len(samples5hW))
	}

	prof := LoadBucketRatioProfile(s, cfg, *prev, true, t0.Add(7*time.Hour))
	if prof.FiveHToWeekly == nil || prof.WeeklyToMonthly == nil || prof.FiveHToMonthly == nil {
		t.Fatalf("expected full 5h/weekly/monthly ratio profile, got %+v", prof)
	}
	if prof.FiveHToWeekly.LowPct >= prof.FiveHToWeekly.HighPct {
		t.Fatalf("expected low < high ratio band, got %+v", prof.FiveHToWeekly)
	}
	if prof.FiveHToWeekly.MidPct <= 21.0 || prof.FiveHToWeekly.MidPct > 26.0 {
		t.Fatalf("expected blended mid ratio moved toward 25%% from 20%% prior, got %.2f", prof.FiveHToWeekly.MidPct)
	}
	if prof.TriangleWarning {
		t.Fatalf("expected consistent triangle (no warning), got divergence=%.1f%%", prof.TriangleDivergence)
	}
}

func TestRatioTriangleDivergenceWarning(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "tri.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	// 5h->weekly = 20%, weekly->monthly = 50% => implied 5h->monthly = 10%.
	// Direct 5h->monthly samples observed at 18% => clear divergence >= 15%.
	for i := 0; i < 3; i++ {
		ts := now.Add(-time.Duration(i+1) * 24 * time.Hour)
		_ = s.InsertWindowRatioSample(store.WindowRatioSample{
			TS: ts, Provider: "opencode", BucketGroup: "opencode-go",
			PairType: RatioPair5hToWeekly, DeltaNum: 20, DeltaDen: 100, RatioPer100: 20, Source: "cycle_boundary",
		})
		_ = s.InsertWindowRatioSample(store.WindowRatioSample{
			TS: ts, Provider: "opencode", BucketGroup: "opencode-go",
			PairType: RatioPairWeeklyToMonthly, DeltaNum: 50, DeltaDen: 100, RatioPer100: 50, Source: "cycle_boundary",
		})
		_ = s.InsertWindowRatioSample(store.WindowRatioSample{
			TS: ts, Provider: "opencode", BucketGroup: "opencode-go",
			PairType: RatioPair5hToMonthly, DeltaNum: 18, DeltaDen: 100, RatioPer100: 18, Source: "cycle_boundary",
		})
	}
	snap := store.QuotaSnapshot{
		Provider: "opencode", BucketGroup: "opencode-go",
		Has5hWindow: true, HasWeeklyWindow: true, HasMonthlyWindow: true,
	}
	prof := LoadBucketRatioProfile(s, cfg, snap, true, now)
	if !prof.TriangleWarning || prof.TriangleDivergence < 15 {
		t.Fatalf("expected triangle warning for 18%% direct vs 10%% implied, got %+v", prof)
	}
}

func TestWeeklyPlanPartialBlockFeasibilityAndMonthlyWeeklyCap(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, loc)
	r5 := now.Add(2 * time.Hour)      // active 5h block, 40% used -> 0.6 block left
	rW := now.Add(16 * time.Hour)     // only 2 waking blocks fit after 12:00 (12:00, 17:00, 22:00 = 3 -> let's test tight/impossible)
	rWShort := now.Add(9 * time.Hour) // resets at 19:00 -> after 12:00, blocks at 12:00 & 17:00 = 2 fresh blocks, total cap = 2.6 blocks

	band := RatioBand{
		PairType: RatioPair5hToWeekly,
		LowPct:   16,
		MidPct:   20,
		HighPct:  25,
	}
	populateInverse(&band)

	// Remaining weekly = 90%, target = 5% -> pctToBurn = 85%.
	// Exact blocks: low=85/25=3.4, mid=85/20=4.25, high=85/16=5.31.
	// Total capacity = 0.6 (current 5h) + 2 (fresh) = 2.6 < 3.4 -> impossible!
	// Min waste = 90 - 2.6*25 = 25%.
	wp := EstimateWeeklyPlan(PlanInput{
		Now:                  now,
		Has5hWindow:          true,
		Current5hUsedPct:     40,
		Current5hResetAt:     &r5,
		HasWeeklyWindow:      true,
		CurrentWeeklyUsedPct: 10,
		WeeklyResetAt:        &rWShort,
		RatioBand:            &band,
		TargetRemainingPct:   5,
		ActiveHours:          config.HoursWindow{StartHour: 9, EndHour: 24},
		Location:             loc,
	})
	if wp.Current5hRemainingFrac != 0.6 {
		t.Fatalf("expected Current5hRemainingFrac=0.6, got %.2f", wp.Current5hRemainingFrac)
	}
	if wp.Feasibility != "impossible" || !wp.UnderutilizationRisk {
		t.Fatalf("expected impossible + underutilization risk, got %+v", wp)
	}
	if wp.MinWasteAtResetPct < 20 {
		t.Fatalf("expected MinWasteAtResetPct >= 20, got %.1f", wp.MinWasteAtResetPct)
	}
	if wp.Fresh5hBlocksLow != 3 || wp.Fresh5hBlocksHigh != 5 {
		t.Fatalf("expected fresh blocks 3..5 after 0.6 partial credit, got %d..%d", wp.Fresh5hBlocksLow, wp.Fresh5hBlocksHigh)
	}
	_ = rW

	// Monthly weekly-cap constraint: 90% monthly remaining, current week already 90% used,
	// only 1 more weekly cycle fits (total 2 cycles: 0.1 + 1.0 = 1.1 weeks @ high 55% = 60.5% max burnable < 85%).
	rM := now.Add(8 * 24 * time.Hour)
	rWNext := now.Add(2 * 24 * time.Hour)
	wBand := RatioBandFromScalar(RatioPairWeeklyToMonthly, 50, 0.9, 5, true)
	fiveMoBand := RatioBandFromScalar(RatioPair5hToMonthly, 10, 0.8, 5, true)
	mp := EstimateMonthlyPlan(MonthlyPlanInput{
		Now:                   now,
		CurrentMonthlyUsedPct: 10,
		CurrentWeeklyUsedPct:  90,
		HasWeeklyWindow:       true,
		Has5hWindow:           true,
		MonthlyResetAt:        &rM,
		WeeklyResetAt:         &rWNext,
		RatioWeeklyToMonthly:  &wBand,
		Ratio5hToMonthly:      &fiveMoBand,
		TargetRemainingPct:    5,
	})
	if !mp.WeeklyCapConstrains || mp.Feasibility != "impossible" {
		t.Fatalf("expected monthly weekly-cap constraint, got %+v", mp)
	}
	if mp.Exact5hBlocksMid <= 0 || mp.Full5hBlocksHigh < mp.Full5hBlocksLow {
		t.Fatalf("expected valid chained 5h blocks on monthly plan, got %+v", mp)
	}
}

func TestWakingHoursTrajectoryForecastAndPreviousCycleGhost(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timezone = "UTC"
	cfg.ActiveHours = config.HoursWindow{StartHour: 9, EndHour: 22}

	now := time.Date(2026, 12, 22, 21, 0, 0, 0, time.UTC)
	r5 := now.Add(3 * time.Hour)
	rW := now.Add(48 * time.Hour)

	hist := []store.QuotaSnapshot{
		// Previous week point at exactly rW - 10d -> shifts +7d to rW - 3d (inside current week)
		{TS: rW.Add(-10 * 24 * time.Hour), Provider: "codex", BucketGroup: "codex", HasWeeklyWindow: true, UsedWeeklyPct: 35},
		{TS: now.Add(-24 * time.Hour), Provider: "codex", BucketGroup: "codex", Has5hWindow: true, Used5hPct: 20, HasWeeklyWindow: true, UsedWeeklyPct: 30},
		{TS: now.Add(-12 * time.Hour), Provider: "codex", BucketGroup: "codex", Has5hWindow: true, Used5hPct: 40, HasWeeklyWindow: true, UsedWeeklyPct: 42},
		{TS: now.Add(-1 * time.Hour), Provider: "codex", BucketGroup: "codex", Has5hWindow: true, Used5hPct: 50, Reset5hAt: &r5, HasWeeklyWindow: true, UsedWeeklyPct: 50, ResetWeeklyAt: &rW},
	}
	latest := hist[len(hist)-1]
	band := RatioBandFromScalar(RatioPair5hToWeekly, 20, 0.8, 5, false)
	eval := BucketEvaluation{
		Has5hWindow:        true,
		Estimated5hPct:     52,
		EstimatedWeeklyPct: 51,
		Ratios:             BucketRatioProfile{Provider: "codex", BucketGroup: "codex", FiveHToWeekly: &band},
		BurnRate:           ProviderCodingBurnRate{ActiveHours: 4, Pct5hPerHour: 18, PctWeeklyPerHour: 3.6},
	}

	cadence := BuildCadenceProfile(nil, nil, cfg.ActiveHours, time.UTC)
	// Quiet hours (22:00 -> 09:00) must contribute 0 waking hours in cold-start cadence.
	overnightEff := cadence.EffectiveWakingHours(
		time.Date(2026, 12, 22, 22, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC),
	)
	if overnightEff != 0 {
		t.Fatalf("expected 0 effective waking hours overnight, got %.2f", overnightEff)
	}

	fcs := BuildBucketWindowForecasts(ForecastInput{
		Now:          now,
		Config:       cfg,
		LatestSnaps:  []store.QuotaSnapshot{latest},
		HistorySnaps: hist,
		Evaluations:  map[string]BucketEvaluation{"codex|codex": eval},
		RecentActive: map[string]store.ProviderRecentActivity{"codex": {EventsCount: 2}},
		Cadence:      cadence,
	})
	if len(fcs) != 2 {
		t.Fatalf("expected 2 window forecasts (5h + weekly), got %d", len(fcs))
	}
	for _, fc := range fcs {
		if len(fc.Points) < 2 {
			t.Fatalf("expected multi-point forecast for %s, got %d", fc.Window, len(fc.Points))
		}
		for _, pt := range fc.Points {
			if pt.Low > pt.Mid+0.01 || pt.Mid > pt.High+0.01 {
				t.Fatalf("forecast ordering violated on %s: low=%.1f mid=%.1f high=%.1f", fc.Window, pt.Low, pt.Mid, pt.High)
			}
		}
		if fc.Window == "weekly" {
			// Verify overnight plateau: 00:00 -> 06:00 should not increase mid.
			var atMidnight, atSix float64
			for _, pt := range fc.Points {
				ts, _ := time.Parse(time.RFC3339, pt.TS)
				if ts.Hour() == 0 {
					atMidnight = pt.Mid
				}
				if ts.Hour() == 6 {
					atSix = pt.Mid
				}
			}
			if atMidnight > 0 && atSix > atMidnight+0.01 {
				t.Fatalf("expected overnight plateau between 00:00 (%.1f) and 06:00 (%.1f)", atMidnight, atSix)
			}
		}
	}

	ghost := BuildPreviousCycleWeeklySeries([]store.QuotaSnapshot{latest}, hist, now)
	if len(ghost) != 1 || ghost[0].Pct != 35 {
		t.Fatalf("expected 1 shifted previous-cycle weekly point at 35%%, got %+v", ghost)
	}
}

func TestBucketIsolatedWorkEstimatesAndDynamicWeights(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	events := []store.UsageEvent{
		{
			Provider: "antigravity", EventID: "g1", TS: now, ClientApp: "agy", HostID: "lap",
			Model: "gemini-4-neon", Effort: "high", InputTokens: 500_000, OutputTokens: 125_000, // 1M weighted
			DurationMS: 1800_000, Estimated5hPct: 10, EstimatedWeeklyPct: 2, APIEquivUSD: 3,
		},
		{
			Provider: "antigravity", EventID: "c1", TS: now.Add(30 * time.Minute), ClientApp: "agy", HostID: "lap",
			Model: "claude-5.5-sonnet", Effort: "high", InputTokens: 500_000, OutputTokens: 125_000, // 1M weighted
			DurationMS: 1800_000, Estimated5hPct: 10, EstimatedWeeklyPct: 2, APIEquivUSD: 4,
		},
	}
	bucketRems := []BucketRemaining{
		{Provider: "antigravity", BucketGroup: "gemini-models", Rem5hPct: 80, RemWeekly: 60},
		{Provider: "antigravity", BucketGroup: "claude-and-gpt-models", Rem5hPct: 20, RemWeekly: 10},
	}
	// Learned model weight overrides stale 10%/1M prior with 20%/1M for gemini-4-neon.
	weights := map[ModelWeightKey]store.ModelWeight{
		{Provider: "antigravity", Model: "gemini-4-neon", Effort: "high"}: {
			Provider: "antigravity", Model: "gemini-4-neon", Effort: "high",
			Pct5hPer1MWeighted: 20, PctWeeklyPer1MWeight: 4, SamplesSeen: 3,
		},
	}

	rows := ComputeWorkEstimatesDetailed(events, bucketRems, nil, nil, map[string]float64{"antigravity": 0.5}, weights)
	if len(rows) != 2 {
		t.Fatalf("expected 2 model rows, got %d", len(rows))
	}
	byModel := map[string]WorkEstimate{}
	for _, r := range rows {
		byModel[r.Model] = r
	}
	// gemini-4-neon: 0.5h active, re-scored 20% 5h => 40%/h => 80/40 = 2.0h left in gemini-models.
	if math.Abs(byModel["gemini-4-neon"].EstHoursLeft5h-2.0) > 0.05 {
		t.Fatalf("expected gemini-4-neon 2.0h left with dynamic weight & gemini bucket, got %.2f", byModel["gemini-4-neon"].EstHoursLeft5h)
	}
	// claude-5.5-sonnet: 0.5h active, 10% 5h => 20%/h => 20/20 = 1.0h left in claude-and-gpt-models (NOT 80/20=4h!).
	if math.Abs(byModel["claude-5.5-sonnet"].EstHoursLeft5h-1.0) > 0.05 {
		t.Fatalf("expected claude-5.5-sonnet 1.0h left in claude bucket, got %.2f", byModel["claude-5.5-sonnet"].EstHoursLeft5h)
	}
}
