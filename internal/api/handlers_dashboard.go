package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/poller"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// HostCLIVersionView reports one machine's installed CLI version alongside provenance, latest comparison & upgrade commands.
type HostCLIVersionView struct {
	HostID           string                  `json:"host_id"`
	HostRole         string                  `json:"host_role"` // "hub" | "agent"
	CLIBinary        string                  `json:"cli_binary,omitempty"`
	BinaryPath       string                  `json:"binary_path,omitempty"`
	ResolvedPath     string                  `json:"resolved_path,omitempty"`
	Environment      string                  `json:"environment,omitempty"`
	InstallSource    string                  `json:"install_source,omitempty"`
	RawOutput        string                  `json:"raw_output,omitempty"`
	InstalledVersion string                  `json:"installed_version"`
	LatestVersion    string                  `json:"latest_version,omitempty"`
	UpdateAvailable  bool                    `json:"update_available"`
	UpdateHint       string                  `json:"update_hint,omitempty"`
	UpgradeCommands  []poller.UpgradeCommand `json:"upgrade_commands,omitempty"`
	ReportedAt       time.Time               `json:"reported_at"`
}

// ProviderHealthView enriches ProviderHealth with per-machine CLI provenance, registry metadata, and poll schedule.
type ProviderHealthView struct {
	store.ProviderHealth
	DisplayName        string               `json:"display_name,omitempty"`
	CLIBinary          string               `json:"cli_binary,omitempty"`
	NPMPackage         string               `json:"npm_package,omitempty"`
	ReleasesURL        string               `json:"releases_url,omitempty"`
	VersionSourceURL   string               `json:"version_source_url,omitempty"`
	PollIntervalMins   int                  `json:"poll_interval_minutes"`
	Has5hLimitOverride string               `json:"has_5h_limit_override,omitempty"`
	NextPollAt         *time.Time           `json:"next_poll_at,omitempty"`
	HostVersions       []HostCLIVersionView `json:"host_versions,omitempty"`
	OutdatedHosts      []string             `json:"outdated_hosts,omitempty"`
}

// DashboardBucketView combines latest official quota, live forward estimate, external drift, ratios, and planners.
type DashboardBucketView struct {
	Provider            string                       `json:"provider"`
	DisplayName         string                       `json:"display_name"`
	BucketGroup         string                       `json:"bucket_group"`
	PlanType            string                       `json:"plan_type"`
	Source              string                       `json:"source"`
	LastUpdatedAt       time.Time                    `json:"last_updated_at"`
	Has5hWindow         bool                         `json:"has_5h_window"`
	Used5hPct           float64                      `json:"used_5h_pct"`
	Estimated5hPct      float64                      `json:"estimated_5h_pct"`
	Reset5hAt           *time.Time                   `json:"reset_5h_at,omitempty"`
	Idle5h              bool                         `json:"idle_5h"`
	HasWeeklyWindow     bool                         `json:"has_weekly_window"`
	UsedWeeklyPct       float64                      `json:"used_weekly_pct"`
	EstimatedWeeklyPct  float64                      `json:"estimated_weekly_pct"`
	ResetWeeklyAt       *time.Time                   `json:"reset_weekly_at,omitempty"`
	HasMonthlyWindow    bool                         `json:"has_monthly_window"`
	UsedMonthlyPct      float64                      `json:"used_monthly_pct"`
	EstimatedMonthlyPct float64                      `json:"estimated_monthly_pct"`
	ResetMonthlyAt      *time.Time                   `json:"reset_monthly_at,omitempty"`
	ResetCreditsCount   int                          `json:"reset_credits_count"`
	ResetCreditsSummary string                       `json:"reset_credits_summary,omitempty"`
	External5hPct       float64                      `json:"external_5h_pct"`
	ExternalWeeklyPct   float64                      `json:"external_weekly_pct"`
	ActiveLast5m        bool                         `json:"active_last_5m"`
	LastActivityAt      *time.Time                   `json:"last_activity_at,omitempty"`
	RecentEvents5m      int                          `json:"recent_events_5m"`
	RecentTokens5m      int64                        `json:"recent_tokens_5m"`
	ActiveModel         string                       `json:"active_model,omitempty"`
	LimitHit            bool                         `json:"limit_hit"`
	LimitHitWindow      string                       `json:"limit_hit_window,omitempty"`
	Ratios              analytics.BucketRatioProfile `json:"ratios"`
	Planner             analytics.WeeklyPlan         `json:"planner"`
	MonthlyPlanner      *analytics.MonthlyPlan       `json:"monthly_planner,omitempty"`
}

