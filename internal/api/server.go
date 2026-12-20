package api

import (
	"compress/gzip"
	"crypto/subtle"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Idanbot/ai-tracker/internal/alerts"
	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/ingest"
	"github.com/Idanbot/ai-tracker/internal/metrics"
	"github.com/Idanbot/ai-tracker/internal/poller"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// Server wires REST endpoints, OTLP ingestion, Prometheus /metrics, and static SvelteKit hosting.
type Server struct {
	mu        sync.RWMutex
	cfg       *config.Config
	store     *store.Store
	scheduler *poller.Scheduler
	alerts    *alerts.Engine
	exporter  *metrics.Exporter
	webDir    string
	mux       *http.ServeMux
}

// NewServer constructs the HTTP API server.
func NewServer(cfg *config.Config, s *store.Store, sched *poller.Scheduler, alertEng *alerts.Engine, exp *metrics.Exporter, webDir string) *Server {
	srv := &Server{
		cfg:       cfg,
		store:     s,
		scheduler: sched,
		alerts:    alertEng,
		exporter:  exp,
		webDir:    webDir,
		mux:       http.NewServeMux(),
	}
	srv.routes()
	return srv
}

// GetConfig returns a thread-safe clone of the active Config.
func (s *Server) GetConfig() *config.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Clone()
}

// Handler returns the root http.Handler with security headers and gzip compression.
func (s *Server) Handler() http.Handler {
	return withSecurityHeaders(withGzip(s.mux))
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	if s.exporter != nil {
		s.mux.Handle("GET /metrics", s.exporter.Handler(s.store, s.GetConfig))
	}
	s.mux.HandleFunc("POST /otlp/v1/metrics", s.requireIngestAuth(s.handleOTLPMetrics))
	s.mux.HandleFunc("POST /otlp/v1/logs", s.requireIngestAuth(s.handleOTLPLogs))
	s.mux.HandleFunc("POST /api/v1/ingest/events", s.requireIngestAuth(s.handleIngestEvents))
	s.mux.HandleFunc("POST /api/v1/hooks/antigravity", s.requireIngestAuth(s.handleAntigravityHook))

	s.mux.HandleFunc("GET /api/v1/dashboard", s.handleDashboard)
	s.mux.HandleFunc("GET /api/v1/logs", s.handleLogs)
	s.mux.HandleFunc("GET /api/v1/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/v1/settings", s.handlePutSettings)
	s.mux.HandleFunc("POST /api/v1/calibrate", s.handleCalibrate)
	s.mux.HandleFunc("POST /api/v1/providers/{provider}/poll", s.handleManualPoll)
	s.mux.HandleFunc("POST /api/v1/providers/{provider}/retry-auth", s.handleRetryAuth)
	s.mux.HandleFunc("POST /api/v1/alerts/test", s.handleTestAlert)

	s.mux.HandleFunc("/", s.handleStatic)
}

func (s *Server) requireIngestAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := s.GetConfig().IngestToken
		if tok != "" {
			auth := strings.TrimSpace(r.Header.Get("Authorization"))
			provided := strings.TrimPrefix(auth, "Bearer ")
			if auth == "" || !strings.HasPrefix(auth, "Bearer ") || subtle.ConstantTimeCompare([]byte(provided), []byte(tok)) != 1 {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
		}
		next(w, r)
	}
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "ts": time.Now().UTC()})
}

func (s *Server) handleOTLPMetrics(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read body failed"})
		return
	}
	res, err := ingest.ParseOTLPMetrics(body, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	inserted, err := s.persistBatch(res)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": inserted})
}

func (s *Server) handleOTLPLogs(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read body failed"})
		return
	}
	res, err := ingest.ParseOTLPLogs(body, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	inserted, err := s.persistBatch(res)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": inserted})
}

func (s *Server) handleIngestEvents(w http.ResponseWriter, r *http.Request) {
	var batch ingest.BatchResult
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&batch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON batch"})
		return
	}
	inserted, err := s.persistBatch(batch)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": inserted, "snapshots": len(batch.Snapshots)})
}

