package api

import (
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// DashboardBucketView combines latest official quota, live forward estimate, external drift, and 5h planner.
type DashboardBucketView struct {
	Provider            string               `json:"provider"`
	DisplayName         string               `json:"display_name"`
	BucketGroup         string               `json:"bucket_group"`
	PlanType            string               `json:"plan_type"`
	Source              string               `json:"source"`
	LastUpdatedAt       time.Time            `json:"last_updated_at"`
	Has5hWindow         bool                 `json:"has_5h_window"`
	Used5hPct           float64              `json:"used_5h_pct"`
	Estimated5hPct      float64              `json:"estimated_5h_pct"`
	Reset5hAt           *time.Time           `json:"reset_5h_at,omitempty"`
	Idle5h              bool                 `json:"idle_5h"`
	HasWeeklyWindow     bool                 `json:"has_weekly_window"`
	UsedWeeklyPct       float64              `json:"used_weekly_pct"`
	EstimatedWeeklyPct  float64              `json:"estimated_weekly_pct"`
	ResetWeeklyAt       *time.Time           `json:"reset_weekly_at,omitempty"`
	HasMonthlyWindow    bool                 `json:"has_monthly_window"`
	UsedMonthlyPct      float64              `json:"used_monthly_pct"`
	ResetMonthlyAt      *time.Time           `json:"reset_monthly_at,omitempty"`
	ResetCreditsCount   int                  `json:"reset_credits_count"`
	ResetCreditsSummary string               `json:"reset_credits_summary,omitempty"`
	External5hPct       float64              `json:"external_5h_pct"`
	ExternalWeeklyPct   float64              `json:"external_weekly_pct"`
	ActiveLast5m        bool                 `json:"active_last_5m"`
	LastActivityAt      *time.Time           `json:"last_activity_at,omitempty"`
	RecentEvents5m      int                  `json:"recent_events_5m"`
	RecentTokens5m      int64                `json:"recent_tokens_5m"`
	ActiveModel         string               `json:"active_model,omitempty"`
	LimitHit            bool                 `json:"limit_hit"`
	LimitHitWindow      string               `json:"limit_hit_window,omitempty"`
	Planner             analytics.WeeklyPlan `json:"planner"`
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
	extAll, _ := s.store.SumAllExternalUsageTotals()
	extWeeklyByProv := map[string]float64{}
	extByBucket := map[string]map[string]float64{}
	for _, ex := range extAll {
		key := ex.Provider + ":" + ex.BucketGroup
		if extByBucket[key] == nil {
			extByBucket[key] = map[string]float64{}
		}
		extByBucket[key][ex.WindowType] += ex.DeltaPct
		if ex.WindowType == "weekly" {
			extWeeklyByProv[ex.Provider] += ex.DeltaPct
		}
	}

	trackedWeeklyByProv := map[string]float64{}
	clientsByModel := map[string]map[string]bool{}
	for _, ev := range events {
		trackedWeeklyByProv[ev.Provider] += ev.EstimatedWeeklyPct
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
	var buckets []DashboardBucketView
	for _, snap := range snaps {
		pc := cfg.Providers[snap.Provider]
		display := pc.DisplayName
		if display == "" {
			display = snap.Provider
		}
		has5h := snap.Has5hWindow
		switch pc.Has5hLimitOverride {
		case "true":
			has5h = true
		case "false":
			has5h = false
		}
		est5, estW, _ := analytics.ForwardEstimate(s.store, snap, now)
		idle5h := has5h && (snap.Reset5hAt == nil || snap.Reset5hAt.Year() <= 1971)

		ratio, _ := s.store.GetProviderWindowRatio(snap.Provider, snap.BucketGroup)
		_, _, defRatio := analytics.DefaultPriors(snap.Provider)
		rVal, rConf, rSamples := defRatio, 0.0, 0
		if ratio != nil {
			rVal, rConf, rSamples = ratio.WeeklyPctPer5h, ratio.Confidence, ratio.SamplesSeen
		}
		plan := analytics.EstimateWeeklyPlan(analytics.PlanInput{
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
			TargetRemainingPct:      cfg.Alerts.WeeklyTargetRemainingPct,
			UnderuseLeadHours:       cfg.Alerts.WeeklyUnderuseLeadHours,
			UnderuseMinRemainingPct: cfg.Alerts.WeeklyUnderuseMinRemainingPct,
			ActiveHours:             cfg.ActiveHours,
			Location:                cfg.Location(),
		})
		if has5h {
			rem := math.Max(0, 100-est5)
			if cur, ok := rem5ByProv[snap.Provider]; !ok || rem < cur {
				rem5ByProv[snap.Provider] = rem
			}
		}
		if snap.HasWeeklyWindow {
			rem := math.Max(0, 100-estW)
			if cur, ok := remWByProv[snap.Provider]; !ok || rem < cur {
				remWByProv[snap.Provider] = rem
			}
		}
		bk := snap.Provider + ":" + snap.BucketGroup
		var ext5, extW float64
		if m := extByBucket[bk]; m != nil {
			ext5 = m["5h"]
			extW = m["weekly"]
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
		case snap.HasMonthlyWindow && snap.UsedMonthlyPct >= 99.5:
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
			Planner:             plan,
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

	workRows := analytics.ComputeWorkEstimates(events, rem5ByProv, remWByProv, adjRatio)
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

	type healthView struct {
		store.ProviderHealth
		NextPollAt *time.Time `json:"next_poll_at,omitempty"`
	}
	var nextDue map[string]time.Time
	if s.scheduler != nil {
		nextDue = s.scheduler.NextPollTimes()
	}
	var healthList []healthView
	for name, pc := range cfg.Providers {
		if !pc.Enabled {
			continue
		}
		h, _ := s.store.GetProviderHealth(name)
		hv := healthView{ProviderHealth: h}
		if t, ok := nextDue[name]; ok && !t.IsZero() {
			tc := t
			hv.NextPollAt = &tc
		}
		healthList = append(healthList, hv)
	}
	sort.Slice(healthList, func(i, j int) bool { return healthList[i].Provider < healthList[j].Provider })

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
	logTotal, logErrs, logWarns, _ := s.store.CountActivityLogsSince(now.Add(-24 * time.Hour))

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

	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at":             now,
		"timezone":                 cfg.Timezone,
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
		"log_counts":               map[string]int{"total": logTotal, "errors_24h": logErrs, "warnings_24h": logWarns},
		"unpriced_observed_models": unpriced,
		"account_history":          accountHistory,
		"billing_plans":            plans,
		"billing_summary":          billingSummary,
	})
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
			var peakTok int64 = sum.PeakDailyTokens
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
