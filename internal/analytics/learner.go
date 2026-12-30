package analytics

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

// EventMatchesBucket reports whether a usage event for (provider, model) belongs to bucketGroup.
// For Antigravity, Gemini/default models map to gemini-models and Claude/GPT models map to claude-and-gpt-models.
func EventMatchesBucket(provider, bucketGroup, model string) bool {
	if !strings.EqualFold(provider, "antigravity") {
		return true
	}
	m := strings.ToLower(strings.TrimSpace(model))
	b := strings.ToLower(strings.TrimSpace(bucketGroup))
	isClaudeOrGPT := strings.Contains(m, "claude") ||
		strings.Contains(m, "gpt") ||
		strings.Contains(m, "opus") ||
		strings.Contains(m, "sonnet") ||
		strings.Contains(m, "haiku") ||
		strings.Contains(m, "fable") ||
		strings.HasPrefix(m, "o1") ||
		strings.HasPrefix(m, "o3") ||
		strings.HasPrefix(m, "o4")
	if strings.Contains(b, "claude") || strings.Contains(b, "gpt") {
		return isClaudeOrGPT
	}
	if strings.Contains(b, "gemini") {
		return !isClaudeOrGPT
	}
	return true
}

// WeightedTokens computes a normalized token weight combining input, cached input, output, and reasoning tokens.
func WeightedTokens(e store.UsageEvent) float64 {
	return float64(e.InputTokens) +
		0.1*float64(e.CachedInputTokens) +
		4.0*float64(e.OutputTokens) +
		4.0*float64(e.ReasoningTokens)
}

// DefaultPriors returns conservative cold-start priors for a provider.
func DefaultPriors(provider string) (pct5hPer1M, pctWeeklyPer1M, weeklyPctPerFull5h float64) {
	switch provider {
	case "codex":
		return 18.0, 4.0, 22.0
	case "antigravity":
		return 14.0, 3.0, 21.0
	case "opencode":
		return 10.0, 2.0, 20.0
	case "claude":
		return 20.0, 4.5, 22.5
	default:
		return 15.0, 3.3, 22.0
	}
}

// EstimateEventPct estimates the 5h and weekly quota percentages consumed by a single UsageEvent
// using learned weights if available, otherwise falling back to provider priors.
func EstimateEventPct(s *store.Store, e store.UsageEvent) (pct5h, pctWeekly float64, err error) {
	wt := WeightedTokens(e)
	if wt <= 0 {
		return 0, 0, nil
	}
	def5h, defW, _ := DefaultPriors(e.Provider)
	p5 := def5h
	pw := defW
	if s != nil {
		if w, err := s.GetModelWeight(e.Provider, e.Model, e.Effort); err != nil {
			return 0, 0, err
		} else if w != nil && w.Pct5hPer1MWeighted > 0 {
			p5 = w.Pct5hPer1MWeighted
			if w.PctWeeklyPer1MWeight > 0 {
				pw = w.PctWeeklyPer1MWeight
			}
		}
	}
	return clamp(wt/1_000_000.0*p5, 0, 100), clamp(wt/1_000_000.0*pw, 0, 100), nil
}

// BucketResetEvent captures per-bucket reset transitions and pre-reset peak usage.
type BucketResetEvent struct {
	Provider           string                   `json:"provider"`
	BucketGroup        string                   `json:"bucket_group"`
	FiveHourReset      bool                     `json:"five_hour_reset"`
	WeeklyReset        bool                     `json:"weekly_reset"`
	MonthlyReset       bool                     `json:"monthly_reset,omitempty"`
	Prev5hUsedPct      float64                  `json:"prev_5h_used_pct"`
	PrevWeeklyUsedPct  float64                  `json:"prev_weekly_used_pct"`
	PrevMonthlyUsedPct float64                  `json:"prev_monthly_used_pct,omitempty"`
	New5hUsedPct       float64                  `json:"new_5h_used_pct"`
	NewWeeklyUsedPct   float64                  `json:"new_weekly_used_pct"`
	NewMonthlyUsedPct  float64                  `json:"new_monthly_used_pct,omitempty"`
	PrevReset5hAt      *time.Time               `json:"prev_reset_5h_at,omitempty"`
	CurrReset5hAt      *time.Time               `json:"curr_reset_5h_at,omitempty"`
	PrevResetWeeklyAt  *time.Time               `json:"prev_reset_weekly_at,omitempty"`
	CurrResetWeeklyAt  *time.Time               `json:"curr_reset_weekly_at,omitempty"`
	PrevResetMonthlyAt *time.Time               `json:"prev_reset_monthly_at,omitempty"`
	CurrResetMonthlyAt *time.Time               `json:"curr_reset_monthly_at,omitempty"`
	SpecialReset       *store.SpecialResetEvent `json:"special_reset,omitempty"`
}

