package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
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
	mu             sync.RWMutex
	settingsMu     sync.Mutex
	cfg            *config.Config
	store          *store.Store
	scheduler      *poller.Scheduler
	versionChecker *poller.VersionChecker
	alerts         *alerts.Engine
	exporter       *metrics.Exporter
	webDir         string
	mux            *http.ServeMux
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
	s.mux.HandleFunc("GET /api/v1/timeseries", s.handleTimeseries)
	s.mux.HandleFunc("GET /api/v1/static-charts", s.handleStaticCharts)
	s.mux.HandleFunc("GET /api/v1/analytics/probabilistic", s.handleGetProbabilisticAnalytics)
	s.mux.HandleFunc("POST /api/v1/analytics/refresh", s.handleRefreshProbabilisticAnalytics)
	s.mux.HandleFunc("GET /api/v1/history/periods", s.handlePeriodHistory)
	s.mux.HandleFunc("GET /api/v1/resets/special", s.handleListSpecialResets)
	s.mux.HandleFunc("PATCH /api/v1/resets/special/{id}", s.handleUpdateSpecialReset)
	s.mux.HandleFunc("GET /api/v1/billing/plans", s.handleListBillingPlans)
	s.mux.HandleFunc("POST /api/v1/billing/plans", s.handleCreateBillingPlan)
	s.mux.HandleFunc("PUT /api/v1/billing/plans/{id}", s.handleUpdateBillingPlan)
	s.mux.HandleFunc("DELETE /api/v1/billing/plans/{id}", s.handleDeleteBillingPlan)
	s.mux.HandleFunc("GET /api/v1/logs", s.handleLogs)
	s.mux.HandleFunc("POST /api/v1/logs/acknowledge", s.handleAcknowledgeLogs)
	s.mux.HandleFunc("POST /api/v1/logs/{id}/acknowledge", s.handleAcknowledgeLog)
	s.mux.HandleFunc("DELETE /api/v1/logs", s.handleClearLogs)
	s.mux.HandleFunc("DELETE /api/v1/logs/{id}", s.handleDeleteLog)
	s.mux.HandleFunc("GET /api/v1/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/v1/settings", s.handlePutSettings)
	s.mux.HandleFunc("GET /api/v1/ratios", s.handleListRatios)
	s.mux.HandleFunc("DELETE /api/v1/ratios/{provider}/{bucket}", s.handleResetBucketRatios)
	s.mux.HandleFunc("POST /api/v1/calibrate", s.handleCalibrate)
	s.mux.HandleFunc("POST /api/v1/providers/{provider}/poll", s.handleManualPoll)
	s.mux.HandleFunc("POST /api/v1/providers/{provider}/check-version", s.handleCheckProviderVersion)
	s.mux.HandleFunc("POST /api/v1/providers/{provider}/retry-auth", s.handleRetryAuth)
	s.mux.HandleFunc("POST /api/v1/alerts/test", s.handleTestAlert)
	s.mux.HandleFunc("POST /api/v1/alerts/morning-brief", s.handleSendMorningBrief)
	s.mux.HandleFunc("POST /api/v1/alerts/morning-brief/preview", s.handlePreviewMorningBrief)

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
		// Prevent historic local_jsonl snapshots from overwriting or creating shadow buckets
		// once a provider has any authoritative official/calibrated snapshot.
		if snap.Source == "local_jsonl" {
			if hasOff, herr := s.store.HasOfficialQuotaSnapshot(snap.Provider); herr == nil && hasOff {
				continue
			}
			if prev != nil && !snap.TS.After(prev.TS) {
				continue
			}
		}
		if _, err := s.store.InsertQuotaSnapshot(snap); err != nil {
			return inserted, err
		}
		_, _ = analytics.ReconcileSnapshot(s.store, prev, snap)
	}
	for _, hv := range batch.CLIVersions {
		if hv.ReportedAt.IsZero() {
			hv.ReportedAt = time.Now().UTC()
		}
		if hv.HostRole == "" {
			hv.HostRole = "agent"
		}
		if err := s.store.UpsertHostCLIVersion(hv); err != nil {
			continue
		}
		h, herr := s.store.GetProviderHealth(hv.Provider)
		if herr == nil && h.LatestCLIVersion != "" && hv.InstalledVersion != "" && poller.CompareSemver(hv.InstalledVersion, h.LatestCLIVersion) < 0 {
			if !h.UpdateAvailable {
				h.UpdateAvailable = true
				_ = s.store.UpsertProviderHealth(h)
			}
			if s.alerts != nil {
				hint := hv.UpdateHint
				if hint == "" {
					hint = poller.UpdateHintFor(hv.Provider, hv.HostRole, cfg.Providers[hv.Provider])
				}
				s.alerts.NotifyHostCLIUpdate(context.Background(), time.Now().UTC(), hv.Provider, hv.HostID, hv.HostRole, hv.InstalledVersion, h.LatestCLIVersion, hint)
			}
		}
	}
	return inserted, nil
}

