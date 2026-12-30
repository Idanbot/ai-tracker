package metrics

import (
	"math"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/poller"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// Exporter exposes strictly low-cardinality Prometheus metrics (never session_id or event_id).
type Exporter struct {
	registry *prometheus.Registry

	tokensTotal     *prometheus.GaugeVec
	apiUSDTotal     *prometheus.GaugeVec
	activeSecTotal  *prometheus.GaugeVec
	sessionsTotal   *prometheus.GaugeVec
	quotaUsed       *prometheus.GaugeVec
	quotaEstimated  *prometheus.GaugeVec
	quotaRemaining  *prometheus.GaugeVec
	quotaResetTS    *prometheus.GaugeVec
	quotaSecToReset *prometheus.GaugeVec
	quotaHas5h      *prometheus.GaugeVec
	externalPct     *prometheus.GaugeVec
	plannerNeeded   *prometheus.GaugeVec
	plannerNeedLow  *prometheus.GaugeVec
	plannerNeedHigh *prometheus.GaugeVec
	plannerFitting  *prometheus.GaugeVec
	learnedWeekly5h *prometheus.GaugeVec
	learnedLow5h    *prometheus.GaugeVec
	learnedHigh5h   *prometheus.GaugeVec
	learnedConf     *prometheus.GaugeVec
	forecastReset   *prometheus.GaugeVec
	effUSDPer1M     *prometheus.GaugeVec
	workTokPerHr    *prometheus.GaugeVec
	workPct5hPerHr  *prometheus.GaugeVec
	authOK          *prometheus.GaugeVec
	circuitOpen     *prometheus.GaugeVec
	schemaDrift     *prometheus.GaugeVec
	updateAvail     *prometheus.GaugeVec
	hostUpdateAvail *prometheus.GaugeVec
	lastPollTS      *prometheus.GaugeVec
	subTotalSpent   *prometheus.GaugeVec
	subMonthlyRate  *prometheus.GaugeVec
	subMonthsPaid   *prometheus.GaugeVec
	cacheHitRatio   *prometheus.GaugeVec
	acctLifetimeTok *prometheus.GaugeVec
	acctStreakDays  *prometheus.GaugeVec
	bucketUtilScore *prometheus.GaugeVec
	portfolioScore  prometheus.Gauge
}

// NewExporter creates a dedicated Prometheus registry and registers all ai_tracker_* metrics.
func NewExporter() *Exporter {
	reg := prometheus.NewRegistry()
	e := &Exporter{
		registry: reg,
		tokensTotal: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_tokens_total",
			Help: "Cumulative tokens tracked over the active 30-day window (low cardinality).",
		}, []string{"provider", "client_app", "host", "model", "effort", "token_type"}),
		apiUSDTotal: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_api_equivalent_usd_total",
			Help: "API list-price equivalent USD tracked over the active 30-day window.",
		}, []string{"provider", "client_app", "host", "model", "effort"}),
		activeSecTotal: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_active_seconds_total",
			Help: "Estimated active coding seconds over the active 30-day window.",
		}, []string{"provider", "client_app", "host", "model", "effort"}),
		sessionsTotal: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_sessions_total",
			Help: "Distinct session count over the active 30-day window.",
		}, []string{"provider", "client_app", "host"}),
		quotaUsed: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_quota_used_percent",
			Help: "Last official or calibrated quota used percentage.",
		}, []string{"provider", "bucket_group", "window"}),
		quotaEstimated: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_quota_estimated_percent",
			Help: "Forward-estimated live quota used percentage.",
		}, []string{"provider", "bucket_group", "window"}),
		quotaRemaining: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_quota_remaining_percent",
			Help: "Forward-estimated remaining quota percentage.",
		}, []string{"provider", "bucket_group", "window"}),
		quotaResetTS: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_quota_reset_timestamp_seconds",
			Help: "Unix timestamp of next quota window reset.",
		}, []string{"provider", "bucket_group", "window"}),
		quotaSecToReset: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_quota_seconds_until_reset",
			Help: "Seconds remaining until quota window resets.",
		}, []string{"provider", "bucket_group", "window"}),
		quotaHas5h: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_quota_has_5h_window",
			Help: "1 if the provider plan enforces a rolling 5-hour cap, 0 otherwise.",
		}, []string{"provider", "bucket_group"}),
		externalPct: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_external_untracked_percent_total",
			Help: "Cumulative quota percentage attributed to external/untracked clients.",
		}, []string{"provider", "bucket_group", "window"}),
		plannerNeeded: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_planner_5h_resets_needed",
			Help: "Estimated full 5h resets needed to bring weekly quota under target.",
		}, []string{"provider", "bucket_group"}),
		plannerNeedLow: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_planner_5h_resets_needed_low",
			Help: "Optimistic (fastest depletion) full 5h resets needed under high ratio bound.",
		}, []string{"provider", "bucket_group"}),
		plannerNeedHigh: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_planner_5h_resets_needed_high",
			Help: "Conservative (slowest depletion) full 5h resets needed under low ratio bound.",
		}, []string{"provider", "bucket_group"}),
		plannerFitting: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_planner_5h_blocks_fitting",
			Help: "Realistic 5h blocks fitting in active hours before weekly reset.",
		}, []string{"provider", "bucket_group"}),
		learnedWeekly5h: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_learned_weekly_pct_per_5h",
			Help: "Learned weekly percentage consumed per full 5h window (mid estimate).",
		}, []string{"provider", "bucket_group"}),
		learnedLow5h: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_learned_weekly_pct_per_5h_low",
			Help: "Lower bound of weekly percentage consumed per full 5h window.",
		}, []string{"provider", "bucket_group"}),
		learnedHigh5h: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_learned_weekly_pct_per_5h_high",
			Help: "Upper bound of weekly percentage consumed per full 5h window.",
		}, []string{"provider", "bucket_group"}),
		learnedConf: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_learned_confidence",
			Help: "Learner confidence score [0..1].",
		}, []string{"provider", "bucket_group"}),
		forecastReset: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_forecast_projected_reset_percent",
			Help: "Projected quota percentage used at window reset by scenario (low, mid, high).",
		}, []string{"provider", "bucket_group", "window", "scenario"}),
		effUSDPer1M: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_effective_usd_per_1m_tokens",
			Help: "Real effective USD paid per 1M tokens (raw or quota-adjusted).",
		}, []string{"provider", "model", "effort", "direction", "mode"}),
		workTokPerHr: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_work_tokens_per_hour",
			Help: "Estimated total tokens per active coding hour.",
		}, []string{"provider", "model", "effort"}),
		workPct5hPerHr: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_work_pct_5h_per_hour",
			Help: "Estimated 5-hour quota percent burned per active coding hour.",
		}, []string{"provider", "model", "effort"}),
		authOK: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_provider_auth_ok",
			Help: "1 if CLI auth is healthy, 0 if re-authentication is required.",
		}, []string{"provider"}),
		circuitOpen: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_provider_circuit_open",
			Help: "1 if provider polling circuit breaker is open.",
		}, []string{"provider"}),
		schemaDrift: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_provider_schema_drift",
			Help: "1 if CLI/DB schema drift was detected.",
		}, []string{"provider"}),
		updateAvail: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_provider_update_available",
			Help: "1 if a newer CLI version is available.",
		}, []string{"provider"}),
		hostUpdateAvail: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_host_cli_update_available",
			Help: "1 if a newer CLI version is available on a specific host machine.",
		}, []string{"provider", "host_id", "host_role"}),
		lastPollTS: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_last_poll_timestamp_seconds",
			Help: "Unix timestamp of last successful quota poll.",
		}, []string{"provider"}),
		subTotalSpent: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_subscription_total_spent_usd",
			Help: "Cumulative paid subscription spend across elapsed months per provider.",
		}, []string{"provider"}),
		subMonthlyRate: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_subscription_monthly_run_rate_usd",
			Help: "Active monthly subscription run-rate per provider.",
		}, []string{"provider"}),
		subMonthsPaid: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_subscription_months_paid",
			Help: "Total elapsed months paid per provider.",
		}, []string{"provider"}),
		cacheHitRatio: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_cache_hit_ratio",
			Help: "Fraction of input tokens served from cache [0..1] over the active 30-day window.",
		}, []string{"provider"}),
		acctLifetimeTok: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_account_lifetime_tokens",
			Help: "Account-wide lifetime tokens reported by official provider RPCs.",
		}, []string{"provider"}),
		acctStreakDays: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_account_streak_days",
			Help: "Current active day streak reported by official provider RPCs.",
		}, []string{"provider"}),
		bucketUtilScore: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ai_tracker_plan_utilization_score_percent",
			Help: "Plan utilization score [0..100] per provider bucket (100 = maxing weekly/monthly limits, 0 = idle).",
		}, []string{"provider", "bucket_group"}),
		portfolioScore: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "ai_tracker_portfolio_utilization_score_percent",
			Help: "Cost-weighted overall plan utilization score [0..100] across all enabled providers.",
		}),
	}
	reg.MustRegister(
		e.tokensTotal, e.apiUSDTotal, e.activeSecTotal, e.sessionsTotal,
		e.quotaUsed, e.quotaEstimated, e.quotaRemaining, e.quotaResetTS, e.quotaSecToReset, e.quotaHas5h,
		e.externalPct, e.plannerNeeded, e.plannerNeedLow, e.plannerNeedHigh, e.plannerFitting,
		e.learnedWeekly5h, e.learnedLow5h, e.learnedHigh5h, e.learnedConf, e.forecastReset,
		e.effUSDPer1M, e.workTokPerHr, e.workPct5hPerHr,
		e.authOK, e.circuitOpen, e.schemaDrift, e.updateAvail, e.hostUpdateAvail, e.lastPollTS,
		e.subTotalSpent, e.subMonthlyRate, e.subMonthsPaid, e.cacheHitRatio,
		e.acctLifetimeTok, e.acctStreakDays, e.bucketUtilScore, e.portfolioScore,
	)
	return e
}

