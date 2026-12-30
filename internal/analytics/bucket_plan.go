package analytics

import (
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// BucketEvaluation is the single source of truth for a quota bucket's live forward estimates,
// learned/prior conversion ratios, weekly 5h-block plan, and optional monthly plan.
// Shared across Dashboard API, Morning Brief, Alert Loop, and Prometheus Exporter.
type BucketEvaluation struct {
	Has5hWindow        bool
	Idle5h             bool
	Estimated5hPct     float64
	EstimatedWeeklyPct float64
	EstimatedMonthly   float64
	Ratios             BucketRatioProfile
	BurnRate           ProviderCodingBurnRate
	WeeklyPlan         WeeklyPlan
	MonthlyPlan        *MonthlyPlan
}

// EffectiveHas5h resolves provider config has_5h_limit_override against snapshot metadata.
func EffectiveHas5h(cfg *config.Config, snap store.QuotaSnapshot) bool {
	has5h := snap.Has5hWindow
	if cfg == nil {
		return has5h
	}
	pc := cfg.Providers[snap.Provider]
	switch pc.Has5hLimitOverride {
	case "true":
		return true
	case "false":
		return false
	default:
		return has5h
	}
}

// EvaluateBucket computes forward estimates, ratio bands, coding burn rate, and weekly/monthly plans
// consistently for one quota bucket.
func EvaluateBucket(
	s *store.Store,
	cfg *config.Config,
	snap store.QuotaSnapshot,
	recentEvents []store.UsageEvent,
	weights map[ModelWeightKey]store.ModelWeight,
	now time.Time,
) BucketEvaluation {
	has5h := EffectiveHas5h(cfg, snap)
	ratios := LoadBucketRatioProfile(s, cfg, snap, has5h, now)

	wToMoPct := 0.0
	if ratios.WeeklyToMonthly != nil {
		wToMoPct = ratios.WeeklyToMonthly.MidPct
	} else if cfg != nil && cfg.Providers[snap.Provider].WeeklySharePct > 0 {
		wToMoPct = cfg.Providers[snap.Provider].WeeklySharePct
	}

	est5, estW, estM, _ := ForwardEstimateAll(s, snap, wToMoPct, now)
	idle5h := has5h && (snap.Reset5hAt == nil || snap.Reset5hAt.Year() <= 1971)

	burn := ComputeBucketCodingBurnRate(recentEvents, snap.Provider, snap.BucketGroup, weights)
	if burn.ActiveHours < 0.25 && len(recentEvents) > 0 {
		// Fall back to provider-wide coding burn rate when a specific sub-bucket has sparse history.
		if pb, ok := ComputeProviderCodingBurnRatesWithWeights(recentEvents, weights)[snap.Provider]; ok && pb.ActiveHours >= 0.25 {
			burn = pb
		}
	}

	var rVal, rConf float64
	var rSamples int
	if ratios.FiveHToWeekly != nil {
		rVal = ratios.FiveHToWeekly.MidPct
		rConf = ratios.FiveHToWeekly.Confidence
		rSamples = ratios.FiveHToWeekly.SamplesSeen
	}

	wp := EstimateWeeklyPlan(PlanInput{
		Now:                     now,
		Has5hWindow:             has5h,
		Current5hUsedPct:        est5,
		Current5hResetAt:        snap.Reset5hAt,
		Current5hIdle:           idle5h,
		HasWeeklyWindow:         snap.HasWeeklyWindow,
		CurrentWeeklyUsedPct:    estW,
		WeeklyResetAt:           snap.ResetWeeklyAt,
		LearnedWeeklyPctPer5h:   rVal,
		LearnedConfidence:       rConf,
		LearnedSamples:          rSamples,
		RatioBand:               ratios.FiveHToWeekly,
		TargetRemainingPct:      cfg.Alerts.WeeklyTargetRemainingPct,
		UnderuseLeadHours:       cfg.Alerts.WeeklyUnderuseLeadHours,
		UnderuseMinRemainingPct: cfg.Alerts.WeeklyUnderuseMinRemainingPct,
		PctWeeklyPerCodingHour:  burn.PctWeeklyPerHour,
		ActiveHours:             cfg.ActiveHours,
		Location:                cfg.Location(),
	})

	var mp *MonthlyPlan
	if snap.HasMonthlyWindow {
		wShare := wToMoPct
		if wShare <= 0 {
			wShare = 25.0
		}
		pctMonthPerHr := 0.0
		if burn.PctWeeklyPerHour > 0 {
			pctMonthPerHr = burn.PctWeeklyPerHour * (wShare / 100.0)
		}
		mPlan := EstimateMonthlyPlan(MonthlyPlanInput{
			Now:                     now,
			CurrentMonthlyUsedPct:   estM,
			CurrentWeeklyUsedPct:    estW,
			HasWeeklyWindow:         snap.HasWeeklyWindow,
			Has5hWindow:             has5h,
			MonthlyResetAt:          snap.ResetMonthlyAt,
			WeeklyResetAt:           snap.ResetWeeklyAt,
			WeeklyShareOfMonthlyPct: wShare,
			RatioWeeklyToMonthly:    ratios.WeeklyToMonthly,
			Ratio5hToMonthly:        ratios.FiveHToMonthly,
			TargetRemainingPct:      cfg.Alerts.WeeklyTargetRemainingPct,
			PctMonthlyPerCodingHour: pctMonthPerHr,
		})
		mp = &mPlan
	}

	return BucketEvaluation{
		Has5hWindow:        has5h,
		Idle5h:             idle5h,
		Estimated5hPct:     est5,
		EstimatedWeeklyPct: estW,
		EstimatedMonthly:   estM,
		Ratios:             ratios,
		BurnRate:           burn,
		WeeklyPlan:         wp,
		MonthlyPlan:        mp,
	}
}