// ReconciliationResult summarizes what happened when an official poll arrived.
type ReconciliationResult struct {
	External5hDeltaPct     float64                   `json:"external_5h_delta_pct"`
	ExternalWeeklyDeltaPct float64                   `json:"external_weekly_delta_pct"`
	UpdatedWeights         bool                      `json:"updated_weights"`
	UpdatedWindowRatio     bool                      `json:"updated_window_ratio"`
	FiveHourResetDetected  bool                      `json:"five_hour_reset_detected"`
	WeeklyResetDetected    bool                      `json:"weekly_reset_detected"`
	MonthlyResetDetected   bool                      `json:"monthly_reset_detected,omitempty"`
	Prev5hUsedPct          float64                   `json:"prev_5h_used_pct"`
	PrevWeeklyUsedPct      float64                   `json:"prev_weekly_used_pct"`
	BucketEvents           []BucketResetEvent        `json:"bucket_events,omitempty"`
	SpecialResets          []store.SpecialResetEvent `json:"special_resets,omitempty"`
}

// ReconcileSnapshot compares a newly arrived official/calibrated snapshot against the previous snapshot
// and local events since prev.TS:
//   - Attributes unexplained quota jumps to external_usage_events (work PC / web / phone / cloud tasks)
//     and skips weight updates when external drift dominates so the local model learner stays clean.
//   - Otherwise refines (provider, model, effort) weights via bounded EWMA.
//   - Tracks 5h->weekly, weekly->monthly, and 5h->monthly conversion ratios via both cycle boundaries
//     and intra-block deltas so low/mid/high depletion bands adapt accurately.
func ReconcileSnapshot(s *store.Store, prev *store.QuotaSnapshot, curr store.QuotaSnapshot) (ReconciliationResult, error) {
	var res ReconciliationResult
	if prev == nil {
		if s != nil {
			initCycleBaselinesOnFirst(s, curr)
		}
		return res, nil
	}

	if curr.Has5hWindow && prev.Has5hWindow {
		res.FiveHourResetDetected = is5hWindowReset(prev.Reset5hAt, curr.Reset5hAt, prev.Used5hPct, curr.Used5hPct, curr.TS)
	}
	if curr.HasWeeklyWindow && prev.HasWeeklyWindow {
		res.WeeklyResetDetected = isWeeklyWindowReset(prev.ResetWeeklyAt, curr.ResetWeeklyAt, prev.UsedWeeklyPct, curr.UsedWeeklyPct, curr.TS)
	}
	monthlyResetDetected := false
	if curr.HasMonthlyWindow && prev.HasMonthlyWindow {
		monthlyResetDetected = isMonthlyWindowReset(prev.ResetMonthlyAt, curr.ResetMonthlyAt, prev.UsedMonthlyPct, curr.UsedMonthlyPct, curr.TS)
	}
	res.MonthlyResetDetected = monthlyResetDetected
	creditConsumed := prev.ResetCreditsCount > 0 && curr.ResetCreditsCount < prev.ResetCreditsCount

	// Detect sudden goodwill, user-consumed reset credits, or early unscheduled resets (>=1h early)
	// on the bucket's largest reset window ONLY (monthly > weekly; never 5h).
	specialReset := DetectLargestWindowSpecialReset(*prev, curr)
	if specialReset != nil {
		if s != nil {
			if inserted, id, ierr := s.InsertSpecialReset(*specialReset); ierr == nil && inserted {
				specialReset.ID = id
			}
		}
		res.SpecialResets = append(res.SpecialResets, *specialReset)
		if specialReset.WindowType == "weekly" {
			res.WeeklyResetDetected = true
		} else if specialReset.WindowType == "monthly" {
			monthlyResetDetected = true
			res.MonthlyResetDetected = true
		}
	}
	resetAnomaly := creditConsumed || specialReset != nil

	rawEvents, err := s.ListUsageEventsBetween(curr.Provider, prev.TS, curr.TS)
	if err != nil {
		return res, err
	}

	events := make([]store.UsageEvent, 0, len(rawEvents))
	peakEnd := curr.TS
	if prev.Reset5hAt != nil && prev.Reset5hAt.Year() > 1971 && prev.Reset5hAt.After(prev.TS) && prev.Reset5hAt.Before(peakEnd) {
		peakEnd = *prev.Reset5hAt
	}
	peak5h := prev.Used5hPct

	var tracked5hEst, trackedWeeklyEst float64
	var totalWeighted float64
	weightedByKey := map[modelEffortKey]float64{}
	for _, ev := range rawEvents {
		if !EventMatchesBucket(curr.Provider, curr.BucketGroup, ev.Model) {
			continue
		}
		events = append(events, ev)
		if !ev.TS.After(peakEnd) {
			peak5h += ev.Estimated5hPct
		}
		tracked5hEst += ev.Estimated5hPct
		trackedWeeklyEst += ev.EstimatedWeeklyPct
		wt := WeightedTokens(ev)
		totalWeighted += wt
		weightedByKey[modelEffortKey{ev.Model, ev.Effort}] += wt
	}
	peak5h = clamp(peak5h, 0, 100)
	res.Prev5hUsedPct = peak5h
	res.PrevWeeklyUsedPct = prev.UsedWeeklyPct
	if res.FiveHourResetDetected || res.WeeklyResetDetected || monthlyResetDetected || specialReset != nil {
		res.BucketEvents = append(res.BucketEvents, BucketResetEvent{
			Provider:           curr.Provider,
			BucketGroup:        curr.BucketGroup,
			FiveHourReset:      res.FiveHourResetDetected,
			WeeklyReset:        res.WeeklyResetDetected,
			MonthlyReset:       monthlyResetDetected,
			Prev5hUsedPct:      peak5h,
			PrevWeeklyUsedPct:  prev.UsedWeeklyPct,
			PrevMonthlyUsedPct: prev.UsedMonthlyPct,
			New5hUsedPct:       curr.Used5hPct,
			NewWeeklyUsedPct:   curr.UsedWeeklyPct,
			NewMonthlyUsedPct:  curr.UsedMonthlyPct,
			PrevReset5hAt:      prev.Reset5hAt,
			CurrReset5hAt:      curr.Reset5hAt,
			PrevResetWeeklyAt:  prev.ResetWeeklyAt,
			CurrResetWeeklyAt:  curr.ResetWeeklyAt,
			PrevResetMonthlyAt: prev.ResetMonthlyAt,
			CurrResetMonthlyAt: curr.ResetMonthlyAt,
			SpecialReset:       specialReset,
		})
	}

	// 1. Reconcile 5h window (same active block)
	externalDominated := false
	if curr.Has5hWindow && prev.Has5hWindow && !res.FiveHourResetDetected {
		actualDelta := curr.Used5hPct - prev.Used5hPct
		if actualDelta > 0 {
			if len(events) == 0 && actualDelta > 0.5 {
				externalDominated = true
				res.External5hDeltaPct = actualDelta
				_ = s.InsertExternalUsage(store.ExternalUsageEvent{
					TS:          curr.TS,
					Provider:    curr.Provider,
					BucketGroup: curr.BucketGroup,
					WindowType:  "5h",
					DeltaPct:    actualDelta,
					Note:        "external/untracked 5h usage (work PC, web, phone, or cloud)",
				})
			} else if actualDelta > math.Max(tracked5hEst*1.8+3.0, 5.0) {
				externalDominated = true
				ext := actualDelta - tracked5hEst
				if ext > 0.1 {
					res.External5hDeltaPct = ext
					_ = s.InsertExternalUsage(store.ExternalUsageEvent{
						TS:          curr.TS,
						Provider:    curr.Provider,
						BucketGroup: curr.BucketGroup,
						WindowType:  "5h",
						DeltaPct:    ext,
						Note:        "drift spike above tracked local 5h estimate",
					})
				}
			}
		}
	}

	// 2. Reconcile weekly window (same active week)
	if curr.HasWeeklyWindow && prev.HasWeeklyWindow && !res.WeeklyResetDetected {
		actualWDelta := curr.UsedWeeklyPct - prev.UsedWeeklyPct
		if actualWDelta > 0 {
			if len(events) == 0 && actualWDelta > 0.5 {
				externalDominated = true
				res.ExternalWeeklyDeltaPct = actualWDelta
				_ = s.InsertExternalUsage(store.ExternalUsageEvent{
					TS:          curr.TS,
					Provider:    curr.Provider,
					BucketGroup: curr.BucketGroup,
					WindowType:  "weekly",
					DeltaPct:    actualWDelta,
					Note:        "external/untracked weekly usage (work PC, web, phone, or cloud)",
				})
			} else if actualWDelta > math.Max(trackedWeeklyEst*1.8+3.0, 5.0) {
				externalDominated = true
				ext := actualWDelta - trackedWeeklyEst
				if ext > 0.1 {
					res.ExternalWeeklyDeltaPct = ext
					_ = s.InsertExternalUsage(store.ExternalUsageEvent{
						TS:          curr.TS,
						Provider:    curr.Provider,
						BucketGroup: curr.BucketGroup,
						WindowType:  "weekly",
						DeltaPct:    ext,
						Note:        "drift spike above tracked local weekly estimate",
					})
				}
			}

			// Learn ratios on intra-block deltas (>= 10% denominator) when no reset/credit/goodwill anomaly occurred.
			if !resetAnomaly && curr.Has5hWindow && prev.Has5hWindow && !res.FiveHourResetDetected {
				d5 := curr.Used5hPct - prev.Used5hPct
				if d5 >= 10.0 && actualWDelta >= 0.5 {
					if recordRatioSample(s, curr.Provider, curr.BucketGroup, RatioPair5hToWeekly, actualWDelta, d5, detectStepPrecision(prev.Used5hPct, curr.Used5hPct, prev.UsedWeeklyPct, curr.UsedWeeklyPct), "intra_poll", curr.TS) {
						res.UpdatedWindowRatio = true
					}
				}
			}
		}
	}

	// 2b. Reconcile monthly window ratios (weekly->monthly & 5h->monthly) + full cycle baselines.
	if !resetAnomaly && curr.HasMonthlyWindow && prev.HasMonthlyWindow && !monthlyResetDetected {
		actualMDelta := curr.UsedMonthlyPct - prev.UsedMonthlyPct
		if actualMDelta >= 0.5 {
			if curr.HasWeeklyWindow && prev.HasWeeklyWindow && !res.WeeklyResetDetected {
				dW := curr.UsedWeeklyPct - prev.UsedWeeklyPct
				if dW >= 10.0 {
					if recordRatioSample(s, curr.Provider, curr.BucketGroup, RatioPairWeeklyToMonthly, actualMDelta, dW, detectStepPrecision(prev.UsedWeeklyPct, curr.UsedWeeklyPct, prev.UsedMonthlyPct, curr.UsedMonthlyPct), "intra_poll", curr.TS) {
						res.UpdatedWindowRatio = true
					}
				}
			}
			if curr.Has5hWindow && prev.Has5hWindow && !res.FiveHourResetDetected {
				d5 := curr.Used5hPct - prev.Used5hPct
				if d5 >= 10.0 {
					if recordRatioSample(s, curr.Provider, curr.BucketGroup, RatioPair5hToMonthly, actualMDelta, d5, detectStepPrecision(prev.Used5hPct, curr.Used5hPct, prev.UsedMonthlyPct, curr.UsedMonthlyPct), "intra_poll", curr.TS) {
						res.UpdatedWindowRatio = true
					}
				}
			}
		}
	}

	archiveCompletedPeriodsOnReset(s, prev, curr, res.WeeklyResetDetected, monthlyResetDetected)
	if updateCycleBaselines(s, prev, curr, res.FiveHourResetDetected, res.WeeklyResetDetected, monthlyResetDetected, resetAnomaly) {
		res.UpdatedWindowRatio = true
	}

	// 3. Update (provider, model, effort) weights only when local activity explains the delta (skip on special resets).
	if !externalDominated && !resetAnomaly && len(events) > 0 && totalWeighted >= 10_000 {
		var d5, dw float64
		if curr.Has5hWindow && prev.Has5hWindow && !res.FiveHourResetDetected {
			d5 = curr.Used5hPct - prev.Used5hPct
		}
		if curr.HasWeeklyWindow && prev.HasWeeklyWindow && !res.WeeklyResetDetected {
			dw = curr.UsedWeeklyPct - prev.UsedWeeklyPct
		}
		if d5 > 0.5 || dw > 0.2 {
			// Attribute proportionally by weighted tokens in this reconciliation interval.
			for k, kw := range weightedByKey {
				share := kw / totalWeighted
				if share < 0.05 {
					continue
				}
				obs5 := -1.0
				obsW := -1.0
				if d5 > 0.5 {
					obs5 = clamp((d5*share)/(kw/1_000_000.0), 0.1, 500.0)
				}
				if dw > 0.2 {
					obsW = clamp((dw*share)/(kw/1_000_000.0), 0.05, 200.0)
				}
				if err := updateModelWeight(s, curr.Provider, k.model, k.effort, obs5, obsW, curr.TS); err != nil {
					return res, err
				}
				res.UpdatedWeights = true
			}
		}
	}

	return res, nil
}

