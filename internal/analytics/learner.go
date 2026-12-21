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
	Provider          string     `json:"provider"`
	BucketGroup       string     `json:"bucket_group"`
	FiveHourReset     bool       `json:"five_hour_reset"`
	WeeklyReset       bool       `json:"weekly_reset"`
	Prev5hUsedPct     float64    `json:"prev_5h_used_pct"`
	PrevWeeklyUsedPct float64    `json:"prev_weekly_used_pct"`
	New5hUsedPct      float64    `json:"new_5h_used_pct"`
	NewWeeklyUsedPct  float64    `json:"new_weekly_used_pct"`
	PrevReset5hAt     *time.Time `json:"prev_reset_5h_at,omitempty"`
	CurrReset5hAt     *time.Time `json:"curr_reset_5h_at,omitempty"`
	PrevResetWeeklyAt *time.Time `json:"prev_reset_weekly_at,omitempty"`
	CurrResetWeeklyAt *time.Time `json:"curr_reset_weekly_at,omitempty"`
}

// ReconciliationResult summarizes what happened when an official poll arrived.
type ReconciliationResult struct {
	External5hDeltaPct     float64            `json:"external_5h_delta_pct"`
	ExternalWeeklyDeltaPct float64            `json:"external_weekly_delta_pct"`
	UpdatedWeights         bool               `json:"updated_weights"`
	UpdatedWindowRatio     bool               `json:"updated_window_ratio"`
	FiveHourResetDetected  bool               `json:"five_hour_reset_detected"`
	WeeklyResetDetected    bool               `json:"weekly_reset_detected"`
	Prev5hUsedPct          float64            `json:"prev_5h_used_pct"`
	PrevWeeklyUsedPct      float64            `json:"prev_weekly_used_pct"`
	BucketEvents           []BucketResetEvent `json:"bucket_events,omitempty"`
}

// ReconcileSnapshot compares a newly arrived official/calibrated snapshot against the previous snapshot
// and local events since prev.TS:
//   - Attributes unexplained quota jumps to external_usage_events (work PC / web / phone / cloud tasks)
//     and skips weight updates when external drift dominates so the local model learner stays clean.
//   - Otherwise refines (provider, model, effort) weights via bounded EWMA.
//   - Tracks weekly % consumed per full 5h block when meaningful 5h blocks finish.
func ReconcileSnapshot(s *store.Store, prev *store.QuotaSnapshot, curr store.QuotaSnapshot) (ReconciliationResult, error) {
	var res ReconciliationResult
	if prev == nil {
		return res, nil
	}

	if curr.Has5hWindow && prev.Has5hWindow {
		res.FiveHourResetDetected = is5hWindowReset(prev.Reset5hAt, curr.Reset5hAt, prev.Used5hPct, curr.Used5hPct, curr.TS)
	}
	if curr.HasWeeklyWindow && prev.HasWeeklyWindow {
		res.WeeklyResetDetected = isWeeklyWindowReset(prev.ResetWeeklyAt, curr.ResetWeeklyAt, prev.UsedWeeklyPct, curr.UsedWeeklyPct, curr.TS)
	}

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
	if res.FiveHourResetDetected || res.WeeklyResetDetected {
		res.BucketEvents = append(res.BucketEvents, BucketResetEvent{
			Provider:          curr.Provider,
			BucketGroup:       curr.BucketGroup,
			FiveHourReset:     res.FiveHourResetDetected,
			WeeklyReset:       res.WeeklyResetDetected,
			Prev5hUsedPct:     peak5h,
			PrevWeeklyUsedPct: prev.UsedWeeklyPct,
			New5hUsedPct:      curr.Used5hPct,
			NewWeeklyUsedPct:  curr.UsedWeeklyPct,
			PrevReset5hAt:     prev.Reset5hAt,
			CurrReset5hAt:     curr.Reset5hAt,
			PrevResetWeeklyAt: prev.ResetWeeklyAt,
			CurrResetWeeklyAt: curr.ResetWeeklyAt,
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

			// Learn weekly_pct_per_full_5h when a meaningful 5h slice advanced weekly quota.
			if curr.Has5hWindow && prev.Has5hWindow && !res.FiveHourResetDetected {
				d5 := curr.Used5hPct - prev.Used5hPct
				if d5 >= 25.0 && actualWDelta >= 1.0 {
					observed := clamp((actualWDelta/d5)*100.0, 2.0, 100.0)
					if err := updateWindowRatio(s, curr.Provider, curr.BucketGroup, observed, curr.TS); err == nil {
						res.UpdatedWindowRatio = true
					}
				}
			}
		}
	}

	// 3. Update (provider, model, effort) weights only when local activity explains the delta.
	if !externalDominated && len(events) > 0 && totalWeighted >= 10_000 {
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
// tracked local usage accumulated since snap.TS.
func ForwardEstimate(s *store.Store, snap store.QuotaSnapshot, now time.Time) (est5h, estWeekly float64, err error) {
	est5h = snap.Used5hPct
	estWeekly = snap.UsedWeeklyPct

	if snap.Has5hWindow && snap.Reset5hAt != nil && !snap.Reset5hAt.IsZero() && snap.Reset5hAt.Year() > 1971 && !now.Before(*snap.Reset5hAt) {
		est5h = 0
	}
	if snap.HasWeeklyWindow && snap.ResetWeeklyAt != nil && !snap.ResetWeeklyAt.IsZero() && snap.ResetWeeklyAt.Year() > 1971 && !now.Before(*snap.ResetWeeklyAt) {
		estWeekly = 0
	}

	events, err := s.ListUsageEventsBetween(snap.Provider, snap.TS, now)
	if err != nil {
		return est5h, estWeekly, err
	}
	for _, ev := range events {
		if !EventMatchesBucket(snap.Provider, snap.BucketGroup, ev.Model) {
			continue
		}
		if snap.Has5hWindow {
			est5h += ev.Estimated5hPct
		}
		if snap.HasWeeklyWindow {
			estWeekly += ev.EstimatedWeeklyPct
		}
	}
	return clamp(est5h, 0, 100), clamp(estWeekly, 0, 100), nil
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

func updateWindowRatio(s *store.Store, provider, bucketGroup string, observed float64, now time.Time) error {
	existing, err := s.GetProviderWindowRatio(provider, bucketGroup)
	if err != nil {
		return err
	}
	_, _, defRatio := DefaultPriors(provider)
	if existing == nil {
		existing = &store.ProviderWindowRatio{
			Provider:       provider,
			BucketGroup:    bucketGroup,
			WeeklyPctPer5h: defRatio,
		}
	}
	const alpha = 0.25
	existing.WeeklyPctPer5h = (1-alpha)*existing.WeeklyPctPer5h + alpha*observed
	existing.SamplesSeen++
	existing.Confidence = math.Min(1.0, float64(existing.SamplesSeen)/8.0)
	existing.UpdatedAt = now
	return s.UpsertProviderWindowRatio(*existing)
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
