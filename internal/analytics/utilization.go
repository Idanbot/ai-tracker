package analytics

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// BucketUtilization summarizes 0-100% plan utilization for a single (provider, bucket_group).
type BucketUtilization struct {
	Provider                 string  `json:"provider"`
	DisplayName              string  `json:"display_name"`
	BucketGroup              string  `json:"bucket_group"`
	HasWeeklyWindow          bool    `json:"has_weekly_window"`
	HasMonthlyWindow         bool    `json:"has_monthly_window"`
	ScorePct                 float64 `json:"score_pct"`
	WeeklyScorePct           float64 `json:"weekly_score_pct"`
	MonthlyScorePct          float64 `json:"monthly_score_pct"`
	CurrentCycleUsedPct      float64 `json:"current_cycle_used_pct"`
	CurrentCycleProjectedPct float64 `json:"current_cycle_projected_pct"`
	CurrentCycleElapsedPct   float64 `json:"current_cycle_elapsed_pct"`
	CompletedWeeklyCount     int     `json:"completed_weekly_count"`
	CompletedMonthlyCount    int     `json:"completed_monthly_count"`
	AvgUnusedWeeklyPct       float64 `json:"avg_unused_weekly_pct"`
	AvgUnusedMonthlyPct      float64 `json:"avg_unused_monthly_pct"`
	BestCyclePct             float64 `json:"best_cycle_pct"`
	WorstCyclePct            float64 `json:"worst_cycle_pct"`
	BonusFreedPct            float64 `json:"bonus_freed_pct,omitempty"`
	SpecialResetsCount       int     `json:"special_resets_count,omitempty"`
	ScoreSource              string  `json:"score_source"` // historical | blended | current_cycle | idle
	Grade                    string  `json:"grade"`        // S | A | B | C | D | —
	Label                    string  `json:"label"`
}

// ProviderUtilization aggregates utilization across all buckets of a provider alongside subscription cost.
type ProviderUtilization struct {
	Provider         string              `json:"provider"`
	DisplayName      string              `json:"display_name"`
	MonthlyPriceUSD  float64             `json:"monthly_price_usd"`
	ScorePct         float64             `json:"score_pct"`
	WeeklyScorePct   float64             `json:"weekly_score_pct"`
	MonthlyScorePct  float64             `json:"monthly_score_pct"`
	UtilizedValueUSD float64             `json:"utilized_value_usd"`
	UnusedCostUSD    float64             `json:"unused_cost_usd"`
	Grade            string              `json:"grade"`
	Label            string              `json:"label"`
	Buckets          []BucketUtilization `json:"buckets"`
}

// UtilizationReport is the portfolio-wide 0-100% plan utilization score across all subscriptions.
type UtilizationReport struct {
	OverallScorePct     float64               `json:"overall_score_pct"`
	UnweightedScorePct  float64               `json:"unweighted_score_pct"`
	TotalMonthlyCostUSD float64               `json:"total_monthly_cost_usd"`
	UtilizedValueUSD    float64               `json:"utilized_value_usd"`
	UnusedCostUSD       float64               `json:"unused_cost_usd"`
	Grade               string                `json:"grade"`
	Label               string                `json:"label"`
	ScoringSummary      string                `json:"scoring_summary"`
	SpecialResets       SpecialResetsSummary  `json:"special_resets"`
	ByProvider          []ProviderUtilization `json:"by_provider"`
	ByBucket            []BucketUtilization   `json:"by_bucket"`
}

// UtilizationGrade maps a 0-100% utilization score to a grade and human-readable tier label.
func UtilizationGrade(scorePct float64) (grade, label string) {
	switch {
	case scorePct >= 90:
		return "S", "Maxed Out"
	case scorePct >= 75:
		return "A", "High Utilization"
	case scorePct >= 55:
		return "B", "Solid Pace"
	case scorePct >= 30:
		return "C", "Underutilized"
	case scorePct > 0.5:
		return "D", "Low Activity"
	default:
		return "—", "Idle"
	}
}