func (s *Server) handleAntigravityHook(w http.ResponseWriter, r *http.Request) {
	var payload ingest.AntigravityHookPayload
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid hook payload"})
		return
	}
	ev := payload.ToUsageEvent(time.Now().UTC())
	inserted, err := s.persistBatch(ingest.BatchResult{Events: []store.UsageEvent{ev}})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": inserted})
}

func (s *Server) persistBatch(batch ingest.BatchResult) (int, error) {
	cfg := s.GetConfig()
	inserted := 0
	for _, ev := range batch.Events {
		if ev.TS.IsZero() {
			ev.TS = time.Now().UTC()
		}
		if ev.APIEquivUSD <= 0 {
			ev.APIEquivUSD = analytics.EventAPICost(cfg, ev)
		}
		if ev.Estimated5hPct == 0 && ev.EstimatedWeeklyPct == 0 {
			p5, pw, err := analytics.EstimateEventPct(s.store, ev)
			if err == nil {
				ev.Estimated5hPct = p5
				ev.EstimatedWeeklyPct = pw
			}
		}
		ok, err := s.store.InsertUsageEvent(ev)
		if err != nil {
			return inserted, err
		}
		if ok {
			inserted++
		}
	}
	for _, snap := range batch.Snapshots {
		if snap.TS.IsZero() {
			snap.TS = time.Now().UTC()
		}
		prev, _ := s.store.LatestQuotaSnapshot(snap.Provider, snap.BucketGroup)
		// Prevent historic local_jsonl snapshots from overwriting newer official_poll snapshots
		// (LatestQuotaSnapshots selects MAX(id)).
		if snap.Source == "local_jsonl" && prev != nil && !snap.TS.After(prev.TS) {
			continue
		}
		if _, err := s.store.InsertQuotaSnapshot(snap); err != nil {
			return inserted, err
		}
		_, _ = analytics.ReconcileSnapshot(s.store, prev, snap)
	}
	return inserted, nil
}

// DashboardBucketView combines latest official quota, live forward estimate, external drift, and 5h planner.
type DashboardBucketView struct {
	Provider              string               `json:"provider"`
	DisplayName           string               `json:"display_name"`
	BucketGroup           string               `json:"bucket_group"`
	PlanType              string               `json:"plan_type"`
	Source                string               `json:"source"`
	LastUpdatedAt         time.Time            `json:"last_updated_at"`
	Has5hWindow           bool                 `json:"has_5h_window"`
	Used5hPct             float64              `json:"used_5h_pct"`
	Estimated5hPct        float64              `json:"estimated_5h_pct"`
	Reset5hAt             *time.Time           `json:"reset_5h_at,omitempty"`
	Idle5h                bool                 `json:"idle_5h"`
	HasWeeklyWindow       bool                 `json:"has_weekly_window"`
	UsedWeeklyPct         float64              `json:"used_weekly_pct"`
	EstimatedWeeklyPct    float64              `json:"estimated_weekly_pct"`
	ResetWeeklyAt         *time.Time           `json:"reset_weekly_at,omitempty"`
	HasMonthlyWindow      bool                 `json:"has_monthly_window"`
	UsedMonthlyPct        float64              `json:"used_monthly_pct"`
	ResetMonthlyAt        *time.Time           `json:"reset_monthly_at,omitempty"`
	ResetCreditsCount     int                  `json:"reset_credits_count"`
	ResetCreditsSummary   string               `json:"reset_credits_summary,omitempty"`
	External5hPct         float64              `json:"external_5h_pct"`
	ExternalWeeklyPct     float64              `json:"external_weekly_pct"`
	Planner               analytics.WeeklyPlan `json:"planner"`
}