// ForwardEstimate returns the live estimated used percentages for a snapshot by adding
// tracked local usage accumulated since snap.TS (or since the window reset time if rolled over).
func ForwardEstimate(s *store.Store, snap store.QuotaSnapshot, now time.Time) (est5h, estWeekly float64, err error) {
	est5h, estWeekly, _, err = ForwardEstimateAll(s, snap, 0, now)
	return est5h, estWeekly, err
}

// ForwardEstimateAll returns live estimated 5h, weekly, and monthly percentages, strictly
// excluding pre-reset events once any window reset timestamp has passed and applying learned
// model weights dynamically when available.
func ForwardEstimateAll(s *store.Store, snap store.QuotaSnapshot, weeklyToMonthlyPct float64, now time.Time) (est5h, estWeekly, estMonthly float64, err error) {
	est5h = snap.Used5hPct
	estWeekly = snap.UsedWeeklyPct
	estMonthly = snap.UsedMonthlyPct

	after5h := snap.TS
	afterWeekly := snap.TS
	afterMonthly := snap.TS

	if snap.Has5hWindow && snap.Reset5hAt != nil && !snap.Reset5hAt.IsZero() && snap.Reset5hAt.Year() > 1971 && !now.Before(*snap.Reset5hAt) {
		est5h = 0
		after5h = *snap.Reset5hAt
	}
	if snap.HasWeeklyWindow && snap.ResetWeeklyAt != nil && !snap.ResetWeeklyAt.IsZero() && snap.ResetWeeklyAt.Year() > 1971 && !now.Before(*snap.ResetWeeklyAt) {
		estWeekly = 0
		afterWeekly = *snap.ResetWeeklyAt
	}
	if snap.HasMonthlyWindow && snap.ResetMonthlyAt != nil && !snap.ResetMonthlyAt.IsZero() && snap.ResetMonthlyAt.Year() > 1971 && !now.Before(*snap.ResetMonthlyAt) {
		estMonthly = 0
		afterMonthly = *snap.ResetMonthlyAt
	}

	events, err := s.ListUsageEventsBetween(snap.Provider, snap.TS, now)
	if err != nil {
		return clamp(est5h, 0, 100), clamp(estWeekly, 0, 100), clamp(estMonthly, 0, 100), err
	}
	weights := LoadModelWeightMap(s)
	for _, ev := range events {
		if !EventMatchesBucket(snap.Provider, snap.BucketGroup, ev.Model) {
			continue
		}
		p5, pw := EffectiveEventPct(ev, weights)
		if snap.Has5hWindow && !ev.TS.Before(after5h) {
			est5h += p5
		}
		if snap.HasWeeklyWindow && !ev.TS.Before(afterWeekly) {
			estWeekly += pw
		}
		if snap.HasMonthlyWindow && weeklyToMonthlyPct > 0 && !ev.TS.Before(afterMonthly) {
			estMonthly += pw * (weeklyToMonthlyPct / 100.0)
		}
	}
	return clamp(est5h, 0, 100), clamp(estWeekly, 0, 100), clamp(estMonthly, 0, 100), nil
}