func (s *Server) buildLogCounts(now time.Time) map[string]int {
	logTotal, logErrs, logWarns, _ := s.store.CountActivityLogsSince(now.Add(-24 * time.Hour))
	unackedErrs, unackedWarns, issuesTotal, _ := s.store.CountActivityLogIssues()
	return map[string]int{
		"total":                   logTotal,
		"errors_24h":              logErrs,
		"warnings_24h":            logWarns,
		"unacknowledged_errors":   unackedErrs,
		"unacknowledged_warnings": unackedWarns,
		"issues_total":            issuesTotal,
	}
}

func normalizeIssueLevel(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all", "issues":
		return "", true
	case "warn", "error":
		return strings.ToLower(strings.TrimSpace(raw)), true
	default:
		return "", false
	}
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
	status := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	if status == "all" {
		status = ""
	}
	logs, err := s.store.ListActivityLogsFiltered(limit, level, provider, status)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if logs == nil {
		logs = []store.ActivityLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"logs":       logs,
		"log_counts": s.buildLogCounts(time.Now().UTC()),
	})
}

func (s *Server) handleAcknowledgeLog(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid log id"})
		return
	}
	now := time.Now().UTC()
	if err := s.store.AcknowledgeActivityLog(id, now); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "log not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"acknowledged": 1,
		"log_counts":   s.buildLogCounts(now),
	})
}