// AccountHistoryView exposes provider account-wide lifetime totals alongside period reconciliation.
type AccountHistoryView struct {
	Provider              string `json:"provider"`
	DisplayName           string `json:"display_name"`
	LifetimeTokens        int64  `json:"lifetime_tokens"`
	PeakDailyTokens       int64  `json:"peak_daily_tokens"`
	LongestTurnSec        int64  `json:"longest_turn_sec"`
	CurrentStreakDays     int    `json:"current_streak_days"`
	LongestStreakDays     int    `json:"longest_streak_days"`
	EarliestDate          string `json:"earliest_date"`
	LatestDate            string `json:"latest_date"`
	ActiveDays            int    `json:"active_days"`
	PeriodAccountTokens   int64  `json:"period_account_tokens"`
	PeriodLocalTokens     int64  `json:"period_local_tokens"`
	PeriodUntrackedTokens int64  `json:"period_untracked_tokens"`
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
		buckets = append(buckets, DashboardBucketView{
			Provider:           snap.Provider,
			DisplayName:        display,
			BucketGroup:        snap.BucketGroup,
			PlanType:           snap.PlanType,
			Source:             snap.Source,
			LastUpdatedAt:      snap.TS,
			Has5hWindow:        has5h,
			Used5hPct:          snap.Used5hPct,
			Estimated5hPct:     est5,
			Reset5hAt:          snap.Reset5hAt,
			Idle5h:             idle5h,
			HasWeeklyWindow:    snap.HasWeeklyWindow,
			UsedWeeklyPct:      snap.UsedWeeklyPct,
			EstimatedWeeklyPct: estW,
			ResetWeeklyAt:      snap.ResetWeeklyAt,
			HasMonthlyWindow:    snap.HasMonthlyWindow,
			UsedMonthlyPct:      snap.UsedMonthlyPct,
			ResetMonthlyAt:      snap.ResetMonthlyAt,
			ResetCreditsCount:   snap.ResetCreditsCount,
			ResetCreditsSummary: snap.ResetCreditsSummary,
			External5hPct:       ext5,
			ExternalWeeklyPct:   extW,
			Planner:             plan,
		})
	}

	roisMap, costRows := analytics.ComputeCostAndROI(cfg, events, extWeeklyByProv, trackedWeeklyByProv, periodDays)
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

	var healthList []store.ProviderHealth
	for name, pc := range cfg.Providers {
		if !pc.Enabled {
			continue
		}
		h, _ := s.store.GetProviderHealth(name)
		healthList = append(healthList, h)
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

	// Discover observed models currently falling back to provider "default" pricing.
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
	accountHistory := []AccountHistoryView{}
	if summaries, err := s.store.ListProviderAccountSummaries(); err == nil {
		for _, sum := range summaries {
			pc := cfg.Providers[sum.Provider]
			display := pc.DisplayName
			if display == "" {
				display = sum.Provider
			}
			var periodAcct int64
			if daily, derr := s.store.ListProviderDailyTotals(sum.Provider, sinceDate); derr == nil {
				for _, d := range daily {
					periodAcct += d.Tokens
				}
			}
			periodLocal, _ := s.store.SumLocalTokensSince(sum.Provider, since)
			untracked := periodAcct - periodLocal
			if untracked < 0 {
				untracked = 0
			}
			accountHistory = append(accountHistory, AccountHistoryView{
				Provider:              sum.Provider,
				DisplayName:           display,
				LifetimeTokens:        sum.LifetimeTokens,
				PeakDailyTokens:       sum.PeakDailyTokens,
				LongestTurnSec:        sum.LongestTurnSec,
				CurrentStreakDays:     sum.CurrentStreakDays,
				LongestStreakDays:     sum.LongestStreakDays,
				EarliestDate:          sum.EarliestDate,
				LatestDate:            sum.LatestDate,
				ActiveDays:            sum.ActiveDays,
				PeriodAccountTokens:   periodAcct,
				PeriodLocalTokens:     periodLocal,
				PeriodUntrackedTokens: untracked,
			})
		}
	}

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
	})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	level := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("level")))
	if level == "all" {
		level = ""
	}
	provider := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider")))
	if provider == "all" {
		provider = ""
	}
	logs, err := s.store.ListActivityLogs(limit, level, provider)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if logs == nil {
		logs = []store.ActivityLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.GetConfig().ToRuntimeSettings())
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var rs config.RuntimeSettings
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&rs); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid settings JSON"})
		return
	}
	s.mu.Lock()
	if err := s.cfg.ApplyRuntimeSettings(rs); err != nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	updated := s.cfg.ToRuntimeSettings()
	s.mu.Unlock()

	if err := s.store.SaveSettingJSON("runtime_settings", updated); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleCalibrate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider        string   `json:"provider"`
		BucketGroup     string   `json:"bucket_group"`
		Used5hPct       *float64 `json:"used_5h_pct"`
		UsedWeeklyPct   *float64 `json:"used_weekly_pct"`
		UsedMonthlyPct  *float64 `json:"used_monthly_pct"`
		Has5hWindow     *bool    `json:"has_5h_window"`
		HasWeeklyWindow *bool    `json:"has_weekly_window"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	prov := strings.ToLower(strings.TrimSpace(req.Provider))
	if prov == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider is required"})
		return
	}
	bucket := req.BucketGroup
	if bucket == "" {
		if prov == "opencode" {
			bucket = "opencode-go"
		} else {
			bucket = prov
		}
	}

	now := time.Now().UTC()
	prev, _ := s.store.LatestQuotaSnapshot(prov, bucket)
	snap := store.QuotaSnapshot{
		TS:               now,
		Provider:         prov,
		BucketGroup:      bucket,
		Source:           "manual_calibration",
		Has5hWindow:      true,
		Window5hMins:     300,
		HasWeeklyWindow:  true,
		WindowWeeklyMins: 10080,
	}
	if prev != nil {
		snap.PlanType = prev.PlanType
		snap.Has5hWindow = prev.Has5hWindow
		snap.Used5hPct = prev.Used5hPct
		snap.Reset5hAt = prev.Reset5hAt
		snap.HasWeeklyWindow = prev.HasWeeklyWindow
		snap.UsedWeeklyPct = prev.UsedWeeklyPct
		snap.ResetWeeklyAt = prev.ResetWeeklyAt
		snap.HasMonthlyWindow = prev.HasMonthlyWindow
		snap.UsedMonthlyPct = prev.UsedMonthlyPct
		snap.ResetMonthlyAt = prev.ResetMonthlyAt
	}
	if req.Has5hWindow != nil {
		snap.Has5hWindow = *req.Has5hWindow
	}
	if req.HasWeeklyWindow != nil {
		snap.HasWeeklyWindow = *req.HasWeeklyWindow
	}
	if req.Used5hPct != nil {
		snap.Used5hPct = clampPct(*req.Used5hPct)
		if snap.Reset5hAt == nil || !snap.Reset5hAt.After(now) {
			r5 := now.Add(5 * time.Hour)
			snap.Reset5hAt = &r5
		}
	}
	if req.UsedWeeklyPct != nil {
		snap.UsedWeeklyPct = clampPct(*req.UsedWeeklyPct)
		if prov == "opencode" && (snap.ResetWeeklyAt == nil || !snap.ResetWeeklyAt.After(now)) {
			rw := poller.NextMondayUTC(now)
			snap.ResetWeeklyAt = &rw
		}
	}
	if req.UsedMonthlyPct != nil {
		snap.HasMonthlyWindow = true
		snap.UsedMonthlyPct = clampPct(*req.UsedMonthlyPct)
		if prov == "opencode" && (snap.ResetMonthlyAt == nil || !snap.ResetMonthlyAt.After(now)) {
			day := s.GetConfig().Providers["opencode"].BillingResetDay
			rm := poller.NextMonthlyResetUTC(now, day)
			snap.ResetMonthlyAt = &rm
		}
	}
	if _, err := s.store.InsertQuotaSnapshot(snap); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	rec, _ := analytics.ReconcileSnapshot(s.store, prev, snap)
	_ = s.store.InsertActivityLog(store.ActivityLog{
		TS:       now,
		Level:    "info",
		Provider: prov,
		Source:   "calibrate",
		Summary:  "Manual quota calibration applied for " + prov + " (" + bucket + ")",
		Details:  "Updated via Web UI calibration modal.",
	})
	writeJSON(w, http.StatusOK, map[string]any{"snapshot": snap, "reconciliation": rec})
}

func (s *Server) handleManualPoll(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "scheduler unavailable"})
		return
	}
	prov := r.PathValue("provider")
	snaps, err := s.scheduler.PollOnce(r.Context(), prov, true)
	if err != nil {
		status := http.StatusBadGateway
		if strings.Contains(err.Error(), "rate limited") {
			status = http.StatusTooManyRequests
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": snaps})
}

func (s *Server) handleRetryAuth(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "scheduler unavailable"})
		return
	}
	prov := r.PathValue("provider")
	snaps, err := s.scheduler.RetryAuth(r.Context(), prov)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "recovered", "snapshots": snaps})
}

func (s *Server) handleTestAlert(w http.ResponseWriter, r *http.Request) {
	if s.alerts == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "alerts engine unavailable"})
		return
	}
	now := time.Now().UTC()
	status, err := s.alerts.Dispatch(
		r.Context(), now,
		"manual-test-"+strconv.FormatInt(now.UnixNano(), 10),
		"system", "test_alert", "info",
		"[AI Tracker] Test notification",
		"Outbound Telegram alerting is configured correctly.",
		true,
	)
	if err != nil {
		_ = s.store.InsertActivityLog(store.ActivityLog{
			TS:       now,
			Level:    "error",
			Provider: "system",
			Source:   "alerts",
			Summary:  "Test Telegram alert failed",
			Details:  err.Error(),
		})
		writeJSON(w, http.StatusBadGateway, map[string]string{"status": status, "error": err.Error()})
		return
	}
	_ = s.store.InsertActivityLog(store.ActivityLog{
		TS:       now,
		Level:    "info",
		Provider: "system",
		Source:   "alerts",
		Summary:  "Test Telegram alert triggered",
		Details:  "status=" + status,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/otlp/") {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if s.webDir == "" {
		http.NotFound(w, r)
		return
	}
	clean := filepath.Clean(r.URL.Path)
	if clean == "." || clean == "/" {
		clean = "/index.html"
	}
	full := filepath.Join(s.webDir, clean)
	if !strings.HasPrefix(full, filepath.Clean(s.webDir)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		// SPA fallback to index.html for client-side routes.
		full = filepath.Join(s.webDir, "index.html")
		clean = "/index.html"
	}
	if strings.HasPrefix(clean, "/_app/immutable/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else if strings.HasSuffix(clean, ".html") || clean == "/index.html" {
		// Never use no-store so bfcache works cleanly.
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	http.ServeFile(w, r, full)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func parseRangeDays(raw string) (days int, label string, isAll bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "7d", "7":
		return 7, "7d", false
	case "14d", "14":
		return 14, "14d", false
	case "30d", "30":
		return 30, "30d", false
	case "90d", "90":
		return 90, "90d", false
	case "all":
		return 3650, "all", true
	default:
		return 30, "30d", false
	}
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		next.ServeHTTP(w, r)
	})
}

type gzipResponseWriter struct {
	io.Writer
	http.ResponseWriter
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	return g.Writer.Write(b)
}

func withGzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// promhttp handles its own gzip negotiation on /metrics; wrapping it would double-gzip.
		if r.URL.Path == "/metrics" || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		next.ServeHTTP(&gzipResponseWriter{Writer: gz, ResponseWriter: w}, r)
	})
}