// AccountHistoryView exposes provider account-wide lifetime totals alongside period reconciliation.
type AccountHistoryView struct {
	Provider              string   `json:"provider"`
	DisplayName           string   `json:"display_name"`
	CoverageSource        string   `json:"coverage_source"` // combined | official_rpc | local_history
	LifetimeTokens        int64    `json:"lifetime_tokens"`
	PeakDailyTokens       int64    `json:"peak_daily_tokens"`
	PeakDate              string   `json:"peak_date,omitempty"`
	AvgDailyTokens        int64    `json:"avg_daily_tokens"`
	LongestTurnSec        int64    `json:"longest_turn_sec"`
	CurrentStreakDays     int      `json:"current_streak_days"`
	LongestStreakDays     int      `json:"longest_streak_days"`
	EarliestDate          string   `json:"earliest_date"`
	LatestDate            string   `json:"latest_date"`
	ActiveDays            int      `json:"active_days"`
	SessionsCount         int      `json:"sessions_count"`
	EventsCount           int      `json:"events_count"`
	CacheHitRatio         float64  `json:"cache_hit_ratio"`
	Clients               []string `json:"clients,omitempty"`
	PeriodAccountTokens   int64    `json:"period_account_tokens"`
	PeriodLocalTokens     int64    `json:"period_local_tokens"`
	PeriodUntrackedTokens int64    `json:"period_untracked_tokens"`
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetConfig()
	now := time.Now().UTC()
	days, rangeLabel, isAll := parseRangeDays(r.URL.Query().Get("range"))
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	if isAll {
		since = time.Unix(0, 0).UTC()
	}

	events, err := s.store.ListUsageEventsSince("", since)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	periodDays := float64(days)
	if isAll {
		periodDays = 30.0
		if len(events) > 0 {
			spanDays := now.Sub(events[0].TS).Hours() / 24.0
			if spanDays > periodDays {
				periodDays = spanDays
			}
		}
		days = int(math.Ceil(periodDays))
	}

	snaps, _ := s.store.LatestQuotaSnapshots()
	snaps = store.FilterAuthoritativeSnapshots(snaps)
	recent5m, _ := s.store.RecentProviderActivity(now.Add(-5 * time.Minute))
	weights := analytics.LoadModelWeightMap(s.store)

	// Load 30d events for coding burn rates (reuse `events` when range already covers >= 30d).
	burnEvents := events
	if !isAll && days < 30 {
		if ev30, err30 := s.store.ListUsageEventsSince("", now.AddDate(0, 0, -30)); err30 == nil {
			burnEvents = ev30
		}
	}

	// Range-scoped external usage for ROI so historical drift never crushes TrackedQuotaShare over time.
	extScoped, _ := s.store.SumExternalUsageSinceByBucket(since)
	extWeeklyByProv := map[string]float64{}
	for _, ex := range extScoped {
		if ex.WindowType == "weekly" {
			extWeeklyByProv[ex.Provider] += ex.DeltaPct
		}
	}

	trackedWeeklyByProv := map[string]float64{}
	clientsByModel := map[string]map[string]bool{}
	for _, ev := range events {
		_, pw := analytics.EffectiveEventPct(ev, weights)
		trackedWeeklyByProv[ev.Provider] += pw
		mk := ev.Provider + "|" + ev.Model + "|" + ev.Effort
		if clientsByModel[mk] == nil {
			clientsByModel[mk] = map[string]bool{}
		}
		if ev.ClientApp != "" {
			clientsByModel[mk][ev.ClientApp] = true
		}
	}

	rem5ByProv := map[string]float64{}
	remWByProv := map[string]float64{}
	bucketRems := make([]analytics.BucketRemaining, 0, len(snaps))
	evalsByBucket := make(map[string]analytics.BucketEvaluation, len(snaps))
	var buckets []DashboardBucketView
	for _, snap := range snaps {
		pc := cfg.Providers[snap.Provider]
		display := pc.DisplayName
		if display == "" {
			display = snap.Provider
		}
		eval := analytics.EvaluateBucket(s.store, cfg, snap, burnEvents, weights, now)
		evalsByBucket[snap.Provider+"|"+snap.BucketGroup] = eval
		has5h := eval.Has5hWindow
		est5 := eval.Estimated5hPct
		estW := eval.EstimatedWeeklyPct
		estM := eval.EstimatedMonthly
		idle5h := eval.Idle5h
		plan := eval.WeeklyPlan

		br := analytics.BucketRemaining{
			Provider:    snap.Provider,
			BucketGroup: snap.BucketGroup,
		}
		if has5h {
			rem := math.Max(0, 100-est5)
			br.Rem5hPct = rem
			if cur, ok := rem5ByProv[snap.Provider]; !ok || rem < cur {
				rem5ByProv[snap.Provider] = rem
			}
		}
		if snap.HasWeeklyWindow {
			rem := math.Max(0, 100-estW)
			br.RemWeekly = rem
			if cur, ok := remWByProv[snap.Provider]; !ok || rem < cur {
				remWByProv[snap.Provider] = rem
			}
		}
		bucketRems = append(bucketRems, br)

		// Scope card external badges to the currently active 5h and weekly windows rather than lifetime totals.
		start5h := now.Add(-5 * time.Hour)
		if snap.Reset5hAt != nil && snap.Reset5hAt.Year() > 1971 && snap.Reset5hAt.After(now) {
			start5h = snap.Reset5hAt.Add(-5 * time.Hour)
		}
		startW := now.Add(-7 * 24 * time.Hour)
		if snap.ResetWeeklyAt != nil && snap.ResetWeeklyAt.Year() > 1971 && snap.ResetWeeklyAt.After(now) {
			startW = snap.ResetWeeklyAt.Add(-7 * 24 * time.Hour)
		}
		var ext5, extW float64
		if m5, err5 := s.store.SumExternalUsageSince(snap.Provider, snap.BucketGroup, start5h); err5 == nil {
			ext5 = m5["5h"]
		}
		if mW, errW := s.store.SumExternalUsageSince(snap.Provider, snap.BucketGroup, startW); errW == nil {
			extW = mW["weekly"]
		}
		var act5m bool
		var lastAct *time.Time
		var recEvs int
		var recToks int64
		var actModel string
		if ra, ok := recent5m[snap.Provider]; ok && ra.EventsCount > 0 {
			act5m = true
			t := ra.LastEventAt
			lastAct = &t
			recEvs = ra.EventsCount
			recToks = ra.TokensCount
			actModel = ra.ActiveModel
		}
		limitHit := false
		limitWin := ""
		switch {
		case snap.HasMonthlyWindow && estM >= 99.5:
			limitHit = true
			limitWin = "monthly"
		case snap.HasWeeklyWindow && estW >= 99.5:
			limitHit = true
			limitWin = "weekly"
		case has5h && est5 >= 99.5:
			limitHit = true
			limitWin = "5h"
		}
		buckets = append(buckets, DashboardBucketView{
			Provider:            snap.Provider,
			DisplayName:         display,
			BucketGroup:         snap.BucketGroup,
			PlanType:            snap.PlanType,
			Source:              snap.Source,
			LastUpdatedAt:       snap.TS,
			Has5hWindow:         has5h,
			Used5hPct:           snap.Used5hPct,
			Estimated5hPct:      est5,
			Reset5hAt:           snap.Reset5hAt,
			Idle5h:              idle5h,
			HasWeeklyWindow:     snap.HasWeeklyWindow,
			UsedWeeklyPct:       snap.UsedWeeklyPct,
			EstimatedWeeklyPct:  estW,
			ResetWeeklyAt:       snap.ResetWeeklyAt,
			HasMonthlyWindow:    snap.HasMonthlyWindow,
			UsedMonthlyPct:      snap.UsedMonthlyPct,
			EstimatedMonthlyPct: estM,
			ResetMonthlyAt:      snap.ResetMonthlyAt,
			ResetCreditsCount:   snap.ResetCreditsCount,
			ResetCreditsSummary: snap.ResetCreditsSummary,
			External5hPct:       ext5,
			ExternalWeeklyPct:   extW,
			ActiveLast5m:        act5m,
			LastActivityAt:      lastAct,
			RecentEvents5m:      recEvs,
			RecentTokens5m:      recToks,
			ActiveModel:         actModel,
			LimitHit:            limitHit,
			LimitHitWindow:      limitWin,
			Ratios:              eval.Ratios,
			Planner:             plan,
			MonthlyPlanner:      eval.MonthlyPlan,
		})
	}

	plans, _ := s.store.ListSubscriptionPlans()
	if plans == nil {
		plans = []store.SubscriptionPlan{}
	}
	earliestByProv, _ := s.store.EarliestEventByProvider()
	planMeta := make(map[string]analytics.PlanCostMeta, len(cfg.Providers))
	for provName := range cfg.Providers {
		fbDays := periodDays
		if isAll {
			fbDays = 30.0
			if et, ok := earliestByProv[provName]; ok {
				if sp := now.Sub(et).Hours() / 24.0; sp > fbDays {
					fbDays = sp
				}
			}
		}
		cost, usedManual, monthsPaid := analytics.PlanCostForPeriod(cfg, plans, provName, since, now, isAll, fbDays)
		src := "estimated_rate"
		if usedManual {
			src = "billing_history"
		}
		planMeta[provName] = analytics.PlanCostMeta{CostUSD: cost, Source: src, MonthsPaid: monthsPaid}
	}

	roisMap, costRows := analytics.ComputeCostAndROIWithPlanCosts(cfg, events, extWeeklyByProv, trackedWeeklyByProv, periodDays, planMeta)
	adjRatio := map[string]float64{}
	var rois []analytics.ProviderROISummary
	for prov, roi := range roisMap {
		if pc, ok := cfg.Providers[prov]; ok && pc.Enabled {
			rois = append(rois, roi)
		}
		adjRatio[prov] = roi.AdjEffectiveRatio
	}
	sort.Slice(rois, func(i, j int) bool { return rois[i].Provider < rois[j].Provider })

	workRows := analytics.ComputeWorkEstimatesDetailed(events, bucketRems, rem5ByProv, remWByProv, adjRatio, weights)
	workByKey := map[string]analytics.WorkEstimate{}
	for _, wr := range workRows {
		workByKey[wr.Provider+"|"+wr.Model+"|"+wr.Effort] = wr
	}

	type ModelCombinedRow struct {
		analytics.ModelCostRow
		Clients            []string `json:"clients"`
		ActiveHours        float64  `json:"active_hours"`
		EventsCount        int      `json:"events_count"`
		TokensPerHour      float64  `json:"tokens_per_hour"`
		Pct5hPerHour       float64  `json:"pct_5h_per_hour"`
		PctWeeklyPerHour   float64  `json:"pct_weekly_per_hour"`
		APIUSDPerHour      float64  `json:"api_usd_per_hour"`
		RealUSDPerHour     float64  `json:"real_usd_per_hour"`
		EstHoursLeft5h     float64  `json:"est_hours_left_5h"`
		EstHoursLeftWeekly float64  `json:"est_hours_left_weekly"`
	}
	models := make([]ModelCombinedRow, 0, len(costRows))
	for _, cr := range costRows {
		mk := cr.Provider + "|" + cr.Model + "|" + cr.Effort
		wr := workByKey[mk]
		var cl []string
		for c := range clientsByModel[mk] {
			cl = append(cl, c)
		}
		sort.Strings(cl)
		models = append(models, ModelCombinedRow{
			ModelCostRow:       cr,
			Clients:            cl,
			ActiveHours:        wr.ActiveHours,
			EventsCount:        wr.EventsCount,
			TokensPerHour:      wr.TokensPerHour,
			Pct5hPerHour:       wr.Pct5hPerHour,
			PctWeeklyPerHour:   wr.PctWeeklyPerHour,
			APIUSDPerHour:      wr.APIUSDPerHour,
			RealUSDPerHour:     wr.RealUSDPerHour,
			EstHoursLeft5h:     wr.EstHoursLeft5h,
			EstHoursLeftWeekly: wr.EstHoursLeftWeekly,
		})
	}
	sort.Slice(models, func(i, j int) bool {
		return models[i].APIEquivUSD > models[j].APIEquivUSD
	})

	healthList := s.buildProviderHealthViews(cfg, now)

	recentAlerts, _ := s.store.ListRecentAlerts(30)
	if recentAlerts == nil {
		recentAlerts = []store.AlertRecord{}
	}
	if buckets == nil {
		buckets = []DashboardBucketView{}
	}
	if rois == nil {
		rois = []analytics.ProviderROISummary{}
	}

	connectedClients, _ := s.store.ListConnectedClients(since, 2*time.Hour, now)
	if connectedClients == nil {
		connectedClients = []store.ConnectedClient{}
	}
	recentLogs, _ := s.store.ListActivityLogs(10, "", "")
	if recentLogs == nil {
		recentLogs = []store.ActivityLog{}
	}
	logCounts := s.buildLogCounts(now)

	type unpricedModel struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	seenUnpriced := map[string]bool{}
	unpriced := []unpricedModel{}
	for _, m := range models {
		if m.Model == "" || m.Model == "default" {
			continue
		}
		if lp := cfg.LookupPrice(m.Provider, m.Model); strings.EqualFold(lp.Model, "default") {
			key := m.Provider + "|" + m.Model
			if !seenUnpriced[key] {
				seenUnpriced[key] = true
				unpriced = append(unpriced, unpricedModel{Provider: m.Provider, Model: m.Model})
			}
		}
	}

	sinceDate := ""
	if !isAll {
		sinceDate = since.Format("2006-01-02")
	}
	accountHistory := buildAccountHistory(cfg, s.store, since, sinceDate, now)

	billingSummary := analytics.ComputeBillingSummary(cfg, plans, now)
	utilization := s.computeUtilization(cfg, now, snaps, evalsByBucket, billingSummary)
	hubHostID := cfg.EffectiveHubHostID()
	specialResets, _ := s.store.ListSpecialResets("", "", now.AddDate(-1, 0, 0), 50)
	if specialResets == nil {
		specialResets = []store.SpecialResetEvent{}
	}
	specialResetsSummary := analytics.SummarizeSpecialResets(specialResets, now)

	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at":             now,
		"timezone":                 cfg.Timezone,
		"hub_host_id":              hubHostID,
		"range_days":               days,
		"range_label":              rangeLabel,
		"active_hours":             cfg.ActiveHours,
		"buckets":                  buckets,
		"roi":                      rois,
		"models":                   models,
		"health":                   healthList,
		"alerts":                   recentAlerts,
		"connected_clients":        connectedClients,
		"logs":                     recentLogs,
		"log_counts":               logCounts,
		"unpriced_observed_models": unpriced,
		"account_history":          accountHistory,
		"billing_plans":            plans,
		"billing_summary":          billingSummary,
		"utilization":              utilization,
		"special_resets":           specialResets,
		"special_resets_summary":   specialResetsSummary,
	})
}