// ComputeUtilizationReport scores how fully each bucket, provider, and overall subscription portfolio
// utilizes its weekly and monthly limits (100% = maxing out every limit, 0% = completely idle).
func ComputeUtilizationReport(
	cfg *config.Config,
	billing BillingSummary,
	history []BucketPeriodHistory,
	evals map[string]BucketEvaluation,
	forecasts []BucketWindowForecast,
	now time.Time,
) UtilizationReport {
	fcMap := map[string]BucketWindowForecast{}
	for _, fc := range forecasts {
		fcMap[fc.Provider+"|"+fc.BucketGroup+"|"+fc.Window] = fc
	}

	activeMonthlyByProv := map[string]float64{}
	for _, bp := range billing.ByProvider {
		activeMonthlyByProv[bp.Provider] = bp.CurrentMonthlyUSD
	}

	var allBuckets []BucketUtilization
	byProvBuckets := map[string][]BucketUtilization{}

	for _, bh := range history {
		k := bh.Provider + "|" + bh.BucketGroup
		eval := evals[k]

		bu := computeBucketUtilization(bh, eval, fcMap, now)
		allBuckets = append(allBuckets, bu)
		byProvBuckets[bh.Provider] = append(byProvBuckets[bh.Provider], bu)
	}

	// Build provider rollups (include enabled providers with zero snapshots as 0% idle if paid, or only observed + enabled).
	provSet := map[string]bool{}
	for p := range byProvBuckets {
		provSet[p] = true
	}
	if cfg != nil {
		for p, pc := range cfg.Providers {
			if pc.Enabled {
				provSet[p] = true
			}
		}
	}
	provs := make([]string, 0, len(provSet))
	for p := range provSet {
		provs = append(provs, p)
	}
	sort.Strings(provs)

	var byProv []ProviderUtilization
	var weightedScoreSum, totalPrice, unweightedSum float64
	provCount := 0

	for _, p := range provs {
		pc := config.ProviderConf{}
		if cfg != nil {
			pc = cfg.Providers[p]
		}
		if cfg != nil && !pc.Enabled && len(byProvBuckets[p]) == 0 {
			continue
		}
		display := pc.DisplayName
		if display == "" {
			display = p
		}
		price := pc.MonthlyPriceUSD
		if bp, ok := activeMonthlyByProv[p]; ok && bp > 0 {
			price = bp
		}

		bList := byProvBuckets[p]
		var sumScore, sumW, sumM float64
		var cntW, cntM int
		for _, bu := range bList {
			sumScore += bu.ScorePct
			if bu.HasWeeklyWindow {
				sumW += bu.WeeklyScorePct
				cntW++
			}
			if bu.HasMonthlyWindow || bu.MonthlyScorePct > 0 {
				sumM += bu.MonthlyScorePct
				cntM++
			}
		}
		score := 0.0
		if len(bList) > 0 {
			score = round1(clamp(sumScore/float64(len(bList)), 0, 100))
		}
		wScore := 0.0
		if cntW > 0 {
			wScore = round1(clamp(sumW/float64(cntW), 0, 100))
		}
		mScore := 0.0
		if cntM > 0 {
			mScore = round1(clamp(sumM/float64(cntM), 0, 100))
		}

		utilUSD := round2(price * (score / 100.0))
		unusedUSD := round2(math.Max(0, price-utilUSD))
		grade, label := UtilizationGrade(score)

		byProv = append(byProv, ProviderUtilization{
			Provider:         p,
			DisplayName:      display,
			MonthlyPriceUSD:  round2(price),
			ScorePct:         score,
			WeeklyScorePct:   wScore,
			MonthlyScorePct:  mScore,
			UtilizedValueUSD: utilUSD,
			UnusedCostUSD:    unusedUSD,
			Grade:            grade,
			Label:            label,
			Buckets:          bList,
		})

		weightedScoreSum += score * price
		totalPrice += price
		unweightedSum += score
		provCount++
	}

	overall := 0.0
	unweighted := 0.0
	if provCount > 0 {
		unweighted = round1(clamp(unweightedSum/float64(provCount), 0, 100))
		if totalPrice > 0 {
			overall = round1(clamp(weightedScoreSum/totalPrice, 0, 100))
		} else {
			overall = unweighted
		}
	}
	utilTotal := round2(totalPrice * (overall / 100.0))
	unusedTotal := round2(math.Max(0, totalPrice-utilTotal))
	grade, label := UtilizationGrade(overall)

	summary := fmt.Sprintf("Cost-weighted across %d active plan(s) ($%.2f/mo): %.1f%% utilized", provCount, totalPrice, overall)
	if unusedTotal >= 0.5 {
		summary += fmt.Sprintf(" (~$%.2f/mo unused capacity)", unusedTotal)
	}

	// Collect unique special resets across buckets for portfolio-level bonus summary.
	seenSR := map[string]bool{}
	var allSR []store.SpecialResetEvent
	for _, bh := range history {
		srcCycles := bh.WeeklyCycles
		if bh.HasMonthlyWindow {
			srcCycles = bh.MonthlyCycles
		}
		for _, c := range srcCycles {
			for _, sr := range c.SpecialResets {
				key := fmt.Sprintf("%s|%s|%s|%d", sr.Provider, sr.BucketGroup, sr.WindowType, sr.TS.Unix())
				if !seenSR[key] {
					seenSR[key] = true
					allSR = append(allSR, sr)
				}
			}
		}
	}
	srSummary := SummarizeSpecialResets(allSR, now)

	return UtilizationReport{
		OverallScorePct:     overall,
		UnweightedScorePct:  unweighted,
		TotalMonthlyCostUSD: round2(totalPrice),
		UtilizedValueUSD:    utilTotal,
		UnusedCostUSD:       unusedTotal,
		Grade:               grade,
		Label:               label,
		ScoringSummary:      summary,
		SpecialResets:       srSummary,
		ByProvider:          byProv,
		ByBucket:            allBuckets,
	}
}