// Handler returns the HTTP handler for /metrics after refreshing gauges from store.
func (e *Exporter) Handler(s *store.Store, getConfig func() *config.Config) http.Handler {
	base := promhttp.HandlerFor(e.registry, promhttp.HandlerOpts{})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.Refresh(s, getConfig(), time.Now().UTC())
		base.ServeHTTP(w, r)
	})
}

// Refresh recomputes all Prometheus gauges from the current SQLite state.
func (e *Exporter) Refresh(s *store.Store, cfg *config.Config, now time.Time) {
	e.tokensTotal.Reset()
	e.apiUSDTotal.Reset()
	e.activeSecTotal.Reset()
	e.sessionsTotal.Reset()
	e.quotaUsed.Reset()
	e.quotaEstimated.Reset()
	e.quotaRemaining.Reset()
	e.quotaResetTS.Reset()
	e.quotaSecToReset.Reset()
	e.quotaHas5h.Reset()
	e.externalPct.Reset()
	e.plannerNeeded.Reset()
	e.plannerNeedLow.Reset()
	e.plannerNeedHigh.Reset()
	e.plannerFitting.Reset()
	e.learnedWeekly5h.Reset()
	e.learnedLow5h.Reset()
	e.learnedHigh5h.Reset()
	e.learnedConf.Reset()
	e.forecastReset.Reset()
	e.effUSDPer1M.Reset()
	e.workTokPerHr.Reset()
	e.workPct5hPerHr.Reset()
	e.authOK.Reset()
	e.circuitOpen.Reset()
	e.schemaDrift.Reset()
	e.updateAvail.Reset()
	e.hostUpdateAvail.Reset()
	e.lastPollTS.Reset()
	e.subTotalSpent.Reset()
	e.subMonthlyRate.Reset()
	e.subMonthsPaid.Reset()
	e.cacheHitRatio.Reset()
	e.acctLifetimeTok.Reset()
	e.acctStreakDays.Reset()
	e.bucketUtilScore.Reset()
	e.portfolioScore.Set(0)

	since30d := now.AddDate(0, 0, -30)
	events, err := s.ListUsageEventsSince("", since30d)
	if err != nil {
		return
	}

	weights := analytics.LoadModelWeightMap(s)
	type dimKey struct{ provider, client, host, model, effort string }
	tokMap := map[dimKey][4]float64{}
	usdMap := map[dimKey]float64{}
	secMap := map[dimKey]float64{}
	trackedWeeklyByProv := map[string]float64{}
	for _, ev := range events {
		k := dimKey{ev.Provider, ev.ClientApp, ev.HostID, ev.Model, ev.Effort}
		cur := tokMap[k]
		cur[0] += float64(ev.InputTokens)
		cur[1] += float64(ev.CachedInputTokens)
		cur[2] += float64(ev.OutputTokens)
		cur[3] += float64(ev.ReasoningTokens)
		tokMap[k] = cur
		cost := ev.APIEquivUSD
		if cost <= 0 {
			cost = analytics.EventAPICost(cfg, ev)
		}
		usdMap[k] += cost
		dur := float64(ev.DurationMS) / 1000.0
		if dur < 15 {
			dur = 15
		}
		secMap[k] += dur
		_, pw := analytics.EffectiveEventPct(ev, weights)
		trackedWeeklyByProv[ev.Provider] += pw
	}
	for k, v := range tokMap {
		e.tokensTotal.WithLabelValues(k.provider, k.client, k.host, k.model, k.effort, "input").Set(v[0])
		e.tokensTotal.WithLabelValues(k.provider, k.client, k.host, k.model, k.effort, "cached_input").Set(v[1])
		e.tokensTotal.WithLabelValues(k.provider, k.client, k.host, k.model, k.effort, "output").Set(v[2])
		e.tokensTotal.WithLabelValues(k.provider, k.client, k.host, k.model, k.effort, "reasoning").Set(v[3])
		e.apiUSDTotal.WithLabelValues(k.provider, k.client, k.host, k.model, k.effort).Set(usdMap[k])
		e.activeSecTotal.WithLabelValues(k.provider, k.client, k.host, k.model, k.effort).Set(secMap[k])
	}

	if sessCounts, err := s.CountSessionsSince(since30d); err == nil {
		for _, sc := range sessCounts {
			e.sessionsTotal.WithLabelValues(sc.Provider, sc.ClientApp, sc.HostID).Set(float64(sc.Sessions))
		}
	}

	extTotals, _ := s.SumExternalUsageSinceByBucket(since30d)
	extWeeklyByProv := map[string]float64{}
	for _, ext := range extTotals {
		e.externalPct.WithLabelValues(ext.Provider, ext.BucketGroup, ext.WindowType).Set(ext.DeltaPct)
		if ext.WindowType == "weekly" {
			extWeeklyByProv[ext.Provider] += ext.DeltaPct
		}
	}

	snaps, _ := s.LatestQuotaSnapshots()
	snaps = store.FilterAuthoritativeSnapshots(snaps)
	rem5ByProv := map[string]float64{}
	remWByProv := map[string]float64{}
	bucketRems := make([]analytics.BucketRemaining, 0, len(snaps))
	evals := make(map[string]analytics.BucketEvaluation, len(snaps))
	for _, snap := range snaps {
		eval := analytics.EvaluateBucket(s, cfg, snap, events, weights, now)
		evals[snap.Provider+"|"+snap.BucketGroup] = eval
		est5, estW, estM := eval.Estimated5hPct, eval.EstimatedWeeklyPct, eval.EstimatedMonthly
		br := analytics.BucketRemaining{Provider: snap.Provider, BucketGroup: snap.BucketGroup}
		if eval.Has5hWindow {
			e.quotaHas5h.WithLabelValues(snap.Provider, snap.BucketGroup).Set(1)
			e.quotaUsed.WithLabelValues(snap.Provider, snap.BucketGroup, "5h").Set(snap.Used5hPct)
			e.quotaEstimated.WithLabelValues(snap.Provider, snap.BucketGroup, "5h").Set(est5)
			e.quotaRemaining.WithLabelValues(snap.Provider, snap.BucketGroup, "5h").Set(math.Max(0, 100-est5))
			rem := math.Max(0, 100-est5)
			br.Rem5hPct = rem
			if cur, ok := rem5ByProv[snap.Provider]; !ok || rem < cur {
				rem5ByProv[snap.Provider] = rem
			}
			if snap.Reset5hAt != nil && snap.Reset5hAt.Year() > 1971 {
				e.quotaResetTS.WithLabelValues(snap.Provider, snap.BucketGroup, "5h").Set(float64(snap.Reset5hAt.Unix()))
				e.quotaSecToReset.WithLabelValues(snap.Provider, snap.BucketGroup, "5h").Set(math.Max(0, snap.Reset5hAt.Sub(now).Seconds()))
			}
		} else {
			e.quotaHas5h.WithLabelValues(snap.Provider, snap.BucketGroup).Set(0)
		}
		if snap.HasWeeklyWindow {
			e.quotaUsed.WithLabelValues(snap.Provider, snap.BucketGroup, "weekly").Set(snap.UsedWeeklyPct)
			e.quotaEstimated.WithLabelValues(snap.Provider, snap.BucketGroup, "weekly").Set(estW)
			e.quotaRemaining.WithLabelValues(snap.Provider, snap.BucketGroup, "weekly").Set(math.Max(0, 100-estW))
			rem := math.Max(0, 100-estW)
			br.RemWeekly = rem
			if cur, ok := remWByProv[snap.Provider]; !ok || rem < cur {
				remWByProv[snap.Provider] = rem
			}
			if snap.ResetWeeklyAt != nil && snap.ResetWeeklyAt.Year() > 1971 {
				e.quotaResetTS.WithLabelValues(snap.Provider, snap.BucketGroup, "weekly").Set(float64(snap.ResetWeeklyAt.Unix()))
				e.quotaSecToReset.WithLabelValues(snap.Provider, snap.BucketGroup, "weekly").Set(math.Max(0, snap.ResetWeeklyAt.Sub(now).Seconds()))
			}
		}
		if snap.HasMonthlyWindow {
			e.quotaUsed.WithLabelValues(snap.Provider, snap.BucketGroup, "monthly").Set(snap.UsedMonthlyPct)
			e.quotaEstimated.WithLabelValues(snap.Provider, snap.BucketGroup, "monthly").Set(estM)
			e.quotaRemaining.WithLabelValues(snap.Provider, snap.BucketGroup, "monthly").Set(math.Max(0, 100-estM))
			if snap.ResetMonthlyAt != nil && snap.ResetMonthlyAt.Year() > 1971 {
				e.quotaResetTS.WithLabelValues(snap.Provider, snap.BucketGroup, "monthly").Set(float64(snap.ResetMonthlyAt.Unix()))
				e.quotaSecToReset.WithLabelValues(snap.Provider, snap.BucketGroup, "monthly").Set(math.Max(0, snap.ResetMonthlyAt.Sub(now).Seconds()))
			}
		}
		bucketRems = append(bucketRems, br)

		plan := eval.WeeklyPlan
		e.plannerNeeded.WithLabelValues(snap.Provider, snap.BucketGroup).Set(float64(plan.Full5hResetsNeeded))
		e.plannerNeedLow.WithLabelValues(snap.Provider, snap.BucketGroup).Set(float64(plan.Full5hResetsLow))
		e.plannerNeedHigh.WithLabelValues(snap.Provider, snap.BucketGroup).Set(float64(plan.Full5hResetsHigh))
		e.plannerFitting.WithLabelValues(snap.Provider, snap.BucketGroup).Set(float64(plan.Realistic5hBlocksFit))
		e.learnedWeekly5h.WithLabelValues(snap.Provider, snap.BucketGroup).Set(plan.LearnedWeeklyPctPer5h)
		if plan.Ratio5hToWeekly != nil {
			e.learnedLow5h.WithLabelValues(snap.Provider, snap.BucketGroup).Set(plan.Ratio5hToWeekly.LowPct)
			e.learnedHigh5h.WithLabelValues(snap.Provider, snap.BucketGroup).Set(plan.Ratio5hToWeekly.HighPct)
		}
		e.learnedConf.WithLabelValues(snap.Provider, snap.BucketGroup).Set(plan.Confidence)
	}

	// Emit projected-at-reset forecast gauges (low/mid/high) for Grafana panels & alerting.
	var forecasts []analytics.BucketWindowForecast
	if len(snaps) > 0 {
		history14d, _ := s.ListQuotaSnapshotsSince(now.AddDate(0, 0, -14))
		hourly, weekday, _ := s.ListHourlyAndWeekdayCadence(now.AddDate(0, 0, -90), cfg.Location())
		recent15m, _ := s.RecentProviderActivity(now.Add(-15 * time.Minute))
		cadence := analytics.BuildCadenceProfile(hourly, weekday, cfg.ActiveHours, cfg.Location())
		forecasts = analytics.BuildBucketWindowForecasts(analytics.ForecastInput{
			Now:          now,
			Config:       cfg,
			LatestSnaps:  snaps,
			HistorySnaps: history14d,
			Evaluations:  evals,
			RecentActive: recent15m,
			Cadence:      cadence,
		})
		for _, fc := range forecasts {
			e.forecastReset.WithLabelValues(fc.Provider, fc.BucketGroup, fc.Window, "low").Set(fc.ProjectedAtResetLow)
			e.forecastReset.WithLabelValues(fc.Provider, fc.BucketGroup, fc.Window, "mid").Set(fc.ProjectedAtResetMid)
			e.forecastReset.WithLabelValues(fc.Provider, fc.BucketGroup, fc.Window, "high").Set(fc.ProjectedAtResetHigh)
		}
	}

	plans, _ := s.ListSubscriptionPlans()
	planMeta := make(map[string]analytics.PlanCostMeta, len(cfg.Providers))
	for provName := range cfg.Providers {
		cost, usedManual, monthsPaid := analytics.PlanCostForPeriod(cfg, plans, provName, since30d, now, false, 30)
		src := "estimated_rate"
		if usedManual {
			src = "billing_history"
		}
		planMeta[provName] = analytics.PlanCostMeta{CostUSD: cost, Source: src, MonthsPaid: monthsPaid}
	}
	rois, costRows := analytics.ComputeCostAndROIWithPlanCosts(cfg, events, extWeeklyByProv, trackedWeeklyByProv, 30, planMeta)
	adjRatio := map[string]float64{}
	for prov, r := range rois {
		adjRatio[prov] = r.AdjEffectiveRatio
	}
	for _, r := range costRows {
		e.effUSDPer1M.WithLabelValues(r.Provider, r.Model, r.Effort, "in", "raw").Set(r.RealRawInPer1M)
		e.effUSDPer1M.WithLabelValues(r.Provider, r.Model, r.Effort, "out", "raw").Set(r.RealRawOutPer1M)
		e.effUSDPer1M.WithLabelValues(r.Provider, r.Model, r.Effort, "blended", "raw").Set(r.RealRawBlendedPer1M)
		e.effUSDPer1M.WithLabelValues(r.Provider, r.Model, r.Effort, "in", "quota_adjusted").Set(r.RealAdjInPer1M)
		e.effUSDPer1M.WithLabelValues(r.Provider, r.Model, r.Effort, "out", "quota_adjusted").Set(r.RealAdjOutPer1M)
		e.effUSDPer1M.WithLabelValues(r.Provider, r.Model, r.Effort, "blended", "quota_adjusted").Set(r.RealAdjBlendedPer1M)
	}

	workRows := analytics.ComputeWorkEstimatesDetailed(events, bucketRems, rem5ByProv, remWByProv, adjRatio, weights)
	for _, w := range workRows {
		e.workTokPerHr.WithLabelValues(w.Provider, w.Model, w.Effort).Set(w.TokensPerHour)
		e.workPct5hPerHr.WithLabelValues(w.Provider, w.Model, w.Effort).Set(w.Pct5hPerHour)
	}

	allHostVers, _ := s.ListHostCLIVersions("")
	hostVersByProv := map[string][]store.HostCLIVersion{}
	for _, hv := range allHostVers {
		hostVersByProv[hv.Provider] = append(hostVersByProv[hv.Provider], hv)
	}
	for name, pc := range cfg.Providers {
		if !pc.Enabled {
			continue
		}
		h, _ := s.GetProviderHealth(name)
		e.authOK.WithLabelValues(name).Set(boolFloat(h.AuthOK))
		e.circuitOpen.WithLabelValues(name).Set(boolFloat(h.CircuitOpen))
		e.schemaDrift.WithLabelValues(name).Set(boolFloat(h.SchemaDriftDetected))
		e.updateAvail.WithLabelValues(name).Set(boolFloat(h.UpdateAvailable))
		for _, hv := range hostVersByProv[name] {
			outdated := hv.InstalledVersion != "" && h.LatestCLIVersion != "" && poller.CompareSemver(hv.InstalledVersion, h.LatestCLIVersion) < 0
			e.hostUpdateAvail.WithLabelValues(name, hv.HostID, hv.HostRole).Set(boolFloat(outdated))
		}
		if h.LastSuccessAt != nil {
			e.lastPollTS.WithLabelValues(name).Set(float64(h.LastSuccessAt.Unix()))
		}
	}

	// Cache hit ratio per provider over the active 30-day window.
	inByProv := map[string]float64{}
	cachedByProv := map[string]float64{}
	for k, v := range tokMap {
		inByProv[k.provider] += v[0]
		cachedByProv[k.provider] += v[1]
	}
	for prov, cached := range cachedByProv {
		denom := inByProv[prov] + cached
		if denom > 0 {
			e.cacheHitRatio.WithLabelValues(prov).Set(cached / denom)
		}
	}

	// Subscription billing history & forecast + plan utilization scores.
	billing := analytics.ComputeBillingSummary(cfg, plans, now)
	for _, bp := range billing.ByProvider {
		e.subTotalSpent.WithLabelValues(bp.Provider).Set(bp.TotalSpentUSD)
		e.subMonthlyRate.WithLabelValues(bp.Provider).Set(bp.CurrentMonthlyUSD)
		e.subMonthsPaid.WithLabelValues(bp.Provider).Set(float64(bp.TotalMonthsPaid))
	}
	periodHist := analytics.BuildQuotaPeriodHistory(s, cfg, snaps, evals, now, 12)
	utilReport := analytics.ComputeUtilizationReport(cfg, billing, periodHist, evals, forecasts, now)
	e.portfolioScore.Set(utilReport.OverallScorePct)
	for _, bu := range utilReport.ByBucket {
		e.bucketUtilScore.WithLabelValues(bu.Provider, bu.BucketGroup).Set(bu.ScorePct)
	}

	// Official account-wide lifetime metrics (e.g., Codex account/usage/read).
	if summaries, err := s.ListProviderAccountSummaries(); err == nil {
		for _, sum := range summaries {
			e.acctLifetimeTok.WithLabelValues(sum.Provider).Set(float64(sum.LifetimeTokens))
			e.acctStreakDays.WithLabelValues(sum.Provider).Set(float64(sum.CurrentStreakDays))
		}
	}
}

func boolFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
