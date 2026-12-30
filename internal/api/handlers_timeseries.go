package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// QuotaSeriesPoint is a single time-series point for a provider bucket quota percentage.
type QuotaSeriesPoint struct {
	TS       string  `json:"ts"`
	Provider string  `json:"provider"`
	Bucket   string  `json:"bucket_group"`
	Window   string  `json:"window"`
	Pct      float64 `json:"pct"`
	Official float64 `json:"official_pct"`
}

// HeatmapDay summarizes total daily tokens across providers without double-counting Codex account vs local totals.
type HeatmapDay struct {
	Date   string `json:"date"`
	Tokens int64  `json:"tokens"`
}

func (s *Server) handleTimeseries(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetConfig()
	now := time.Now().UTC()
	days, rangeLabel, isAll := parseRangeDays(r.URL.Query().Get("range"))
	skipStatic := r.URL.Query().Get("skip_static") == "1"
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	if isAll {
		since = time.Unix(0, 0).UTC()
	}

	dailyTokens, err := s.store.ListDailyTokenSeriesSinceInLocation(since, cfg.Location())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if dailyTokens == nil {
		dailyTokens = []store.DailyTokenPoint{}
	}

	quotaSince := since
	if isAll || days > 90 {
		quotaSince = now.Add(-90 * 24 * time.Hour)
	}
	quotaSeries, source := buildQuotaSeries(r.Context(), cfg, s.store, quotaSince, now)

	resp := map[string]any{
		"range_label":  rangeLabel,
		"source":       source,
		"daily_tokens": dailyTokens,
		"quota_series": quotaSeries,
	}
	if !skipStatic {
		resp["activity_heatmap"] = buildActivityHeatmap(s.store, now, cfg.Location())
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleStaticCharts(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetConfig()
	now := time.Now().UTC()
	loc := cfg.Location()

	heatmap := buildActivityHeatmap(s.store, now, loc)
	weeklyQuota, quotaSource := buildQuotaSeries(r.Context(), cfg, s.store, now.Add(-7*24*time.Hour), now)

	hourly, weekday, err := s.store.ListHourlyAndWeekdayCadence(now.AddDate(0, 0, -90), loc)
	if err != nil {
		hourly = []store.HourlyCadencePoint{}
		weekday = []store.WeekdayCadencePoint{}
	}

	summaries, _ := s.store.ListProviderAccountSummaries()
	allTimeByProv, _ := s.store.TotalEventsAndTokensByProvider()
	totalSessions, _ := s.store.TotalSessionsCount()
	plans, _ := s.store.ListSubscriptionPlans()
	billing := analytics.ComputeBillingSummary(cfg, plans, now)

	// Compute all-time ROIs (for cache savings & favorite model) using billing history.
	allEvents, _ := s.store.ListUsageEventsSince("", time.Unix(0, 0).UTC())
	earliestByProv, _ := s.store.EarliestEventByProvider()
	planMeta := make(map[string]analytics.PlanCostMeta, len(cfg.Providers))
	for provName := range cfg.Providers {
		fbDays := 30.0
		if et, ok := earliestByProv[provName]; ok {
			if sp := now.Sub(et).Hours() / 24.0; sp > fbDays {
				fbDays = sp
			}
		}
		cost, usedManual, monthsPaid := analytics.PlanCostForPeriod(cfg, plans, provName, time.Unix(0, 0).UTC(), now, true, fbDays)
		src := "estimated_rate"
		if usedManual {
			src = "billing_history"
		}
		planMeta[provName] = analytics.PlanCostMeta{CostUSD: cost, Source: src, MonthsPaid: monthsPaid}
	}
	allROIs, costRows := analytics.ComputeCostAndROIWithPlanCosts(cfg, allEvents, nil, nil, 30, planMeta)
	favModel := ""
	var maxModelUSD float64
	for _, cr := range costRows {
		if cr.APIEquivUSD > maxModelUSD {
			maxModelUSD = cr.APIEquivUSD
			favModel = cr.Model
		}
	}

	hmInput := make([]struct {
		Date   string
		Tokens int64
	}, len(heatmap))
	for i, d := range heatmap {
		hmInput[i].Date = d.Date
		hmInput[i].Tokens = d.Tokens
	}
	insights := analytics.ComputeInsights(analytics.InsightsInput{
		Now:            now,
		Summaries:      summaries,
		AllTimeByProv:  allTimeByProv,
		DailyHeatmap:   hmInput,
		HourlyCadence:  hourly,
		WeekdayCadence: weekday,
		TotalSessions:  totalSessions,
		Billing:        billing,
		AllTimeROIs:    allROIs,
		FavoriteModel:  favModel,
	})

	// Build server-side waking-hours-aware trajectory forecasts and previous-week ghost overlay.
	latestSnaps, _ := s.store.LatestQuotaSnapshots()
	latestSnaps = store.FilterAuthoritativeSnapshots(latestSnaps)
	history14d, _ := s.store.ListQuotaSnapshotsSince(now.AddDate(0, 0, -14))
	recent15m, _ := s.store.RecentProviderActivity(now.Add(-15 * time.Minute))
	weights := analytics.LoadModelWeightMap(s.store)
	since30d := now.AddDate(0, 0, -30)
	events30d := make([]store.UsageEvent, 0, len(allEvents))
	for _, ev := range allEvents {
		if !ev.TS.Before(since30d) {
			events30d = append(events30d, ev)
		}
	}
	evals := make(map[string]analytics.BucketEvaluation, len(latestSnaps))
	for _, sn := range latestSnaps {
		evals[sn.Provider+"|"+sn.BucketGroup] = analytics.EvaluateBucket(s.store, cfg, sn, events30d, weights, now)
	}
	cadence := analytics.BuildCadenceProfile(hourly, weekday, cfg.ActiveHours, loc)
	forecasts := analytics.BuildBucketWindowForecasts(analytics.ForecastInput{
		Now:          now,
		Config:       cfg,
		LatestSnaps:  latestSnaps,
		HistorySnaps: history14d,
		Evaluations:  evals,
		RecentActive: recent15m,
		Cadence:      cadence,
	})
	if forecasts == nil {
		forecasts = []analytics.BucketWindowForecast{}
	}
	prevCycleWeekly := analytics.BuildPreviousCycleWeeklySeries(latestSnaps, history14d, now)
	if prevCycleWeekly == nil {
		prevCycleWeekly = []analytics.PreviousCyclePoint{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at":          now,
		"timezone":              cfg.Timezone,
		"active_hours":          cfg.ActiveHours,
		"target_remaining_pct":  cfg.Alerts.WeeklyTargetRemainingPct,
		"quota_source":          quotaSource,
		"weekly_quota_series":   weeklyQuota,
		"previous_cycle_weekly": prevCycleWeekly,
		"forecasts":             forecasts,
		"activity_heatmap":      heatmap,
		"hourly_cadence":        hourly,
		"weekday_cadence":       weekday,
		"insights":              insights,
	})
}

func buildActivityHeatmap(st *store.Store, now time.Time, loc *time.Location) []HeatmapDay {
	if loc == nil {
		loc = time.UTC
	}
	heatmapSince := now.AddDate(0, 0, -365)
	heatmapSinceStr := heatmapSince.In(loc).Format("2006-01-02")
	localAll, _ := st.ListDailyTokenSeriesSinceInLocation(heatmapSince, loc)
	codexLocalByDay := map[string]int64{}
	otherByDay := map[string]int64{}
	for _, pt := range localAll {
		if pt.Provider == "codex" {
			codexLocalByDay[pt.Date] += pt.Total
		} else {
			otherByDay[pt.Date] += pt.Total
		}
	}
	codexAcctByDay := map[string]int64{}
	if acctRows, aerr := st.ListProviderDailyTotals("codex", heatmapSinceStr); aerr == nil {
		for _, ar := range acctRows {
			codexAcctByDay[ar.Date] += ar.Tokens
		}
	}
	daySet := map[string]bool{}
	for d := range codexLocalByDay {
		daySet[d] = true
	}
	for d := range otherByDay {
		daySet[d] = true
	}
	for d := range codexAcctByDay {
		daySet[d] = true
	}
	heatmap := make([]HeatmapDay, 0, len(daySet))
	for d := range daySet {
		cDay := codexAcctByDay[d]
		if codexLocalByDay[d] > cDay {
			cDay = codexLocalByDay[d]
		}
		heatmap = append(heatmap, HeatmapDay{Date: d, Tokens: cDay + otherByDay[d]})
	}
	sort.Slice(heatmap, func(i, j int) bool { return heatmap[i].Date < heatmap[j].Date })
	return heatmap
}

// buildQuotaSeries queries Prometheus (with a 24h high-resolution fallback when long-range steps
// miss sparse recent scrapes) and merges earlier SQLite quota snapshots so every range shows full trends.
func buildQuotaSeries(ctx context.Context, cfg *config.Config, st *store.Store, start, end time.Time) ([]QuotaSeriesPoint, string) {
	source := "sqlite"
	var promPts []QuotaSeriesPoint
	if cfg.PrometheusURL != "" {
		span := end.Sub(start)
		stepSec := int(span.Seconds() / 160)
		if stepSec < 300 {
			stepSec = 300
		}
		maxStep := 3600
		if span > 30*24*time.Hour {
			maxStep = 10800
		}
		if stepSec > maxStep {
			stepSec = maxStep
		}
		if pts, ok := queryPrometheusQuotaSeries(ctx, cfg.PrometheusURL, start, end, stepSec); ok && len(pts) > 0 {
			promPts = pts
			source = "prometheus"
		}
		// If wide-range step yielded fewer than 2 distinct timestamps (e.g. Prometheus just started
		// scraping recently), fetch the last 24h at 5-minute resolution so live trends render smoothly.
		if countDistinctTS(promPts) < 2 && span > 24*time.Hour {
			hiStart := end.Add(-24 * time.Hour)
			if start.After(hiStart) {
				hiStart = start
			}
			if hiPts, ok := queryPrometheusQuotaSeries(ctx, cfg.PrometheusURL, hiStart, end, 300); ok && len(hiPts) > 0 {
				promPts = mergeQuotaPoints(promPts, hiPts)
				source = "prometheus"
			}
		}
	}

	var sqlitePts []QuotaSeriesPoint
	if snaps, serr := st.ListQuotaSnapshotsSince(start); serr == nil {
		for _, sn := range snaps {
			ts := sn.TS.UTC().Format(time.RFC3339)
			if sn.HasWeeklyWindow {
				sqlitePts = append(sqlitePts, QuotaSeriesPoint{
					TS:       ts,
					Provider: sn.Provider,
					Bucket:   sn.BucketGroup,
					Window:   "weekly",
					Pct:      sn.UsedWeeklyPct,
					Official: sn.UsedWeeklyPct,
				})
			}
			if sn.Has5hWindow {
				sqlitePts = append(sqlitePts, QuotaSeriesPoint{
					TS:       ts,
					Provider: sn.Provider,
					Bucket:   sn.BucketGroup,
					Window:   "5h",
					Pct:      sn.Used5hPct,
					Official: sn.Used5hPct,
				})
			}
			if sn.HasMonthlyWindow {
				sqlitePts = append(sqlitePts, QuotaSeriesPoint{
					TS:       ts,
					Provider: sn.Provider,
					Bucket:   sn.BucketGroup,
					Window:   "monthly",
					Pct:      sn.UsedMonthlyPct,
					Official: sn.UsedMonthlyPct,
				})
			}
		}
	}

	if len(promPts) == 0 {
		if sqlitePts == nil {
			sqlitePts = []QuotaSeriesPoint{}
		}
		return sqlitePts, "sqlite"
	}

	merged := mergeQuotaPoints(sqlitePts, promPts)
	if merged == nil {
		merged = []QuotaSeriesPoint{}
	}
	return merged, source
}

func countDistinctTS(pts []QuotaSeriesPoint) int {
	if len(pts) == 0 {
		return 0
	}
	seen := make(map[string]bool, len(pts))
	for _, p := range pts {
		if len(p.TS) >= 16 {
			seen[p.TS[:16]] = true
		} else {
			seen[p.TS] = true
		}
	}
	return len(seen)
}

// mergeQuotaPoints merges secondary (SQLite) and primary (Prometheus) points,
// letting primary win on identical (provider, bucket, window, minute) keys.
func mergeQuotaPoints(secondary, primary []QuotaSeriesPoint) []QuotaSeriesPoint {
	byKey := make(map[string]QuotaSeriesPoint, len(secondary)+len(primary))
	keyOf := func(p QuotaSeriesPoint) string {
		minKey := p.TS
		if len(minKey) >= 16 {
			minKey = minKey[:16]
		}
		return p.Provider + "|" + p.Bucket + "|" + p.Window + "|" + minKey
	}
	for _, p := range secondary {
		byKey[keyOf(p)] = p
	}
	for _, p := range primary {
		byKey[keyOf(p)] = p
	}
	out := make([]QuotaSeriesPoint, 0, len(byKey))
	for _, p := range byKey {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TS != out[j].TS {
			return out[i].TS < out[j].TS
		}
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].Bucket < out[j].Bucket
	})
	return out
}