// ModelWeightKey uniquely indexes a learned ModelWeight.
type ModelWeightKey struct {
	Provider string
	Model    string
	Effort   string
}

// LoadModelWeightMap loads all learned model weights into a lookup map.
func LoadModelWeightMap(s *store.Store) map[ModelWeightKey]store.ModelWeight {
	if s == nil {
		return nil
	}
	rows, err := s.ListModelWeights()
	if err != nil || len(rows) == 0 {
		return nil
	}
	out := make(map[ModelWeightKey]store.ModelWeight, len(rows))
	for _, w := range rows {
		out[ModelWeightKey{Provider: w.Provider, Model: w.Model, Effort: w.Effort}] = w
	}
	return out
}

// EffectiveEventPct re-scores an event with the latest learned model weight when available
// and token counts are present, falling back cleanly to the stored event estimate.
func EffectiveEventPct(ev store.UsageEvent, weights map[ModelWeightKey]store.ModelWeight) (pct5h, pctWeekly float64) {
	if len(weights) > 0 {
		wt := WeightedTokens(ev)
		if wt > 0 {
			if w, ok := weights[ModelWeightKey{Provider: ev.Provider, Model: ev.Model, Effort: ev.Effort}]; ok && w.SamplesSeen > 0 && w.Pct5hPer1MWeighted > 0 {
				p5 := clamp(wt/1_000_000.0*w.Pct5hPer1MWeighted, 0, 100)
				pw := ev.EstimatedWeeklyPct
				if w.PctWeeklyPer1MWeight > 0 {
					pw = clamp(wt/1_000_000.0*w.PctWeeklyPer1MWeight, 0, 100)
				}
				return p5, pw
			}
		}
	}
	return ev.Estimated5hPct, ev.EstimatedWeeklyPct
}

