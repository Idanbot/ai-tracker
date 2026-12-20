package analytics

import (
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// ModelCostRow holds API list price vs. real effective $/1M (raw and quota-adjusted) for a (provider, model, effort).
type ModelCostRow struct {
	Provider            string  `json:"provider"`
	Model               string  `json:"model"`
	Effort              string  `json:"effort"`
	InputTokens         int64   `json:"input_tokens"`
	CachedInputTokens   int64   `json:"cached_input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	ReasoningTokens     int64   `json:"reasoning_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	APIEquivUSD         float64 `json:"api_equiv_usd"`
	ListPriceInPer1M    float64 `json:"list_price_in_per_1m"`
	ListPriceOutPer1M   float64 `json:"list_price_out_per_1m"`
	RealRawInPer1M      float64 `json:"real_raw_in_per_1m"`
	RealRawOutPer1M     float64 `json:"real_raw_out_per_1m"`
	RealRawBlendedPer1M float64 `json:"real_raw_blended_per_1m"`
	RealAdjInPer1M      float64 `json:"real_adj_in_per_1m"`
	RealAdjOutPer1M     float64 `json:"real_adj_out_per_1m"`
	RealAdjBlendedPer1M float64 `json:"real_adj_blended_per_1m"`
	SavingsPct          float64 `json:"savings_pct"`
}

// ProviderROISummary compares subscription cost vs. API-equivalent value extracted.
type ProviderROISummary struct {
	Provider             string  `json:"provider"`
	MonthlyPriceUSD      float64 `json:"monthly_price_usd"`
	PeriodPlanCostUSD    float64 `json:"period_plan_cost_usd"`
	PlanCostSource       string  `json:"plan_cost_source"` // billing_history | estimated_rate
	PlanMonthsPaid       int     `json:"plan_months_paid"`
	TrackedAPIEquivUSD   float64 `json:"tracked_api_equiv_usd"`
	CacheSavedUSD        float64 `json:"cache_saved_usd"`
	TrackedQuotaShare    float64 `json:"tracked_quota_share"`
	QuotaAdjustedCostUSD float64 `json:"quota_adjusted_cost_usd"`
	RawEffectiveRatio    float64 `json:"raw_effective_ratio"`
	AdjEffectiveRatio    float64 `json:"adj_effective_ratio"`
	ROIMultiplier        float64 `json:"roi_multiplier"`
	SavingsPct           float64 `json:"savings_pct"`
	ExternalWeeklyPct    float64 `json:"external_weekly_pct"`
}

// PlanCostMeta carries an actual period subscription cost derived from billing history.
type PlanCostMeta struct {
	CostUSD    float64
	Source     string // billing_history | estimated_rate
	MonthsPaid int
}

// EventAPICost computes API list-price equivalent USD for a UsageEvent.
func EventAPICost(cfg *config.Config, e store.UsageEvent) float64 {
	price := cfg.LookupPrice(e.Provider, e.Model)
	return (float64(e.InputTokens)/1_000_000.0)*price.InputPer1M +
		(float64(e.CachedInputTokens)/1_000_000.0)*price.CachedInputPer1M +
		(float64(e.OutputTokens)/1_000_000.0)*price.OutputPer1M +
		(float64(e.ReasoningTokens)/1_000_000.0)*price.ReasoningPer1M
}

// ComputeCostAndROI computes per-provider ROI summaries and per-(provider, model, effort) effective $/1M costs.
// periodDays scales the monthly subscription price proportionally (e.g. 30d = 1.0x monthly).
func ComputeCostAndROI(
	cfg *config.Config,
	events []store.UsageEvent,
	externalWeeklyByProvider map[string]float64,
	trackedWeeklyPctByProvider map[string]float64,
	periodDays float64,
) (map[string]ProviderROISummary, []ModelCostRow) {
	return ComputeCostAndROIWithPlanCosts(cfg, events, externalWeeklyByProvider, trackedWeeklyPctByProvider, periodDays, nil)
}

// ComputeCostAndROIWithPlanCosts behaves like ComputeCostAndROI but lets callers supply
// billing-backed per-provider plan costs (e.g. from subscription_plans history).
func ComputeCostAndROIWithPlanCosts(
	cfg *config.Config,
	events []store.UsageEvent,
	externalWeeklyByProvider map[string]float64,
	trackedWeeklyPctByProvider map[string]float64,
	periodDays float64,
	planMetaByProvider map[string]PlanCostMeta,
) (map[string]ProviderROISummary, []ModelCostRow) {
	if periodDays <= 0 {
		periodDays = 30.0
	}
	scale := periodDays / 30.0

	type aggKey struct{ provider, model, effort string }
	rowsMap := map[aggKey]*ModelCostRow{}
	apiByProv := map[string]float64{}
	cacheSavedByProv := map[string]float64{}

	for _, e := range events {
		p := cfg.LookupPrice(e.Provider, e.Model)
		apiCost := e.APIEquivUSD
		if apiCost <= 0 {
			apiCost = EventAPICost(cfg, e)
		}
		apiByProv[e.Provider] += apiCost
		if e.CachedInputTokens > 0 && p.InputPer1M > p.CachedInputPer1M {
			cacheSavedByProv[e.Provider] += (float64(e.CachedInputTokens) / 1_000_000.0) * (p.InputPer1M - p.CachedInputPer1M)
		}
		k := aggKey{e.Provider, e.Model, e.Effort}
		r, ok := rowsMap[k]
		if !ok {
			r = &ModelCostRow{
				Provider:          e.Provider,
				Model:             e.Model,
				Effort:            e.Effort,
				ListPriceInPer1M:  p.InputPer1M,
				ListPriceOutPer1M: p.OutputPer1M,
			}
			rowsMap[k] = r
		}
		r.InputTokens += e.InputTokens
		r.CachedInputTokens += e.CachedInputTokens
		r.OutputTokens += e.OutputTokens
		r.ReasoningTokens += e.ReasoningTokens
		r.TotalTokens += e.InputTokens + e.CachedInputTokens + e.OutputTokens + e.ReasoningTokens
		r.APIEquivUSD += apiCost
	}

	rois := map[string]ProviderROISummary{}
	for provName, pc := range cfg.Providers {
		periodCost := pc.MonthlyPriceUSD * scale
		costSource := "estimated_rate"
		monthsPaid := int(scale)
		if monthsPaid < 1 {
			monthsPaid = 1
		}
		if meta, ok := planMetaByProvider[provName]; ok {
			periodCost = meta.CostUSD
			if meta.Source != "" {
				costSource = meta.Source
			}
			monthsPaid = meta.MonthsPaid
		}
		trackedAPI := apiByProv[provName]
		extPct := externalWeeklyByProvider[provName]
		trackedPct := trackedWeeklyPctByProvider[provName]
		share := 1.0
		if extPct > 0 && trackedPct+extPct > 0 {
			share = clamp(trackedPct/(trackedPct+extPct), 0.05, 1.0)
		} else if extPct > 0 && trackedAPI == 0 {
			share = 0.0
		}
		adjPlanCost := periodCost * share
		var rawRatio, adjRatio, roiMult, savings float64
		if trackedAPI > 0 {
			rawRatio = periodCost / trackedAPI
			adjRatio = adjPlanCost / trackedAPI
			if adjPlanCost > 0 {
				roiMult = trackedAPI / adjPlanCost
			}
			savings = (1.0 - adjRatio) * 100.0
		}
		rois[provName] = ProviderROISummary{
			Provider:             provName,
			MonthlyPriceUSD:      pc.MonthlyPriceUSD,
			PeriodPlanCostUSD:    periodCost,
			PlanCostSource:       costSource,
			PlanMonthsPaid:       monthsPaid,
			TrackedAPIEquivUSD:   trackedAPI,
			CacheSavedUSD:        cacheSavedByProv[provName],
			TrackedQuotaShare:    share,
			QuotaAdjustedCostUSD: adjPlanCost,
			RawEffectiveRatio:    rawRatio,
			AdjEffectiveRatio:    adjRatio,
			ROIMultiplier:        roiMult,
			SavingsPct:           savings,
			ExternalWeeklyPct:    extPct,
		}
	}

	var rows []ModelCostRow
	for _, r := range rowsMap {
		roi := rois[r.Provider]
		if roi.RawEffectiveRatio > 0 {
			r.RealRawInPer1M = r.ListPriceInPer1M * roi.RawEffectiveRatio
			r.RealRawOutPer1M = r.ListPriceOutPer1M * roi.RawEffectiveRatio
			if r.TotalTokens > 0 {
				r.RealRawBlendedPer1M = (r.APIEquivUSD * roi.RawEffectiveRatio) / (float64(r.TotalTokens) / 1_000_000.0)
			}
		}
		if roi.AdjEffectiveRatio > 0 {
			r.RealAdjInPer1M = r.ListPriceInPer1M * roi.AdjEffectiveRatio
			r.RealAdjOutPer1M = r.ListPriceOutPer1M * roi.AdjEffectiveRatio
			if r.TotalTokens > 0 {
				r.RealAdjBlendedPer1M = (r.APIEquivUSD * roi.AdjEffectiveRatio) / (float64(r.TotalTokens) / 1_000_000.0)
			}
			r.SavingsPct = (1.0 - roi.AdjEffectiveRatio) * 100.0
		}
		rows = append(rows, *r)
	}
	return rois, rows
}