func queryPrometheusQuotaSeries(ctx context.Context, baseURL string, start, end time.Time, stepSec int) ([]QuotaSeriesPoint, bool) {
	if stepSec < 60 {
		stepSec = 60
	}
	estPts, ok := queryPrometheusMetricRange(ctx, baseURL, `ai_tracker_quota_estimated_percent{window=~"5h|weekly|monthly"}`, start, end, stepSec)
	if !ok {
		return nil, false
	}
	offPts, offOK := queryPrometheusMetricRange(ctx, baseURL, `ai_tracker_quota_used_percent{window=~"5h|weekly|monthly"}`, start, end, stepSec)
	if offOK && len(offPts) > 0 {
		offByKey := make(map[string]float64, len(offPts))
		for _, op := range offPts {
			minKey := op.TS
			if len(minKey) >= 16 {
				minKey = minKey[:16]
			}
			offByKey[op.Provider+"|"+op.Bucket+"|"+op.Window+"|"+minKey] = op.Pct
		}
		for i := range estPts {
			minKey := estPts[i].TS
			if len(minKey) >= 16 {
				minKey = minKey[:16]
			}
			if v, found := offByKey[estPts[i].Provider+"|"+estPts[i].Bucket+"|"+estPts[i].Window+"|"+minKey]; found {
				estPts[i].Official = v
			}
		}
	}
	sort.Slice(estPts, func(i, j int) bool { return estPts[i].TS < estPts[j].TS })
	return estPts, true
}