type modelEffortKey struct {
	model  string
	effort string
}

func updateModelWeight(s *store.Store, provider, model, effort string, obs5, obsW float64, now time.Time) error {
	existing, err := s.GetModelWeight(provider, model, effort)
	if err != nil {
		return err
	}
	def5, defW, _ := DefaultPriors(provider)
	if existing == nil {
		existing = &store.ModelWeight{
			Provider:             provider,
			Model:                model,
			Effort:               effort,
			Pct5hPer1MWeighted:   def5,
			PctWeeklyPer1MWeight: defW,
		}
	}
	const alpha = 0.25
	if obs5 > 0 {
		existing.Pct5hPer1MWeighted = (1-alpha)*existing.Pct5hPer1MWeighted + alpha*obs5
	}
	if obsW > 0 {
		existing.PctWeeklyPer1MWeight = (1-alpha)*existing.PctWeeklyPer1MWeight + alpha*obsW
	}
	existing.SamplesSeen++
	existing.Confidence = math.Min(1.0, float64(existing.SamplesSeen)/10.0)
	existing.UpdatedAt = now
	return s.UpsertModelWeight(*existing)
}

func recordRatioSample(s *store.Store, provider, bucketGroup, pairType string, deltaNum, deltaDen, stepPrec float64, source string, now time.Time) bool {
	if s == nil || deltaDen <= 0 || deltaNum <= 0 {
		return false
	}
	ratio := clamp((deltaNum/deltaDen)*100.0, 1.0, 100.0)
	if err := s.InsertWindowRatioSample(store.WindowRatioSample{
		TS:            now,
		Provider:      provider,
		BucketGroup:   bucketGroup,
		PairType:      pairType,
		DeltaNum:      deltaNum,
		DeltaDen:      deltaDen,
		RatioPer100:   ratio,
		StepPrecision: stepPrec,
		Source:        source,
	}); err != nil {
		return false
	}
	if pairType == RatioPair5hToWeekly {
		samples, err := s.ListWindowRatioSamples(provider, bucketGroup, RatioPair5hToWeekly, 40)
		if err == nil && len(samples) > 0 {
			_, _, defRatio := DefaultPriors(provider)
			band := ComputeRatioBand(RatioPair5hToWeekly, samples, defRatio, false, nil, now)
			_ = s.UpsertProviderWindowRatio(store.ProviderWindowRatio{
				Provider:       provider,
				BucketGroup:    bucketGroup,
				WeeklyPctPer5h: band.MidPct,
				SamplesSeen:    band.SamplesSeen,
				Confidence:     band.Confidence,
				UpdatedAt:      now,
			})
		}
	}
	return true
}

func detectStepPrecision(vals ...float64) float64 {
	for _, v := range vals {
		if v == 0 {
			continue
		}
		if math.Abs(v-math.Round(v)) > 1e-6 {
			return 0.1
		}
	}
	return 1.0
}