func (s *Server) handleAcknowledgeLogs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Level    string `json:"level"`
		Provider string `json:"provider"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
	}
	level, ok := normalizeIssueLevel(req.Level)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid level; expected warn, error, issues, or all"})
		return
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "all" {
		provider = ""
	}
	now := time.Now().UTC()
	n, err := s.store.AcknowledgeActivityLogs(level, provider, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"acknowledged": n,
		"log_counts":   s.buildLogCounts(now),
	})
}

func (s *Server) handleDeleteLog(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid log id"})
		return
	}
	if err := s.store.DeleteActivityLog(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "log not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":    1,
		"log_counts": s.buildLogCounts(time.Now().UTC()),
	})
}

func (s *Server) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	level, ok := normalizeIssueLevel(r.URL.Query().Get("level"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid level; expected warn, error, issues, or all"})
		return
	}
	provider := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider")))
	if provider == "all" {
		provider = ""
	}
	n, err := s.store.ClearActivityLogs(level, provider)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":    n,
		"log_counts": s.buildLogCounts(time.Now().UTC()),
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.GetConfig().ToRuntimeSettings())
}

func (s *Server) buildRatiosPayload(now time.Time) map[string]any {
	cfg := s.GetConfig()
	snaps, _ := s.store.LatestQuotaSnapshots()
	snaps = store.FilterAuthoritativeSnapshots(snaps)

	type bucketRatioDetail struct {
		analytics.BucketRatioProfile
		DisplayName   string                    `json:"display_name"`
		RecentSamples []store.WindowRatioSample `json:"recent_samples"`
	}
	buckets := make([]bucketRatioDetail, 0, len(snaps))
	for _, snap := range snaps {
		pc := cfg.Providers[snap.Provider]
		display := pc.DisplayName
		if display == "" {
			display = snap.Provider
		}
		has5h := analytics.EffectiveHas5h(cfg, snap)
		prof := analytics.LoadBucketRatioProfile(s.store, cfg, snap, has5h, now)
		recent, _ := s.store.ListWindowRatioSamples(snap.Provider, snap.BucketGroup, "", 12)
		if recent == nil {
			recent = []store.WindowRatioSample{}
		}
		buckets = append(buckets, bucketRatioDetail{
			BucketRatioProfile: prof,
			DisplayName:        display,
			RecentSamples:      recent,
		})
	}
	weights, _ := s.store.ListModelWeights()
	if weights == nil {
		weights = []store.ModelWeight{}
	}
	return map[string]any{
		"generated_at":  now,
		"buckets":       buckets,
		"model_weights": weights,
	}
}

func (s *Server) handleListRatios(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.buildRatiosPayload(time.Now().UTC()))
}

func (s *Server) handleResetBucketRatios(w http.ResponseWriter, r *http.Request) {
	prov := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	bucket := strings.TrimSpace(r.PathValue("bucket"))
	if prov == "" || bucket == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider and bucket are required"})
		return
	}
	if err := s.store.DeleteWindowRatioData(prov, bucket); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	now := time.Now().UTC()
	_ = s.store.InsertActivityLog(store.ActivityLog{
		TS:       now,
		Level:    "info",
		Provider: prov,
		Source:   "calibrate",
		Summary:  "Reset learned window ratios for " + prov + " (" + bucket + ")",
		Details:  "Cleared empirical ratio samples and cycle baselines; falling back to configured/default priors.",
	})
	writeJSON(w, http.StatusOK, s.buildRatiosPayload(now))
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read settings body"})
		return
	}

	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	next := s.GetConfig()
	if err := next.ApplyRuntimeSettingsJSON(raw, false); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	updated := next.ToRuntimeSettings()

	// Persist to SQLite before committing to in-memory config so memory and DB never diverge.
	if err := s.store.SaveSettingJSON("runtime_settings", updated); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	s.mu.Lock()
	s.cfg = next
	s.mu.Unlock()

	if s.scheduler != nil {
		s.scheduler.Reschedule()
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

func (s *Server) handleCheckProviderVersion(w http.ResponseWriter, r *http.Request) {
	prov := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	cfg := s.GetConfig()
	pc, ok := cfg.Providers[prov]
	if !ok || !pc.Enabled {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown or disabled provider: " + prov})
		return
	}
	if pc.CLIBinary == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider has no CLI binary configured"})
		return
	}
	vc := s.versionChecker
	if vc == nil {
		vc = &poller.VersionChecker{
			Store:    s.store,
			HostID:   cfg.EffectiveHubHostID(),
			HostRole: "hub",
		}
	}
	if err := vc.CheckProvider(r.Context(), prov, pc); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	now := time.Now().UTC()
	_ = s.store.InsertActivityLog(store.ActivityLog{
		TS:       now,
		Level:    "info",
		Provider: prov,
		Source:   "poller",
		Summary:  "Manual CLI version check completed for " + prov,
		Details:  "Checked on hub host " + cfg.EffectiveHubHostID(),
	})
	var matched *ProviderHealthView
	for _, hv := range s.buildProviderHealthViews(cfg, now) {
		if hv.Provider == prov {
			c := hv
			matched = &c
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"health": matched})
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
	cfg := s.GetConfig()
	mb := cfg.Alerts.MorningBrief
	pushMode := "audible"
	if mb.Silent {
		pushMode = "silent"
	}
	sched := alerts.MorningBriefScheduledTime(cfg, now).Format("15:04")
	sampleLine := alerts.FormatQuotaLine(mb.Format, "5h", 72, "sample meter")
	if mb.Format == "cards" {
		sampleLine = "┃ " + sampleLine
	}
	body := fmt.Sprintf(
		"Outbound Telegram alerting is configured and ready.\n%s\nStyle: %s\nMorning brief: %s · %s (%s)\nQuiet hours: %02d:00–%02d:00",
		sampleLine, mb.Format, pushMode, sched, cfg.Timezone,
		cfg.QuietHours.StartHour, cfg.QuietHours.EndHour,
	)
	status, err := s.alerts.Dispatch(
		r.Context(), now,
		"manual-test-"+strconv.FormatInt(now.UnixNano(), 10),
		"system", "test_alert", "info",
		"Test notification",
		body,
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

func (s *Server) handlePreviewMorningBrief(w http.ResponseWriter, r *http.Request) {
	if s.alerts == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "alerts engine unavailable"})
		return
	}
	override := s.GetConfig().Alerts.MorningBrief
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read morning brief config"})
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &override); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid morning brief config JSON"})
				return
			}
			if err := override.Validate(); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
		}
	}
	title, body, hasContent := s.alerts.BuildMorningBrief(time.Now().UTC(), &override, nil)
	htmlText := ""
	if hasContent {
		htmlText = alerts.FormatTelegramHTML("info", "morning_brief", title, body)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"title":       title,
		"body":        body,
		"html":        htmlText,
		"has_content": hasContent,
	})
}

func (s *Server) handleSendMorningBrief(w http.ResponseWriter, r *http.Request) {
	if s.alerts == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "alerts engine unavailable"})
		return
	}
	var overridePtr *config.MorningBriefConfig
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read morning brief config"})
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			override := s.GetConfig().Alerts.MorningBrief
			if err := json.Unmarshal(raw, &override); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid morning brief config JSON"})
				return
			}
			if err := override.Validate(); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			overridePtr = &override
		}
	}
	now := time.Now().UTC()
	status, err := s.alerts.SendMorningBriefNow(r.Context(), now, overridePtr)
	if err != nil {
		_ = s.store.InsertActivityLog(store.ActivityLog{
			TS:       now,
			Level:    "error",
			Provider: "system",
			Source:   "alerts",
			Summary:  "Manual morning brief failed",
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
		Summary:  "Manual morning brief triggered",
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
