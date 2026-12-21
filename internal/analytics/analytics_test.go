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

func TestResetDetectionAndBucketIsolation(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "reset.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	r0 := t0.Add(5 * time.Hour)
	rSlide := r0.Add(65 * time.Minute)
	w0 := t0.Add(7 * 24 * time.Hour)

	// 1. Idle 0% -> 0% with sliding reset_5h_at must NOT trigger a 5h reset.
	idlePrev := &store.QuotaSnapshot{
		TS: t0, Provider: "opencode", BucketGroup: "opencode-go",
		Has5hWindow: true, Used5hPct: 0, Reset5hAt: &r0,
		HasWeeklyWindow: true, UsedWeeklyPct: 0, ResetWeeklyAt: &w0,
	}
	idleCurr := store.QuotaSnapshot{
		TS: t0.Add(time.Hour), Provider: "opencode", BucketGroup: "opencode-go",
		Has5hWindow: true, Used5hPct: 0, Reset5hAt: &rSlide,
		HasWeeklyWindow: true, UsedWeeklyPct: 0, ResetWeeklyAt: &w0,
	}
	recIdle, err := ReconcileSnapshot(s, idlePrev, idleCurr)
	if err != nil || recIdle.FiveHourResetDetected || len(recIdle.BucketEvents) != 0 {
		t.Fatalf("idle sliding window must not trigger 5h reset: %+v err=%v", recIdle, err)
	}

	// 2. Idle -> active 0% -> 48% with shifted reset_5h_at (+38m) must NOT trigger a 5h reset.
	rAct := r0.Add(38 * time.Minute)
	actCurr := store.QuotaSnapshot{
		TS: t0.Add(time.Hour), Provider: "codex", BucketGroup: "codex",
		Has5hWindow: true, Used5hPct: 48, Reset5hAt: &rAct,
	}
	actPrev := &store.QuotaSnapshot{
		TS: t0, Provider: "codex", BucketGroup: "codex",
		Has5hWindow: true, Used5hPct: 0, Reset5hAt: &r0,
	}
	recIdleAct, err := ReconcileSnapshot(s, actPrev, actCurr)
	if err != nil || recIdleAct.FiveHourResetDetected {
		t.Fatalf("idle->active transition must not trigger 5h reset: %+v err=%v", recIdleAct, err)
	}

	// 3. Active 48% -> 0% triggers reset with Prev5hUsedPct == 48.
	resetAfter := actCurr
	resetAfter.TS = t0.Add(6 * time.Hour)
	resetAfter.Used5hPct = 0
	rNext := rAct.Add(5 * time.Hour)
	resetAfter.Reset5hAt = &rNext
	recAct, err := ReconcileSnapshot(s, &actCurr, resetAfter)
	if err != nil || !recAct.FiveHourResetDetected || recAct.Prev5hUsedPct != 48 || len(recAct.BucketEvents) != 1 {
		t.Fatalf("expected active 5h reset with prev=48, got %+v err=%v", recAct, err)
	}

	// 4. Peak estimation: 82% on poll + 14% local events before reset => Prev5hUsedPct >= 95.
	pHigh := &store.QuotaSnapshot{
		TS: t0, Provider: "codex", BucketGroup: "codex",
		Has5hWindow: true, Used5hPct: 82, Reset5hAt: &r0,
	}
	if _, err := s.InsertUsageEvent(store.UsageEvent{
		Provider: "codex", EventID: "peak-1", TS: t0.Add(30 * time.Minute),
		Model: "gpt-6.2-sol", Effort: "high", InputTokens: 1000, Estimated5hPct: 14,
	}); err != nil {
		t.Fatal(err)
	}
	pAfter := store.QuotaSnapshot{
		TS: r0.Add(3 * time.Minute), Provider: "codex", BucketGroup: "codex",
		Has5hWindow: true, Used5hPct: 0, Reset5hAt: &rNext,
	}
	recPeak, err := ReconcileSnapshot(s, pHigh, pAfter)
	if err != nil || !recPeak.FiveHourResetDetected || recPeak.Prev5hUsedPct < 95 {
		t.Fatalf("expected peak >= 95 on fast reset, got %+v err=%v", recPeak, err)
	}

	// 5. Weekly reset on idle week (+7d jump at 0%) still triggers WeeklyResetDetected.
	wNext := w0.Add(7 * 24 * time.Hour)
	wCurr := idleCurr
	wCurr.ResetWeeklyAt = &wNext
	recW, err := ReconcileSnapshot(s, idlePrev, wCurr)
	if err != nil || !recW.WeeklyResetDetected {
		t.Fatalf("expected weekly reset on +7d jump at 0%%, got %+v err=%v", recW, err)
	}

	// 6. ForwardEstimate bucket isolation for Antigravity.
	if _, err := s.InsertUsageEvent(store.UsageEvent{
		Provider: "antigravity", EventID: "ag-gem", TS: t0.Add(10 * time.Minute),
		Model: "gemini-4-neon", Estimated5hPct: 30, EstimatedWeeklyPct: 5,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertUsageEvent(store.UsageEvent{
		Provider: "antigravity", EventID: "ag-cl", TS: t0.Add(12 * time.Minute),
		Model: "claude-opus-5-5", Estimated5hPct: 12, EstimatedWeeklyPct: 2,
	}); err != nil {
		t.Fatal(err)
	}
	gemSnap := store.QuotaSnapshot{TS: t0, Provider: "antigravity", BucketGroup: "gemini-models", Has5hWindow: true, HasWeeklyWindow: true, Reset5hAt: &r0, ResetWeeklyAt: &w0}
	clSnap := store.QuotaSnapshot{TS: t0, Provider: "antigravity", BucketGroup: "claude-and-gpt-models", Has5hWindow: true, HasWeeklyWindow: true, Reset5hAt: &r0, ResetWeeklyAt: &w0}
	g5, gw, _ := ForwardEstimate(s, gemSnap, t0.Add(time.Hour))
	c5, cw, _ := ForwardEstimate(s, clSnap, t0.Add(time.Hour))
	if g5 != 30 || gw != 5 || c5 != 12 || cw != 2 {
		t.Fatalf("expected isolated buckets gem=(30,5) claude=(12,2), got gem=(%.1f,%.1f) claude=(%.1f,%.1f)", g5, gw, c5, cw)
	}

	// 7. StartClockNudge gating.
	loc := time.UTC
	morning := time.Date(2026, 12, 21, 9, 5, 0, 0, loc)
	wFar := morning.Add(120 * time.Hour)
	wNear := morning.Add(48 * time.Hour)
	base := PlanInput{
		Now: morning, Has5hWindow: true, Current5hIdle: true, HasWeeklyWindow: true,
		CurrentWeeklyUsedPct: 10, LearnedWeeklyPctPer5h: 20, TargetRemainingPct: 5,
		UnderuseLeadHours: 48, UnderuseMinRemainingPct: 25,
		ActiveHours: config.HoursWindow{StartHour: 9, EndHour: 24}, Location: loc,
	}
	if pNil := EstimateWeeklyPlan(base); pNil.StartClockNudge {
		t.Fatal("expected StartClockNudge=false when WeeklyResetAt is nil")
	}
	base.WeeklyResetAt = &wFar
	if pFar := EstimateWeeklyPlan(base); pFar.StartClockNudge {
		t.Fatal("expected StartClockNudge=false when weekly reset > 72h and healthy pace")
	}
	base.WeeklyResetAt = &wNear
	if pNear := EstimateWeeklyPlan(base); !pNear.StartClockNudge {
		t.Fatal("expected StartClockNudge=true when weekly reset <= 72h")
	}
}

func TestMonthlyPlanAndProviderBurnRates(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	events := []store.UsageEvent{
		{Provider: "codex", ClientApp: "cli", HostID: "t14", TS: now, DurationMS: 600_000, Estimated5hPct: 25, EstimatedWeeklyPct: 5},
		{Provider: "codex", ClientApp: "cli", HostID: "t14", TS: now.Add(10 * time.Minute), DurationMS: 600_000, Estimated5hPct: 25, EstimatedWeeklyPct: 5},
		{Provider: "codex", ClientApp: "cli", HostID: "t14", TS: now.Add(20 * time.Minute), DurationMS: 600_000, Estimated5hPct: 25, EstimatedWeeklyPct: 5},
	}
	rates := ComputeProviderCodingBurnRates(events)
	r := rates["codex"]
	if math.Abs(r.ActiveHours-0.5) > 0.01 || math.Abs(r.PctWeeklyPerHour-30) > 0.5 {
		t.Fatalf("unexpected provider coding burn rate: %+v", r)
	}

	// WeeklyPlan exposes span hours & coding hours needed.
	wReset := now.Add(48 * time.Hour)
	wp := EstimateWeeklyPlan(PlanInput{
		Now: now, Has5hWindow: true, HasWeeklyWindow: true,
		CurrentWeeklyUsedPct: 35, WeeklyResetAt: &wReset,
		LearnedWeeklyPctPer5h: 20, TargetRemainingPct: 5,
		PctWeeklyPerCodingHour: r.PctWeeklyPerHour,
		ActiveHours:            config.HoursWindow{StartHour: 9, EndHour: 24}, Location: time.UTC,
	})
	if wp.Full5hResetsNeeded != 3 || math.Abs(wp.SpanHoursNeeded-15) > 0.01 || math.Abs(wp.FullBlockSpanHours-15) > 0.01 || math.Abs(wp.EstCodingHoursNeeded-2.0) > 0.01 {
		t.Fatalf("unexpected WeeklyPlan span/coding fields: %+v", wp)
	}

	// MonthlyPlan: OpenCode Go 2% used -> 93% to burn @ 50%/week = 1.86 wks -> 13.02d -> 1w + 6d.
	mReset := now.Add(15 * 24 * time.Hour)
	wNext := now.Add(6 * 24 * time.Hour)
	mp := EstimateMonthlyPlan(MonthlyPlanInput{
		Now: now, CurrentMonthlyUsedPct: 2, MonthlyResetAt: &mReset, WeeklyResetAt: &wNext,
		WeeklyShareOfMonthlyPct: 50, TargetRemainingPct: 5, PctMonthlyPerCodingHour: 3.1,
	})
	if mp.FullWeeklyChunksNeeded != 2 || mp.SpanFullWeeks != 1 || mp.SpanRemainderDays != 6 {
		t.Fatalf("expected 2 chunks / 1w+6d, got %+v", mp)
	}
	if mp.WeeklyCyclesFit != 3 || math.Abs(mp.EstCodingHoursNeeded-30.0) > 0.1 {
		t.Fatalf("expected 3 cycles fit and ~30h coding, got %+v", mp)
	}

	// Rollover edge: 1.98 wks -> 13.86d -> rounds remainder 7 -> 2w + 0d.
	mpRoll := EstimateMonthlyPlan(MonthlyPlanInput{
		Now: now, CurrentMonthlyUsedPct: 0, WeeklyShareOfMonthlyPct: 50, TargetRemainingPct: 1,
	})
	if mpRoll.SpanFullWeeks != 2 || mpRoll.SpanRemainderDays != 0 {
		t.Fatalf("expected 2w+0d rollover, got %+v", mpRoll)
	}

	// 1w + 1d case: 57.1% to burn @ 50%/week = 1.142 wks -> 8d -> 1w + 1d.
	mpOneDay := EstimateMonthlyPlan(MonthlyPlanInput{
		Now: now, CurrentMonthlyUsedPct: 37.9, WeeklyShareOfMonthlyPct: 50, TargetRemainingPct: 5,
	})
	if mpOneDay.SpanFullWeeks != 1 || mpOneDay.SpanRemainderDays != 1 {
		t.Fatalf("expected 1w+1d, got %+v", mpOneDay)
	}
}