func (s *Server) computeUtilization(
	cfg *config.Config,
	now time.Time,
	latestSnaps []store.QuotaSnapshot,
	evals map[string]analytics.BucketEvaluation,
	billing analytics.BillingSummary,
) analytics.UtilizationReport {
	history := analytics.BuildQuotaPeriodHistory(s.store, cfg, latestSnaps, evals, now, 24)
	history14d, _ := s.store.ListQuotaSnapshotsSince(now.AddDate(0, 0, -14))
	hourly, weekday, _ := s.store.ListHourlyAndWeekdayCadence(now.AddDate(0, 0, -90), cfg.Location())
	recent15m, _ := s.store.RecentProviderActivity(now.Add(-15 * time.Minute))
	cadence := analytics.BuildCadenceProfile(hourly, weekday, cfg.ActiveHours, cfg.Location())
	forecasts := analytics.BuildBucketWindowForecasts(analytics.ForecastInput{
		Now:          now,
		Config:       cfg,
		LatestSnaps:  latestSnaps,
		HistorySnaps: history14d,
		Evaluations:  evals,
		RecentActive: recent15m,
		Cadence:      cadence,
	})
	return analytics.ComputeUtilizationReport(cfg, billing, history, evals, forecasts, now)
}

func (s *Server) handlePeriodHistory(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetConfig()
	now := time.Now().UTC()
	limit := 24
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 104 {
			limit = n
		}
	}
	filterProv := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider")))
	filterBucket := strings.TrimSpace(r.URL.Query().Get("bucket"))

	snaps, _ := s.store.LatestQuotaSnapshots()
	snaps = store.FilterAuthoritativeSnapshots(snaps)
	events30d, _ := s.store.ListUsageEventsSince("", now.AddDate(0, 0, -30))
	weights := analytics.LoadModelWeightMap(s.store)
	evals := make(map[string]analytics.BucketEvaluation, len(snaps))
	for _, sn := range snaps {
		evals[sn.Provider+"|"+sn.BucketGroup] = analytics.EvaluateBucket(s.store, cfg, sn, events30d, weights, now)
	}

	plans, _ := s.store.ListSubscriptionPlans()
	billing := analytics.ComputeBillingSummary(cfg, plans, now)
	history := analytics.BuildQuotaPeriodHistory(s.store, cfg, snaps, evals, now, limit)

	history14d, _ := s.store.ListQuotaSnapshotsSince(now.AddDate(0, 0, -14))
	hourly, weekday, _ := s.store.ListHourlyAndWeekdayCadence(now.AddDate(0, 0, -90), cfg.Location())
	recent15m, _ := s.store.RecentProviderActivity(now.Add(-15 * time.Minute))
	cadence := analytics.BuildCadenceProfile(hourly, weekday, cfg.ActiveHours, cfg.Location())
	forecasts := analytics.BuildBucketWindowForecasts(analytics.ForecastInput{
		Now:          now,
		Config:       cfg,
		LatestSnaps:  snaps,
		HistorySnaps: history14d,
		Evaluations:  evals,
		RecentActive: recent15m,
		Cadence:      cadence,
	})
	utilization := analytics.ComputeUtilizationReport(cfg, billing, history, evals, forecasts, now)

	filtered := make([]analytics.BucketPeriodHistory, 0, len(history))
	for _, bh := range history {
		if filterProv != "" && filterProv != "all" && !strings.EqualFold(bh.Provider, filterProv) {
			continue
		}
		if filterBucket != "" && filterBucket != "all" && bh.BucketGroup != filterBucket {
			continue
		}
		if bh.WeeklyCycles == nil {
			bh.WeeklyCycles = []analytics.QuotaPeriodEntry{}
		}
		if bh.MonthlyCycles == nil {
			bh.MonthlyCycles = []analytics.QuotaPeriodEntry{}
		}
		filtered = append(filtered, bh)
	}

	srProv := filterProv
	if srProv == "all" {
		srProv = ""
	}
	srBucket := filterBucket
	if srBucket == "all" {
		srBucket = ""
	}
	specialResets, _ := s.store.ListSpecialResets(srProv, srBucket, now.AddDate(-1, 0, 0), 100)
	if specialResets == nil {
		specialResets = []store.SpecialResetEvent{}
	}
	specialResetsSummary := analytics.SummarizeSpecialResets(specialResets, now)

	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at":           now,
		"timezone":               cfg.Timezone,
		"buckets":                filtered,
		"utilization":            utilization,
		"special_resets":         specialResets,
		"special_resets_summary": specialResetsSummary,
	})
}

