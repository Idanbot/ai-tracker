package analytics

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func TestEstimateWeeklyPlanAndNo5hBypass(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, loc)
	weeklyReset := now.Add(40 * time.Hour)
	r5 := now.Add(2 * time.Hour)

	plan := EstimateWeeklyPlan(PlanInput{
		Now:                     now,
		Has5hWindow:             true,
		Current5hUsedPct:        30,
		Current5hResetAt:        &r5,
		HasWeeklyWindow:         true,
		CurrentWeeklyUsedPct:    35, // 65% remaining -> need to burn 60% to hit <5%
		WeeklyResetAt:           &weeklyReset,
		LearnedWeeklyPctPer5h:   20, // 60 / 20 = 3 full 5h resets
		LearnedSamples:          5,
		LearnedConfidence:       0.6,
		TargetRemainingPct:      5,
		UnderuseLeadHours:       48,
		UnderuseMinRemainingPct: 25,
		ActiveHours:             config.HoursWindow{StartHour: 9, EndHour: 24},
		Location:                loc,
	})
	if !plan.Has5hPlanner {
		t.Fatal("expected 5h planner enabled")
	}
	if plan.Full5hResetsNeeded != 3 {
		t.Fatalf("expected 3 full 5h resets needed, got %d", plan.Full5hResetsNeeded)
	}
	if !plan.UnderutilizationRisk {
		t.Fatal("expected underutilization risk inside 48h window")
	}
	if plan.Realistic5hBlocksFit <= 0 {
		t.Fatalf("expected positive realistic fitting blocks, got %d", plan.Realistic5hBlocksFit)
	}

	// Plans without 5h limit (e.g., Codex $100+ tier) must bypass 5h math.
	no5h := EstimateWeeklyPlan(PlanInput{
		Now:                     now,
		Has5hWindow:             false,
		HasWeeklyWindow:         true,
		CurrentWeeklyUsedPct:    50,
		WeeklyResetAt:           &weeklyReset,
		TargetRemainingPct:      5,
		UnderuseLeadHours:       48,
		UnderuseMinRemainingPct: 25,
		ActiveHours:             config.HoursWindow{StartHour: 9, EndHour: 24},
		Location:                loc,
	})
	if no5h.Has5hPlanner || no5h.Full5hResetsNeeded != 0 || no5h.Realistic5hBlocksFit != 0 {
		t.Fatalf("expected 5h math bypassed, got %+v", no5h)
	}
}

func TestCountFitting5hBlocksRespectsActiveHours(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, loc)
	weeklyReset := time.Date(2026, 12, 21, 9, 0, 0, 0, loc) // exactly 24h later
	// Active 09:00-24:00 -> blocks start at 09:00, 14:00, 19:00 => 3 blocks fit (next would be 00:00 -> snapped to 09:00 = end).
	got := CountFitting5hBlocks(now, nil, weeklyReset, config.HoursWindow{StartHour: 9, EndHour: 24}, loc)
	if got != 3 {
		t.Fatalf("expected 3 active blocks in 24h window, got %d", got)
	}
}

func TestReconcileSnapshotExternalDriftProtectsLearner(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "learner.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	reset5h := t0.Add(5 * time.Hour)
	resetW := t0.Add(7 * 24 * time.Hour)
	prev := &store.QuotaSnapshot{
		TS:              t0,
		Provider:        "codex",
		BucketGroup:     "codex",
		Has5hWindow:     true,
		Used5hPct:       10,
		Reset5hAt:       &reset5h,
		HasWeeklyWindow: true,
		UsedWeeklyPct:   20,
		ResetWeeklyAt:   &resetW,
	}

	// No local events, yet account jumped +15% (web/phone/work PC)
	currExternal := store.QuotaSnapshot{
		TS:              t1,
		Provider:        "codex",
		BucketGroup:     "codex",
		Has5hWindow:     true,
		Used5hPct:       25,
		Reset5hAt:       &reset5h,
		HasWeeklyWindow: true,
		UsedWeeklyPct:   23,
		ResetWeeklyAt:   &resetW,
	}
	rec, err := ReconcileSnapshot(s, prev, currExternal)
	if err != nil {
		t.Fatal(err)
	}
	if rec.External5hDeltaPct != 15 || rec.ExternalWeeklyDeltaPct != 3 || rec.UpdatedWeights {
		t.Fatalf("expected external attribution without polluting weights: %+v", rec)
	}

	// Now simulate local events explaining the next jump
	t2 := t1.Add(time.Hour)
	ev := store.UsageEvent{
		Provider:           "codex",
		EventID:            "e1",
		TS:                 t1.Add(20 * time.Minute),
		Model:              "gpt-6.1-terra",
		Effort:             "high",
		InputTokens:        400_000,
		OutputTokens:       50_000,
		Estimated5hPct:     10.8,
		EstimatedWeeklyPct: 2.4,
	}
	if _, err := s.InsertUsageEvent(ev); err != nil {
		t.Fatal(err)
	}
	currLocal := store.QuotaSnapshot{
		TS:              t2,
		Provider:        "codex",
		BucketGroup:     "codex",
		Has5hWindow:     true,
		Used5hPct:       38, // +13% vs 10.8% est -> local!
		Reset5hAt:       &reset5h,
		HasWeeklyWindow: true,
		UsedWeeklyPct:   26, // +3%
		ResetWeeklyAt:   &resetW,
	}
	rec2, err := ReconcileSnapshot(s, &currExternal, currLocal)
	if err != nil {
		t.Fatal(err)
	}
	if !rec2.UpdatedWeights {
		t.Fatalf("expected model weights updated on local activity: %+v", rec2)
	}
	w, err := s.GetModelWeight("codex", "gpt-6.1-terra", "high")
	if err != nil || w == nil || w.SamplesSeen != 1 {
		t.Fatalf("expected weight persisted with 1 sample, got %+v err=%v", w, err)
	}
}