func initCycleBaselinesOnFirst(s *store.Store, curr store.QuotaSnapshot) {
	if curr.Has5hWindow && (curr.HasWeeklyWindow || curr.HasMonthlyWindow) {
		_ = s.UpsertWindowCycleBaseline(store.WindowCycleBaseline{
			Provider:        curr.Provider,
			BucketGroup:     curr.BucketGroup,
			WindowType:      "5h",
			WindowResetAt:   curr.Reset5hAt,
			StartedAt:       curr.TS,
			Start5hPct:      curr.Used5hPct,
			StartWeeklyPct:  curr.UsedWeeklyPct,
			StartMonthlyPct: curr.UsedMonthlyPct,
			Peak5hPct:       curr.Used5hPct,
			PeakWeeklyPct:   curr.UsedWeeklyPct,
			PeakMonthlyPct:  curr.UsedMonthlyPct,
		})
	}
	if curr.HasWeeklyWindow && curr.HasMonthlyWindow {
		_ = s.UpsertWindowCycleBaseline(store.WindowCycleBaseline{
			Provider:        curr.Provider,
			BucketGroup:     curr.BucketGroup,
			WindowType:      "weekly",
			WindowResetAt:   curr.ResetWeeklyAt,
			StartedAt:       curr.TS,
			StartWeeklyPct:  curr.UsedWeeklyPct,
			StartMonthlyPct: curr.UsedMonthlyPct,
			PeakWeeklyPct:   curr.UsedWeeklyPct,
			PeakMonthlyPct:  curr.UsedMonthlyPct,
		})
	}
}

func sameResetWindow(a, b *time.Time, tol time.Duration) bool {
	if a == nil || b == nil || a.Year() <= 1971 || b.Year() <= 1971 {
		return true
	}
	diff := a.Sub(*b)
	if diff < 0 {
		diff = -diff
	}
	return diff <= tol
}