func queryPrometheusMetricRange(ctx context.Context, baseURL, expr string, start, end time.Time, stepSec int) ([]QuotaSeriesPoint, bool) {
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	u := fmt.Sprintf("%s/api/v1/query_range?query=%s&start=%d&end=%d&step=%ds",
		baseURL,
		url.QueryEscape(expr),
		start.Unix(),
		end.Unix(),
		stepSec,
	)
	req, err := http.NewRequestWithContext(qctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, false
	}
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var payload struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Values [][]any           `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || payload.Status != "success" {
		return nil, false
	}
	var out []QuotaSeriesPoint
	for _, series := range payload.Data.Result {
		prov := series.Metric["provider"]
		bucket := series.Metric["bucket_group"]
		win := series.Metric["window"]
		for _, pair := range series.Values {
			if len(pair) < 2 {
				continue
			}
			tsFloat, ok1 := pair[0].(float64)
			valStr, ok2 := pair[1].(string)
			if !ok1 || !ok2 {
				continue
			}
			val, err := strconv.ParseFloat(valStr, 64)
			if err != nil {
				continue
			}
			out = append(out, QuotaSeriesPoint{
				TS:       time.Unix(int64(tsFloat), 0).UTC().Format(time.RFC3339),
				Provider: prov,
				Bucket:   bucket,
				Window:   win,
				Pct:      val,
				Official: val,
			})
		}
	}
	return out, true
}