func TestCostAndWorkEstimates(t *testing.T) {
	cfg := config.DefaultConfig()
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	events := []store.UsageEvent{
		{
			Provider:           "codex",
			EventID:            "1",
			TS:                 now,
			ClientApp:          "codex-cli",
			HostID:             "laptop",
			Model:              "gpt-6.1-terra",
			Effort:             "high",
			InputTokens:        4_000_000,
			OutputTokens:       500_000,
			DurationMS:         600_000,
			Estimated5hPct:     20,
			EstimatedWeeklyPct: 4,
			APIEquivUSD:        10.0,
		},
		{
			Provider:           "codex",
			EventID:            "2",
			TS:                 now.Add(5 * time.Minute),
			ClientApp:          "codex-cli",
			HostID:             "laptop",
			Model:              "gpt-6.1-terra",
			Effort:             "high",
			InputTokens:        4_000_000,
			OutputTokens:       500_000,
			DurationMS:         600_000,
			Estimated5hPct:     20,
			EstimatedWeeklyPct: 4,
			APIEquivUSD:        10.0,
		},
	}

	rois, rows := ComputeCostAndROI(cfg, events, map[string]float64{"codex": 8}, map[string]float64{"codex": 8}, 30)
	roi := rois["codex"]
	if math.Abs(roi.TrackedQuotaShare-0.5) > 0.01 {
		t.Fatalf("expected 0.5 tracked quota share, got %v", roi.TrackedQuotaShare)
	}
	if len(rows) != 1 || math.Abs(rows[0].RealRawInPer1M-1.25) > 0.01 || math.Abs(rows[0].RealAdjInPer1M-0.625) > 0.01 {
		t.Fatalf("unexpected cost row: %+v", rows)
	}

	work := ComputeWorkEstimates(events, map[string]float64{"codex": 60}, map[string]float64{"codex": 80}, map[string]float64{"codex": 0.5})
	if len(work) != 1 {
		t.Fatalf("expected 1 work estimate row, got %d", len(work))
	}
	// Each event duration is 10m (600s) -> 20m total = 1/3 hr
	if math.Abs(work[0].ActiveHours-(1.0/3.0)) > 0.02 {
		t.Fatalf("expected ~0.333 active hours, got %v", work[0].ActiveHours)
	}
	if math.Abs(work[0].Pct5hPerHour-120) > 2 {
		t.Fatalf("expected ~120%%/hr 5h burn rate, got %v", work[0].Pct5hPerHour)
	}

	// Verify billing-backed plan cost override + cache savings calculation.
	events[0].CachedInputTokens = 2_000_000
	rois2, _ := ComputeCostAndROIWithPlanCosts(cfg, events, nil, nil, 30, map[string]PlanCostMeta{
		"codex": {CostUSD: 6, Source: "billing_history", MonthsPaid: 1},
	})
	r2 := rois2["codex"]
	if r2.PlanCostSource != "billing_history" || r2.PeriodPlanCostUSD != 6 || r2.PlanMonthsPaid != 1 {
		t.Fatalf("expected billing_history override cost=6, got %+v", r2)
	}
	if r2.CacheSavedUSD <= 0 {
		t.Fatalf("expected positive CacheSavedUSD, got %v", r2.CacheSavedUSD)
	}
}