func (s *Server) handleListSpecialResets(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	prov := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider")))
	if prov == "all" {
		prov = ""
	}
	bucket := strings.TrimSpace(r.URL.Query().Get("bucket"))
	if bucket == "all" {
		bucket = ""
	}
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	resets, err := s.store.ListSpecialResets(prov, bucket, now.AddDate(-1, 0, 0), limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if resets == nil {
		resets = []store.SpecialResetEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"resets":  resets,
		"summary": analytics.SummarizeSpecialResets(resets, now),
	})
}

func (s *Server) handleUpdateSpecialReset(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid reset id"})
		return
	}
	var body struct {
		ResetKind string `json:"reset_kind"`
		Note      string `json:"note"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON payload"})
		return
	}
	kind := strings.ToLower(strings.TrimSpace(body.ResetKind))
	switch kind {
	case analytics.SpecialResetGoodwill, analytics.SpecialResetUserCredit, analytics.SpecialResetEarlyUnscheduled:
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "reset_kind must be goodwill, user_credit, or early_unscheduled"})
		return
	}
	updated, err := s.store.UpdateSpecialResetClassification(id, kind, strings.TrimSpace(body.Note))
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "special reset not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	now := time.Now().UTC()
	_ = s.store.InsertActivityLog(store.ActivityLog{
		TS:       now,
		Level:    "info",
		Provider: updated.Provider,
		Source:   "calibrate",
		Summary:  "Reclassified special reset #" + strconv.FormatInt(id, 10) + " as " + kind,
		Details:  updated.Note,
	})
	all, _ := s.store.ListSpecialResets("", "", now.AddDate(-1, 0, 0), 100)
	writeJSON(w, http.StatusOK, map[string]any{
		"reset":   updated,
		"summary": analytics.SummarizeSpecialResets(all, now),
	})
}

func (s *Server) buildProviderHealthViews(cfg *config.Config, now time.Time) []ProviderHealthView {
	var nextDue map[string]time.Time
	if s.scheduler != nil {
		nextDue = s.scheduler.NextPollTimes()
	}
	allHostVers, _ := s.store.ListHostCLIVersions("")
	hostVersByProv := map[string][]store.HostCLIVersion{}
	for _, hv := range allHostVers {
		hostVersByProv[hv.Provider] = append(hostVersByProv[hv.Provider], hv)
	}
	hubHostID := cfg.EffectiveHubHostID()
	var healthList []ProviderHealthView
	for name, pc := range cfg.Providers {
		if !pc.Enabled {
			continue
		}
		h, _ := s.store.GetProviderHealth(name)
		if h.CheckedHostID == "" && h.InstalledCLIVersion != "" {
			h.CheckedHostID = hubHostID
		}
		display := pc.DisplayName
		if display == "" {
			display = name
		}
		effPoll := cfg.Polling.IntervalMinutes
		if pc.PollIntervalMinutes > 0 {
			effPoll = pc.PollIntervalMinutes
		}
		hv := ProviderHealthView{
			ProviderHealth:     h,
			DisplayName:        display,
			CLIBinary:          pc.CLIBinary,
			NPMPackage:         pc.NPMPackage,
			ReleasesURL:        pc.ReleasesURL,
			VersionSourceURL:   poller.VersionSourceURL(pc),
			PollIntervalMins:   effPoll,
			Has5hLimitOverride: pc.Has5hLimitOverride,
		}
		if t, ok := nextDue[name]; ok && !t.IsZero() {
			tc := t
			hv.NextPollAt = &tc
		}
		rawHosts := hostVersByProv[name]
		if len(rawHosts) == 0 && h.InstalledCLIVersion != "" {
			ts := now
			if h.LastVersionCheckAt != nil {
				ts = *h.LastVersionCheckAt
			}
			prov := poller.InspectBinaryProvenance(pc.CLIBinary)
			rawHosts = []store.HostCLIVersion{{
				Provider:         name,
				HostID:           h.CheckedHostID,
				HostRole:         "hub",
				CLIBinary:        pc.CLIBinary,
				BinaryPath:       prov.BinaryPath,
				ResolvedPath:     prov.ResolvedPath,
				Environment:      prov.Environment,
				InstallSource:    prov.InstallSource,
				InstalledVersion: h.InstalledCLIVersion,
				UpdateHint:       poller.UpdateHintFor(name, "hub", pc),
				ReportedAt:       ts,
			}}
		}
		anyHostOutdated := h.UpdateAvailable
		for _, rh := range rawHosts {
			outdated := rh.InstalledVersion != "" && h.LatestCLIVersion != "" && poller.CompareSemver(rh.InstalledVersion, h.LatestCLIVersion) < 0
			if outdated {
				anyHostOutdated = true
				hv.OutdatedHosts = append(hv.OutdatedHosts, rh.HostID)
			}
			hint := rh.UpdateHint
			if hint == "" {
				hint = poller.UpdateHintFor(name, rh.HostRole, pc)
			}
			cmds := poller.BuildUpgradeCommands(name, rh.HostID, rh.HostRole, rh.Environment, rh.BinaryPath, rh.ResolvedPath, pc)
			hv.HostVersions = append(hv.HostVersions, HostCLIVersionView{
				HostID:           rh.HostID,
				HostRole:         rh.HostRole,
				CLIBinary:        rh.CLIBinary,
				BinaryPath:       rh.BinaryPath,
				ResolvedPath:     rh.ResolvedPath,
				Environment:      rh.Environment,
				InstallSource:    rh.InstallSource,
				RawOutput:        rh.RawOutput,
				InstalledVersion: rh.InstalledVersion,
				LatestVersion:    h.LatestCLIVersion,
				UpdateAvailable:  outdated,
				UpdateHint:       hint,
				UpgradeCommands:  cmds,
				ReportedAt:       rh.ReportedAt,
			})
		}
		hv.UpdateAvailable = anyHostOutdated
		healthList = append(healthList, hv)
	}
	sort.Slice(healthList, func(i, j int) bool { return healthList[i].Provider < healthList[j].Provider })
	return healthList
}

func buildAccountHistory(cfg *config.Config, st *store.Store, since time.Time, sinceDate string, now time.Time) []AccountHistoryView {
	summaries, _ := st.ListProviderAccountSummaries()
	summaryByProv := map[string]store.ProviderAccountSummary{}
	for _, sum := range summaries {
		summaryByProv[sum.Provider] = sum
	}
	localStats, _ := st.ListLocalHistoricStats(now)

	provSet := map[string]bool{}
	for p := range summaryByProv {
		provSet[p] = true
	}
	for p := range localStats {
		provSet[p] = true
	}
	var providers []string
	for p := range provSet {
		providers = append(providers, p)
	}
	sort.Strings(providers)

	var perProv []AccountHistoryView
	combinedDaily := map[string]int64{}
	clientSet := map[string]bool{}
	var combLifetime, combPeriodAcct, combPeriodLocal, combLongestTurn int64
	var combSessions, combEvents int
	var combIn, combCached int64
	var combEarliest, combLatest string

	for _, prov := range providers {
		pc := cfg.Providers[prov]
		display := pc.DisplayName
		if display == "" {
			display = prov
		}
		ls := localStats[prov]
		periodLocal, _ := st.SumLocalTokensSince(prov, since)
		cacheRatio := 0.0
		if ls.InputTokens+ls.CachedTokens > 0 {
			cacheRatio = float64(ls.CachedTokens) / float64(ls.InputTokens+ls.CachedTokens)
		}
		combSessions += ls.SessionsCount
		combEvents += ls.EventsCount
		combIn += ls.InputTokens
		combCached += ls.CachedTokens
		combPeriodLocal += periodLocal
		for _, cl := range ls.Clients {
			clientSet[cl] = true
		}

		if sum, hasRPC := summaryByProv[prov]; hasRPC {
			acctDaily, _ := st.ListProviderDailyTotals(prov, "")
			acctMap := map[string]int64{}
			var periodAcct int64
			peakDate := ls.PeakDate
			peakTok := sum.PeakDailyTokens
			for _, d := range acctDaily {
				if d.Tokens <= 0 {
					continue
				}
				acctMap[d.Date] += d.Tokens
				if sinceDate == "" || d.Date >= sinceDate {
					periodAcct += d.Tokens
				}
				if d.Tokens >= peakTok {
					peakTok = d.Tokens
					peakDate = d.Date
				}
			}
			// Merge deduped daily totals into combined map (max of official RPC vs local per day).
			dayUnion := map[string]bool{}
			for d := range acctMap {
				dayUnion[d] = true
			}
			for d := range ls.DailyTotals {
				dayUnion[d] = true
			}
			for d := range dayUnion {
				v := acctMap[d]
				if ls.DailyTotals[d] > v {
					v = ls.DailyTotals[d]
				}
				combinedDaily[d] += v
			}

			lifetime := sum.LifetimeTokens
			if ls.LifetimeTokens > lifetime {
				lifetime = ls.LifetimeTokens
			}
			untracked := periodAcct - periodLocal
			if untracked < 0 {
				untracked = 0
			}
			activeDays := sum.ActiveDays
			if ls.ActiveDays > activeDays {
				activeDays = ls.ActiveDays
			}
			var avgDaily int64
			if activeDays > 0 {
				avgDaily = lifetime / int64(activeDays)
			}
			earliest := sum.EarliestDate
			if earliest == "" || (ls.EarliestDate != "" && ls.EarliestDate < earliest) {
				earliest = ls.EarliestDate
			}
			latest := sum.LatestDate
			if latest == "" || (ls.LatestDate != "" && ls.LatestDate > latest) {
				latest = ls.LatestDate
			}
			combLifetime += lifetime
			combPeriodAcct += periodAcct
			if sum.LongestTurnSec > combLongestTurn {
				combLongestTurn = sum.LongestTurnSec
			}
			if earliest != "" && (combEarliest == "" || earliest < combEarliest) {
				combEarliest = earliest
			}
			if latest != "" && (combLatest == "" || latest > combLatest) {
				combLatest = latest
			}

			perProv = append(perProv, AccountHistoryView{
				Provider:              prov,
				DisplayName:           display,
				CoverageSource:        "official_rpc",
				LifetimeTokens:        lifetime,
				PeakDailyTokens:       peakTok,
				PeakDate:              peakDate,
				AvgDailyTokens:        avgDaily,
				LongestTurnSec:        sum.LongestTurnSec,
				CurrentStreakDays:     sum.CurrentStreakDays,
				LongestStreakDays:     sum.LongestStreakDays,
				EarliestDate:          earliest,
				LatestDate:            latest,
				ActiveDays:            activeDays,
				SessionsCount:         ls.SessionsCount,
				EventsCount:           ls.EventsCount,
				CacheHitRatio:         cacheRatio,
				Clients:               ls.Clients,
				PeriodAccountTokens:   periodAcct,
				PeriodLocalTokens:     periodLocal,
				PeriodUntrackedTokens: untracked,
			})
			continue
		}

		for d, tok := range ls.DailyTotals {
			combinedDaily[d] += tok
		}
		var avgDaily int64
		if ls.ActiveDays > 0 {
			avgDaily = ls.LifetimeTokens / int64(ls.ActiveDays)
		}
		combLifetime += ls.LifetimeTokens
		combPeriodAcct += periodLocal
		if ls.EarliestDate != "" && (combEarliest == "" || ls.EarliestDate < combEarliest) {
			combEarliest = ls.EarliestDate
		}
		if ls.LatestDate != "" && (combLatest == "" || ls.LatestDate > combLatest) {
			combLatest = ls.LatestDate
		}
		perProv = append(perProv, AccountHistoryView{
			Provider:            prov,
			DisplayName:         display,
			CoverageSource:      "local_history",
			LifetimeTokens:      ls.LifetimeTokens,
			PeakDailyTokens:     ls.PeakDailyTokens,
			PeakDate:            ls.PeakDate,
			AvgDailyTokens:      avgDaily,
			CurrentStreakDays:   ls.CurrentStreakDays,
			LongestStreakDays:   ls.LongestStreakDays,
			EarliestDate:        ls.EarliestDate,
			LatestDate:          ls.LatestDate,
			ActiveDays:          ls.ActiveDays,
			SessionsCount:       ls.SessionsCount,
			EventsCount:         ls.EventsCount,
			CacheHitRatio:       cacheRatio,
			Clients:             ls.Clients,
			PeriodAccountTokens: periodLocal,
			PeriodLocalTokens:   periodLocal,
		})
	}

	out := make([]AccountHistoryView, 0, len(perProv)+1)
	if len(perProv) >= 2 {
		var dates []string
		var combPeak int64
		var combPeakDate string
		for d, tok := range combinedDaily {
			if tok <= 0 {
				continue
			}
			dates = append(dates, d)
			if tok >= combPeak {
				combPeak = tok
				combPeakDate = d
			}
		}
		sort.Strings(dates)
		curStr, bestStr := store.ComputeDateStreaks(dates, now.UTC().Format("2006-01-02"))
		var clients []string
		for cl := range clientSet {
			clients = append(clients, cl)
		}
		sort.Strings(clients)
		var combAvg int64
		if len(dates) > 0 {
			combAvg = combLifetime / int64(len(dates))
		}
		combCacheRatio := 0.0
		if combIn+combCached > 0 {
			combCacheRatio = float64(combCached) / float64(combIn+combCached)
		}
		combUntracked := combPeriodAcct - combPeriodLocal
		if combUntracked < 0 {
			combUntracked = 0
		}
		out = append(out, AccountHistoryView{
			Provider:              "all",
			DisplayName:           "All Providers Combined",
			CoverageSource:        "combined",
			LifetimeTokens:        combLifetime,
			PeakDailyTokens:       combPeak,
			PeakDate:              combPeakDate,
			AvgDailyTokens:        combAvg,
			LongestTurnSec:        combLongestTurn,
			CurrentStreakDays:     curStr,
			LongestStreakDays:     bestStr,
			EarliestDate:          combEarliest,
			LatestDate:            combLatest,
			ActiveDays:            len(dates),
			SessionsCount:         combSessions,
			EventsCount:           combEvents,
			CacheHitRatio:         combCacheRatio,
			Clients:               clients,
			PeriodAccountTokens:   combPeriodAcct,
			PeriodLocalTokens:     combPeriodLocal,
			PeriodUntrackedTokens: combUntracked,
		})
	}
	out = append(out, perProv...)
	return out
}