func computeBucketUtilization(
	bh BucketPeriodHistory,
	eval BucketEvaluation,
	fcMap map[string]BucketWindowForecast,
	now time.Time,
) BucketUtilization {
	bu := BucketUtilization{
		Provider:         bh.Provider,
		DisplayName:      bh.DisplayName,
		BucketGroup:      bh.BucketGroup,
		HasWeeklyWindow:  bh.HasWeeklyWindow,
		HasMonthlyWindow: bh.HasMonthlyWindow,
		ScoreSource:      "idle",
	}

	// Score completed weekly cycles (up to last 8 completed, excluding weeks capped out by an already-maxed monthly limit).
	// Cycles with mid-cycle goodwill/credit resets use EffectiveUsedPct (up to 100%) and cycles cut short
	// early by goodwill/credit resets use PaceNormalizedPct so unexpected provider resets never penalize your score.
	effectiveScoreForCycle := func(c QuotaPeriodEntry) float64 {
		v := c.PeakUsedPct
		if c.EffectiveUsedPct > v {
			v = c.EffectiveUsedPct
		}
		if c.InterruptedEarly && c.PaceNormalizedPct > v {
			v = c.PaceNormalizedPct
		}
		return clamp(v, 0, 100)
	}

	var compW []QuotaPeriodEntry
	var curW *QuotaPeriodEntry
	for i := range bh.WeeklyCycles {
		wc := bh.WeeklyCycles[i]
		bu.BonusFreedPct += wc.BonusFreedPct
		bu.SpecialResetsCount += wc.SpecialResetsCount
		if wc.IsCurrent {
			c := wc
			curW = &c
			continue
		}
		if len(compW) < 8 {
			compW = append(compW, wc)
		}
	}
	var sumW, sumWUnused float64
	countedW := 0
	for _, wc := range compW {
		if bh.HasMonthlyWindow && wc.MonthlyMaxedOut && wc.PeakUsedPct < 95 {
			// Do not penalize weekly score for weeks skipped after monthly cap was already exhausted.
			continue
		}
		sc := effectiveScoreForCycle(wc)
		sumW += sc
		sumWUnused += math.Max(0, 100.0-sc)
		countedW++
	}
	bu.CompletedWeeklyCount = countedW

	// Score completed native monthly cycles (up to last 6 completed).
	var compM []QuotaPeriodEntry
	var curM *QuotaPeriodEntry
	for i := range bh.MonthlyCycles {
		mc := bh.MonthlyCycles[i]
		if bh.HasMonthlyWindow {
			bu.BonusFreedPct += mc.BonusFreedPct
			bu.SpecialResetsCount += mc.SpecialResetsCount
		}
		if mc.IsCurrent {
			c := mc
			curM = &c
			continue
		}
		if len(compM) < 6 {
			compM = append(compM, mc)
		}
	}
	bu.BonusFreedPct = round1(bu.BonusFreedPct)
	var sumM, sumMUnused float64
	for _, mc := range compM {
		sc := effectiveScoreForCycle(mc)
		sumM += sc
		sumMUnused += math.Max(0, 100.0-sc)
	}
	if bh.HasMonthlyWindow {
		bu.CompletedMonthlyCount = len(compM)
	}

	// Current cycle actual, elapsed %, and forecast-projected % at reset.
	elapsedFrac := func(e *QuotaPeriodEntry) float64 {
		if e == nil || !e.EndAt.After(e.StartAt) {
			return 0.5
		}
		return clamp(now.Sub(e.StartAt).Hours()/e.EndAt.Sub(e.StartAt).Hours(), 0.05, 1.0)
	}

	fcW, hasFcW := fcMap[bh.Provider+"|"+bh.BucketGroup+"|weekly"]
	fcM, hasFcM := fcMap[bh.Provider+"|"+bh.BucketGroup+"|monthly"]

	curWUsed := eval.EstimatedWeeklyPct
	if curW != nil {
		if sc := effectiveScoreForCycle(*curW); sc > curWUsed {
			curWUsed = sc
		}
	}
	curWProj := curWUsed
	if hasFcW && fcW.ProjectedAtResetMid > curWProj {
		curWProj = fcW.ProjectedAtResetMid
	}
	wElap := elapsedFrac(curW)
	curWScore := clamp(wElap*curWUsed+(1.0-wElap)*curWProj, curWUsed, 100.0)
	if curWUsed < 0.5 && curWProj < 1.0 {
		curWScore = 0
	}

	curMUsed := eval.EstimatedMonthly
	if curM != nil {
		if sc := effectiveScoreForCycle(*curM); sc > curMUsed {
			curMUsed = sc
		}
	}
	curMProj := curMUsed
	if hasFcM && fcM.ProjectedAtResetMid > curMProj {
		curMProj = fcM.ProjectedAtResetMid
	}
	mElap := elapsedFrac(curM)
	curMScore := clamp(mElap*curMUsed+(1.0-mElap)*curMProj, curMUsed, 100.0)
	if curMUsed < 0.5 && curMProj < 1.0 {
		curMScore = 0
	}

	// Weekly score: completed average blended lightly with current cycle progress (weight = elapsed fraction).
	if countedW > 0 {
		histW := sumW / float64(countedW)
		bu.AvgUnusedWeeklyPct = round1(sumWUnused / float64(countedW))
		if curW != nil && (wElap >= 0.35 || curWUsed >= histW) {
			bu.WeeklyScorePct = round1(clamp((sumW+wElap*curWScore)/(float64(countedW)+wElap), 0, 100))
		} else {
			bu.WeeklyScorePct = round1(clamp(histW, 0, 100))
		}
	} else if bh.HasWeeklyWindow {
		bu.WeeklyScorePct = round1(curWScore)
		bu.AvgUnusedWeeklyPct = round1(math.Max(0, 100.0-curWUsed))
	}

	// Monthly score: native monthly average or derived weekly rollup.
	if bh.HasMonthlyWindow {
		if len(compM) > 0 {
			histM := sumM / float64(len(compM))
			bu.AvgUnusedMonthlyPct = round1(sumMUnused / float64(len(compM)))
			if curM != nil && (mElap >= 0.35 || curMUsed >= histM) {
				bu.MonthlyScorePct = round1(clamp((sumM+mElap*curMScore)/(float64(len(compM))+mElap), 0, 100))
			} else {
				bu.MonthlyScorePct = round1(clamp(histM, 0, 100))
			}
		} else {
			bu.MonthlyScorePct = round1(curMScore)
			bu.AvgUnusedMonthlyPct = round1(math.Max(0, 100.0-curMUsed))
		}
	} else {
		bu.MonthlyScorePct = bu.WeeklyScorePct
		bu.AvgUnusedMonthlyPct = bu.AvgUnusedWeeklyPct
	}

	// Binding bucket score: 100% when every weekly & monthly cap is maxed, 0% when idle.
	switch {
	case bh.HasMonthlyWindow && bh.HasWeeklyWindow:
		bu.CurrentCycleUsedPct = round1(curMUsed)
		bu.CurrentCycleProjectedPct = round1(curMProj)
		bu.CurrentCycleElapsedPct = round1(mElap * 100.0)
		if bu.MonthlyScorePct >= 98.0 {
			// Maxing out the monthly cap is 100% plan utilization regardless of remaining weeks.
			bu.ScorePct = bu.MonthlyScorePct
		} else {
			bu.ScorePct = round1(clamp(0.6*bu.MonthlyScorePct+0.4*bu.WeeklyScorePct, 0, 100))
		}
		switch {
		case bu.CompletedMonthlyCount > 0 && bu.CompletedWeeklyCount > 0:
			bu.ScoreSource = "historical"
		case bu.CompletedMonthlyCount > 0 || bu.CompletedWeeklyCount > 0:
			bu.ScoreSource = "blended"
		case bu.ScorePct > 0.5:
			bu.ScoreSource = "current_cycle"
		}
	case bh.HasWeeklyWindow:
		bu.CurrentCycleUsedPct = round1(curWUsed)
		bu.CurrentCycleProjectedPct = round1(curWProj)
		bu.CurrentCycleElapsedPct = round1(wElap * 100.0)
		bu.ScorePct = bu.WeeklyScorePct
		switch {
		case bu.CompletedWeeklyCount >= 2:
			bu.ScoreSource = "historical"
		case bu.CompletedWeeklyCount == 1:
			bu.ScoreSource = "blended"
		case bu.ScorePct > 0.5:
			bu.ScoreSource = "current_cycle"
		}
	default:
		bu.CurrentCycleUsedPct = round1(eval.Estimated5hPct)
		bu.CurrentCycleProjectedPct = round1(eval.Estimated5hPct)
		bu.ScorePct = round1(eval.Estimated5hPct)
		if bu.ScorePct > 0.5 {
			bu.ScoreSource = "current_cycle"
		}
	}

	// Track best / worst completed cycle peaks for quick context.
	best, worst := 0.0, 100.0
	seen := 0
	refCycles := compW
	if bh.HasMonthlyWindow && len(compM) > 0 {
		refCycles = compM
	}
	for _, c := range refCycles {
		if c.PeakUsedPct > best {
			best = c.PeakUsedPct
		}
		if c.PeakUsedPct < worst {
			worst = c.PeakUsedPct
		}
		seen++
	}
	if seen > 0 {
		bu.BestCyclePct = round1(best)
		bu.WorstCyclePct = round1(worst)
	} else {
		bu.BestCyclePct = bu.CurrentCycleUsedPct
		bu.WorstCyclePct = bu.CurrentCycleUsedPct
	}

	bu.Grade, bu.Label = UtilizationGrade(bu.ScorePct)
	return bu
}