func updateCycleBaselines(
	s *store.Store,
	prev *store.QuotaSnapshot,
	curr store.QuotaSnapshot,
	reset5h, resetWeekly, resetMonthly, creditConsumed bool,
) bool {
	if s == nil {
		return false
	}
	updated := false

	// 1. 5h cycle baseline -> emits full-cycle 5h_to_weekly and 5h_to_monthly samples.
	if curr.Has5hWindow && (curr.HasWeeklyWindow || curr.HasMonthlyWindow) {
		base, _ := s.GetWindowCycleBaseline(curr.Provider, curr.BucketGroup, "5h")
		if reset5h {
			if base != nil && !base.SampleEmitted && !creditConsumed {
				d5 := base.Peak5hPct - base.Start5hPct
				if d5 >= 15.0 {
					if curr.HasWeeklyWindow && !resetWeekly {
						dW := base.PeakWeeklyPct - base.StartWeeklyPct
						if dW >= 1.0 {
							if recordRatioSample(s, curr.Provider, curr.BucketGroup, RatioPair5hToWeekly, dW, d5, detectStepPrecision(base.Start5hPct, base.Peak5hPct, base.StartWeeklyPct, base.PeakWeeklyPct), "cycle_boundary", curr.TS) {
								updated = true
							}
						}
					}
					if curr.HasMonthlyWindow && !resetMonthly {
						dM := base.PeakMonthlyPct - base.StartMonthlyPct
						if dM >= 0.5 {
							if recordRatioSample(s, curr.Provider, curr.BucketGroup, RatioPair5hToMonthly, dM, d5, detectStepPrecision(base.Start5hPct, base.Peak5hPct, base.StartMonthlyPct, base.PeakMonthlyPct), "cycle_boundary", curr.TS) {
								updated = true
							}
						}
					}
				}
			}
			_ = s.UpsertWindowCycleBaseline(store.WindowCycleBaseline{
				Provider:        curr.Provider,
				BucketGroup:     curr.BucketGroup,
				WindowType:      "5h",
				WindowResetAt:   curr.Reset5hAt,
				StartedAt:       curr.TS,
				Start5hPct:      curr.Used5hPct,
				StartWeeklyPct:  curr.UsedWeeklyPct,
				StartMonthlyPct: curr.UsedMonthlyPct,
				Peak5hPct:       curr.Used5hPct,
				PeakWeeklyPct:   curr.UsedWeeklyPct,
				PeakMonthlyPct:  curr.UsedMonthlyPct,
			})
		} else {
			needFresh := base == nil || resetWeekly || creditConsumed || (prev.Used5hPct < 1.0 && curr.Used5hPct >= 1.0 && base.Peak5hPct < 1.0)
			if !needFresh && base.Peak5hPct >= 1.0 && !sameResetWindow(base.WindowResetAt, curr.Reset5hAt, 20*time.Minute) {
				needFresh = true
			}
			if needFresh {
				start5, startW, startM := curr.Used5hPct, curr.UsedWeeklyPct, curr.UsedMonthlyPct
				if !resetWeekly && !creditConsumed && prev.Used5hPct < curr.Used5hPct {
					start5, startW, startM = prev.Used5hPct, prev.UsedWeeklyPct, prev.UsedMonthlyPct
				}
				base = &store.WindowCycleBaseline{
					Provider:        curr.Provider,
					BucketGroup:     curr.BucketGroup,
					WindowType:      "5h",
					WindowResetAt:   curr.Reset5hAt,
					StartedAt:       curr.TS,
					Start5hPct:      start5,
					StartWeeklyPct:  startW,
					StartMonthlyPct: startM,
					Peak5hPct:       curr.Used5hPct,
					PeakWeeklyPct:   curr.UsedWeeklyPct,
					PeakMonthlyPct:  curr.UsedMonthlyPct,
				}
			} else {
				if curr.Reset5hAt != nil && curr.Reset5hAt.Year() > 1971 {
					base.WindowResetAt = curr.Reset5hAt
				}
				if curr.Used5hPct >= base.Peak5hPct {
					base.Peak5hPct = curr.Used5hPct
					base.PeakWeeklyPct = curr.UsedWeeklyPct
					base.PeakMonthlyPct = curr.UsedMonthlyPct
				}
			}
			// Emit early once a 5h block reaches near-full capacity (>= 95% or >= 85% span) so the user doesn't wait for reset.
			d5 := base.Peak5hPct - base.Start5hPct
			if !base.SampleEmitted && !creditConsumed && (d5 >= 85.0 || (curr.Used5hPct >= 95.0 && d5 >= 25.0)) {
				emittedAny := false
				if curr.HasWeeklyWindow && !resetWeekly {
					dW := base.PeakWeeklyPct - base.StartWeeklyPct
					if dW >= 1.0 {
						if recordRatioSample(s, curr.Provider, curr.BucketGroup, RatioPair5hToWeekly, dW, d5, detectStepPrecision(base.Start5hPct, base.Peak5hPct, base.StartWeeklyPct, base.PeakWeeklyPct), "cycle_boundary", curr.TS) {
							emittedAny = true
							updated = true
						}
					}
				}
				if curr.HasMonthlyWindow && !resetMonthly {
					dM := base.PeakMonthlyPct - base.StartMonthlyPct
					if dM >= 0.5 {
						if recordRatioSample(s, curr.Provider, curr.BucketGroup, RatioPair5hToMonthly, dM, d5, detectStepPrecision(base.Start5hPct, base.Peak5hPct, base.StartMonthlyPct, base.PeakMonthlyPct), "cycle_boundary", curr.TS) {
							emittedAny = true
							updated = true
						}
					}
				}
				if emittedAny {
					base.SampleEmitted = true
				}
			}
			_ = s.UpsertWindowCycleBaseline(*base)
		}
	}

	// 2. Weekly cycle baseline -> emits full-cycle weekly_to_monthly samples.
	if curr.HasWeeklyWindow && curr.HasMonthlyWindow {
		base, _ := s.GetWindowCycleBaseline(curr.Provider, curr.BucketGroup, "weekly")
		if resetWeekly {
			if base != nil && !base.SampleEmitted && !resetMonthly && !creditConsumed {
				dW := base.PeakWeeklyPct - base.StartWeeklyPct
				dM := base.PeakMonthlyPct - base.StartMonthlyPct
				if dW >= 15.0 && dM >= 1.0 {
					if recordRatioSample(s, curr.Provider, curr.BucketGroup, RatioPairWeeklyToMonthly, dM, dW, detectStepPrecision(base.StartWeeklyPct, base.PeakWeeklyPct, base.StartMonthlyPct, base.PeakMonthlyPct), "cycle_boundary", curr.TS) {
						updated = true
					}
				}
			}
			_ = s.UpsertWindowCycleBaseline(store.WindowCycleBaseline{
				Provider:        curr.Provider,
				BucketGroup:     curr.BucketGroup,
				WindowType:      "weekly",
				WindowResetAt:   curr.ResetWeeklyAt,
				StartedAt:       curr.TS,
				StartWeeklyPct:  curr.UsedWeeklyPct,
				StartMonthlyPct: curr.UsedMonthlyPct,
				PeakWeeklyPct:   curr.UsedWeeklyPct,
				PeakMonthlyPct:  curr.UsedMonthlyPct,
			})
		} else {
			needFresh := base == nil || resetMonthly || creditConsumed || (prev.UsedWeeklyPct < 1.0 && curr.UsedWeeklyPct >= 1.0 && base.PeakWeeklyPct < 1.0)
			if needFresh {
				startW, startM := curr.UsedWeeklyPct, curr.UsedMonthlyPct
				if !resetMonthly && !creditConsumed && prev.UsedWeeklyPct < curr.UsedWeeklyPct {
					startW, startM = prev.UsedWeeklyPct, prev.UsedMonthlyPct
				}
				base = &store.WindowCycleBaseline{
					Provider:        curr.Provider,
					BucketGroup:     curr.BucketGroup,
					WindowType:      "weekly",
					WindowResetAt:   curr.ResetWeeklyAt,
					StartedAt:       curr.TS,
					StartWeeklyPct:  startW,
					StartMonthlyPct: startM,
					PeakWeeklyPct:   curr.UsedWeeklyPct,
					PeakMonthlyPct:  curr.UsedMonthlyPct,
				}
			} else {
				if curr.ResetWeeklyAt != nil && curr.ResetWeeklyAt.Year() > 1971 {
					base.WindowResetAt = curr.ResetWeeklyAt
				}
				if curr.UsedWeeklyPct >= base.PeakWeeklyPct {
					base.PeakWeeklyPct = curr.UsedWeeklyPct
					base.PeakMonthlyPct = curr.UsedMonthlyPct
				}
			}
			dW := base.PeakWeeklyPct - base.StartWeeklyPct
			dM := base.PeakMonthlyPct - base.StartMonthlyPct
			if !base.SampleEmitted && !resetMonthly && !creditConsumed && (dW >= 85.0 || (curr.UsedWeeklyPct >= 95.0 && dW >= 25.0)) && dM >= 1.0 {
				if recordRatioSample(s, curr.Provider, curr.BucketGroup, RatioPairWeeklyToMonthly, dM, dW, detectStepPrecision(base.StartWeeklyPct, base.PeakWeeklyPct, base.StartMonthlyPct, base.PeakMonthlyPct), "cycle_boundary", curr.TS) {
					base.SampleEmitted = true
					updated = true
				}
			}
			_ = s.UpsertWindowCycleBaseline(*base)
		}
	}

	return updated
}

