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
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	if isAll {
		since = time.Unix(0, 0).UTC()
	}

	dailyTokens, err := s.store.ListDailyTokenSeriesSince(since)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if dailyTokens == nil {
		dailyTokens = []store.DailyTokenPoint{}
	}

	// Prefer Prometheus query_range for high-resolution quota curve; fall back cleanly to SQLite.
	source := "sqlite"
	quotaSince := since
	if isAll || days > 90 {
		quotaSince = now.Add(-90 * 24 * time.Hour)
	}
	var quotaSeries []QuotaSeriesPoint
	if cfg.PrometheusURL != "" {
		if pts, ok := queryPrometheusQuotaSeries(r.Context(), cfg.PrometheusURL, quotaSince, now); ok && len(pts) > 0 {
			quotaSeries = pts
			source = "prometheus"
		}
	}
	if len(quotaSeries) == 0 {
		if snaps, serr := s.store.ListQuotaSnapshotsSince(quotaSince); serr == nil {
			for _, sn := range snaps {
				if sn.HasWeeklyWindow {
					quotaSeries = append(quotaSeries, QuotaSeriesPoint{
						TS:       sn.TS.UTC().Format(time.RFC3339),
						Provider: sn.Provider,
						Bucket:   sn.BucketGroup,
						Window:   "weekly",
						Pct:      sn.UsedWeeklyPct,
						Official: sn.UsedWeeklyPct,
					})
				}
				if sn.Has5hWindow {
					quotaSeries = append(quotaSeries, QuotaSeriesPoint{
						TS:       sn.TS.UTC().Format(time.RFC3339),
						Provider: sn.Provider,
						Bucket:   sn.BucketGroup,
						Window:   "5h",
						Pct:      sn.Used5hPct,
						Official: sn.Used5hPct,
					})
				}
			}
		}
	}
	if quotaSeries == nil {
		quotaSeries = []QuotaSeriesPoint{}
	}

	// Build 365-day activity heatmap combining local daily totals + Codex account daily buckets without double counting.
	heatmapSince := now.AddDate(0, 0, -365)
	heatmapSinceStr := heatmapSince.Format("2006-01-02")
	localAll, _ := s.store.ListDailyTokenSeriesSince(heatmapSince)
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
	if acctRows, aerr := s.store.ListProviderDailyTotals("codex", heatmapSinceStr); aerr == nil {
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

	writeJSON(w, http.StatusOK, map[string]any{
		"range_label":      rangeLabel,
		"source":           source,
		"daily_tokens":     dailyTokens,
		"quota_series":     quotaSeries,
		"activity_heatmap": heatmap,
	})
}

func queryPrometheusQuotaSeries(ctx context.Context, baseURL string, start, end time.Time) ([]QuotaSeriesPoint, bool) {
	span := end.Sub(start)
	stepSec := int(span.Seconds() / 120)
	if stepSec < 300 {
		stepSec = 300
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	u := fmt.Sprintf("%s/api/v1/query_range?query=%s&start=%d&end=%d&step=%ds",
		baseURL,
		url.QueryEscape(`ai_tracker_quota_estimated_percent{window=~"5h|weekly"}`),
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
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out, true
}