func isMonthlyWindowReset(prevReset, currReset *time.Time, prevUsed, currUsed float64, currTS time.Time) bool {
	if prevReset != nil && currReset != nil && prevReset.Year() > 1971 && currReset.Year() > 1971 {
		if currReset.Sub(*prevReset) > 24*time.Hour {
			return true
		}
		if !currTS.Before(prevReset.Add(-5*time.Minute)) && currReset.Sub(*prevReset) > 10*time.Minute {
			return true
		}
	}
	if prevUsed >= 15.0 && currUsed+10.0 < prevUsed {
		return true
	}
	return false
}

func archiveCompletedPeriodsOnReset(s *store.Store, prev *store.QuotaSnapshot, curr store.QuotaSnapshot, resetWeekly, resetMonthly bool) {
	if s == nil || prev == nil {
		return
	}
	if resetWeekly && prev.HasWeeklyWindow {
		endAt := curr.TS.UTC()
		if prev.ResetWeeklyAt != nil && prev.ResetWeeklyAt.Year() > 1971 {
			endAt = quantizeTime(*prev.ResetWeeklyAt, 6*time.Hour)
		}
		startAt := endAt.Add(-7 * 24 * time.Hour)
		peak := clamp(prev.UsedWeeklyPct, 0, 100)
		if base, err := s.GetWindowCycleBaseline(curr.Provider, curr.BucketGroup, "weekly"); err == nil && base != nil && base.PeakWeeklyPct > peak {
			peak = clamp(base.PeakWeeklyPct, 0, 100)
		}
		_ = s.UpsertQuotaPeriodRecord(store.QuotaPeriodRecord{
			Provider:        curr.Provider,
			BucketGroup:     curr.BucketGroup,
			PeriodType:      "weekly",
			PeriodKey:       endAt.UTC().Format("2006-01-02"),
			StartAt:         startAt,
			EndAt:           endAt,
			PeakUsedPct:     round1(peak),
			SnapshotCount:   1,
			MonthlyMaxedOut: prev.HasMonthlyWindow && prev.UsedMonthlyPct >= 95.0,
			FinalizedAt:     curr.TS,
		})
	}
	if resetMonthly && prev.HasMonthlyWindow {
		endAt := curr.TS.UTC()
		if prev.ResetMonthlyAt != nil && prev.ResetMonthlyAt.Year() > 1971 {
			endAt = quantizeTime(*prev.ResetMonthlyAt, 24*time.Hour)
		}
		startAt := endAt.AddDate(0, -1, 0)
		_ = s.UpsertQuotaPeriodRecord(store.QuotaPeriodRecord{
			Provider:      curr.Provider,
			BucketGroup:   curr.BucketGroup,
			PeriodType:    "monthly",
			PeriodKey:     startAt.UTC().Format("2006-01"),
			StartAt:       startAt,
			EndAt:         endAt,
			PeakUsedPct:   round1(clamp(prev.UsedMonthlyPct, 0, 100)),
			SnapshotCount: 1,
			FinalizedAt:   curr.TS,
		})
	}
}

func is5hWindowReset(prevReset, currReset *time.Time, prevUsed, currUsed float64, currTS time.Time) bool {
	if prevUsed >= 5.0 && currUsed+5.0 < prevUsed {
		return true
	}
	if prevReset != nil && currReset != nil && prevReset.Year() > 1971 && currReset.Year() > 1971 {
		if !currTS.Before(prevReset.Add(-5*time.Minute)) && currReset.Sub(*prevReset) > 10*time.Minute && prevUsed > 0 {
			return true
		}
	}
	return false
}

func isWeeklyWindowReset(prevReset, currReset *time.Time, prevUsed, currUsed float64, currTS time.Time) bool {
	if prevReset != nil && currReset != nil && prevReset.Year() > 1971 && currReset.Year() > 1971 {
		if currReset.Sub(*prevReset) > 6*time.Hour {
			return true
		}
		if !currTS.Before(prevReset.Add(-5*time.Minute)) && currReset.Sub(*prevReset) > 10*time.Minute {
			return true
		}
	}
	if prevUsed >= 15.0 && currUsed+10.0 < prevUsed {
		return true
	}
	return false
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ConfidenceLabel returns a human-readable label for a learner confidence score [0..1].
func ConfidenceLabel(conf float64, samples int) string {
	if samples == 0 {
		return "prior estimate"
	}
	if conf < 0.4 {
		return fmt.Sprintf("low (%d samples)", samples)
	}
	if conf < 0.8 {
		return fmt.Sprintf("medium (%d samples)", samples)
	}
	return fmt.Sprintf("high (%d samples)", samples)
}
