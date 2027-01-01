package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/alerts"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/metrics"
	"github.com/Idanbot/ai-tracker/internal/poller"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func TestAPIAuthDashboardCalibrateAndSettings(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	cfg.IngestToken = "top-secret"
	if err := SeedDemoData(s, cfg, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	webDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<!doctype html><html lang='en'><body>ok</body></html>"), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(cfg, s, nil, alerts.NewEngine(s, func() *config.Config { return cfg }, nil), metrics.NewExporter(), webDir)
	handler := srv.Handler()

	// Unauthenticated ingest rejected
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/events", bytes.NewBufferString(`{"events":[]}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing bearer token, got %d", rec.Code)
	}

	// Authenticated ingest succeeds
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/events", bytes.NewBufferString(`{"events":[{"provider":"codex","event_id":"api-1","input_tokens":1000,"output_tokens":200,"model":"gpt-6.3-astra","effort":"high"}]}`))
	req2.Header.Set("Authorization", "Bearer top-secret")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", rec2.Code, rec2.Body.String())
	}

	// Dashboard returns seeded data + connected_clients + logs + log_counts + unpriced_observed_models
	reqDash := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard?range=30d", nil)
	recDash := httptest.NewRecorder()
	handler.ServeHTTP(recDash, reqDash)
	if recDash.Code != http.StatusOK {
		t.Fatalf("expected 200 dashboard, got %d", recDash.Code)
	}
	var dash map[string]any
	if err := json.Unmarshal(recDash.Body.Bytes(), &dash); err != nil {
		t.Fatal(err)
	}
	if len(dash["buckets"].([]any)) == 0 || len(dash["models"].([]any)) == 0 {
		t.Fatalf("expected populated dashboard, got %+v", dash)
	}
	if len(dash["connected_clients"].([]any)) == 0 {
		t.Fatalf("expected connected_clients populated, got %+v", dash["connected_clients"])
	}
	if len(dash["logs"].([]any)) == 0 {
		t.Fatalf("expected logs populated, got %+v", dash["logs"])
	}
	if len(dash["unpriced_observed_models"].([]any)) == 0 {
		t.Fatalf("expected unpriced_observed_models populated, got %+v", dash["unpriced_observed_models"])
	}
	ahList := dash["account_history"].([]any)
	if len(ahList) < 4 {
		t.Fatalf("expected combined + 3 provider account_history cards, got %d: %+v", len(ahList), ahList)
	}
	firstAH := ahList[0].(map[string]any)
	if firstAH["coverage_source"] != "combined" || firstAH["provider"] != "all" {
		t.Fatalf("expected first account_history card to be combined/all, got %+v", firstAH)
	}

	// range=all returns range_label="all" and includes historic data
	reqAll := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard?range=all", nil)
	recAll := httptest.NewRecorder()
	handler.ServeHTTP(recAll, reqAll)
	if recAll.Code != http.StatusOK {
		t.Fatalf("expected 200 dashboard all, got %d", recAll.Code)
	}
	var dashAll map[string]any
	if err := json.Unmarshal(recAll.Body.Bytes(), &dashAll); err != nil {
		t.Fatal(err)
	}
	if dashAll["range_label"] != "all" {
		t.Fatalf("expected range_label=all, got %v", dashAll["range_label"])
	}

	// Stale local_jsonl snapshot must NOT overwrite newer official_poll snapshot
	beforeSnap, _ := s.LatestQuotaSnapshot("codex", "codex")
	if beforeSnap == nil || beforeSnap.Source != "official_poll" {
		t.Fatalf("expected official_poll before stale test, got %+v", beforeSnap)
	}
	staleTS := beforeSnap.TS.Add(-24 * time.Hour).Format(time.RFC3339)
	staleBody := `{"events":[],"snapshots":[{"ts":"` + staleTS + `","provider":"codex","bucket_group":"codex","source":"local_jsonl","has_5h_window":true,"used_5h_pct":99}]}`
	reqStale := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/events", bytes.NewBufferString(staleBody))
	reqStale.Header.Set("Authorization", "Bearer top-secret")
	recStale := httptest.NewRecorder()
	handler.ServeHTTP(recStale, reqStale)
	if recStale.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for stale ingest batch, got %d", recStale.Code)
	}
	afterSnap, _ := s.LatestQuotaSnapshot("codex", "codex")
	if afterSnap == nil || afterSnap.Source != "official_poll" || afterSnap.Used5hPct != beforeSnap.Used5hPct {
		t.Fatalf("stale local_jsonl snapshot overwrote official_poll: before=%+v after=%+v", beforeSnap, afterSnap)
	}

	// Logs endpoint supports filtering by level and provider
	reqLogs := httptest.NewRequest(http.MethodGet, "/api/v1/logs?level=error&provider=opencode", nil)
	recLogs := httptest.NewRecorder()
	handler.ServeHTTP(recLogs, reqLogs)
	if recLogs.Code != http.StatusOK {
		t.Fatalf("expected 200 logs, got %d", recLogs.Code)
	}
	var logResp struct {
		Logs []store.ActivityLog `json:"logs"`
	}
	if err := json.Unmarshal(recLogs.Body.Bytes(), &logResp); err != nil {
		t.Fatal(err)
	}
	if len(logResp.Logs) != 1 || logResp.Logs[0].Level != "error" || logResp.Logs[0].Provider != "opencode" {
		t.Fatalf("unexpected filtered logs: %+v", logResp.Logs)
	}

	// Manual calibration endpoint updates opencode
	calReq := httptest.NewRequest(http.MethodPost, "/api/v1/calibrate", bytes.NewBufferString(`{"provider":"opencode","used_5h_pct":33,"used_weekly_pct":48}`))
	calRec := httptest.NewRecorder()
	handler.ServeHTTP(calRec, calReq)
	if calRec.Code != http.StatusOK {
		t.Fatalf("expected 200 calibrate, got %d", calRec.Code)
	}

	// HTML cache header must NOT be no-store (preserves bfcache)
	htmlReq := httptest.NewRequest(http.MethodGet, "/", nil)
	htmlRec := httptest.NewRecorder()
	handler.ServeHTTP(htmlRec, htmlReq)
	if strings.Contains(htmlRec.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("HTML response must not use Cache-Control: no-store")
	}

	// /metrics with Accept-Encoding: gzip must NOT be double-gzipped (Prometheus scrape compatibility)
	mReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	mReq.Header.Set("Accept-Encoding", "gzip")
	mRec := httptest.NewRecorder()
	handler.ServeHTTP(mRec, mReq)
	if mRec.Code != http.StatusOK {
		t.Fatalf("expected 200 /metrics, got %d", mRec.Code)
	}
	if strings.HasPrefix(mRec.Body.String(), "\x1f\x8b") && mRec.Header().Get("Content-Encoding") == "gzip" {
		// Single gzip is valid; verify decompressing yields plain text (not a second gzip header).
		gr, err := gzip.NewReader(bytes.NewReader(mRec.Body.Bytes()))
		if err != nil {
			t.Fatalf("invalid gzip on /metrics: %v", err)
		}
		raw, err := io.ReadAll(gr)
		_ = gr.Close()
		if err != nil || !strings.Contains(string(raw), "ai_tracker_") {
			t.Fatalf("decompressed /metrics invalid or double-gzipped: err=%v prefix=%q", err, string(raw[:min(32, len(raw))]))
		}
	}

	// Dashboard exposes billing_summary + billing_plans
	if dash["billing_summary"] == nil || len(dash["billing_plans"].([]any)) == 0 {
		t.Fatalf("expected billing_summary and billing_plans in dashboard response")
	}

	// Billing plans CRUD lifecycle
	createBody := `{"provider":"claude","plan_name":"Pro","monthly_price_usd":20,"start_month":"2026-11","is_present":true,"note":"trial"}`
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/v1/billing/plans", bytes.NewBufferString(createBody))
	recCreate := httptest.NewRecorder()
	handler.ServeHTTP(recCreate, reqCreate)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 create billing plan, got %d body=%s", recCreate.Code, recCreate.Body.String())
	}
	var createdResp struct {
		Plan store.SubscriptionPlan `json:"plan"`
	}
	if err := json.Unmarshal(recCreate.Body.Bytes(), &createdResp); err != nil || createdResp.Plan.ID == 0 {
		t.Fatalf("unexpected create billing response: %s", recCreate.Body.String())
	}

	reqList := httptest.NewRequest(http.MethodGet, "/api/v1/billing/plans", nil)
	recList := httptest.NewRecorder()
	handler.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 list billing plans, got %d", recList.Code)
	}

	reqDel := httptest.NewRequest(http.MethodDelete, "/api/v1/billing/plans/"+itoaSimple(int(createdResp.Plan.ID)), nil)
	recDel := httptest.NewRecorder()
	handler.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusOK {
		t.Fatalf("expected 200 delete billing plan, got %d body=%s", recDel.Code, recDel.Body.String())
	}

	// Timeseries endpoint falls back to SQLite cleanly when Prometheus URL is unreachable
	cfg.PrometheusURL = "http://127.0.0.1:1"
	reqTS := httptest.NewRequest(http.MethodGet, "/api/v1/timeseries?range=30d", nil)
	recTS := httptest.NewRecorder()
	handler.ServeHTTP(recTS, reqTS)
	if recTS.Code != http.StatusOK {
		t.Fatalf("expected 200 timeseries, got %d body=%s", recTS.Code, recTS.Body.String())
	}
	var tsResp map[string]any
	if err := json.Unmarshal(recTS.Body.Bytes(), &tsResp); err != nil {
		t.Fatal(err)
	}
	if tsResp["source"] != "sqlite" || len(tsResp["daily_tokens"].([]any)) == 0 || len(tsResp["activity_heatmap"].([]any)) == 0 {
		t.Fatalf("unexpected timeseries response: %+v", tsResp)
	}

	// Timeseries with skip_static=1 omits activity_heatmap
	reqTSSkip := httptest.NewRequest(http.MethodGet, "/api/v1/timeseries?range=7d&skip_static=1", nil)
	recTSSkip := httptest.NewRecorder()
	handler.ServeHTTP(recTSSkip, reqTSSkip)
	if recTSSkip.Code != http.StatusOK {
		t.Fatalf("expected 200 timeseries skip_static, got %d", recTSSkip.Code)
	}
	var tsSkipResp map[string]any
	if err := json.Unmarshal(recTSSkip.Body.Bytes(), &tsSkipResp); err != nil {
		t.Fatal(err)
	}
	if _, hasHeat := tsSkipResp["activity_heatmap"]; hasHeat {
		t.Fatalf("expected activity_heatmap omitted when skip_static=1")
	}

	// Static charts endpoint returns 365d heatmap, weekly quota series, hourly/weekday cadence, and insights badges
	reqSC := httptest.NewRequest(http.MethodGet, "/api/v1/static-charts", nil)
	recSC := httptest.NewRecorder()
	handler.ServeHTTP(recSC, reqSC)
	if recSC.Code != http.StatusOK {
		t.Fatalf("expected 200 static-charts, got %d body=%s", recSC.Code, recSC.Body.String())
	}
	var scResp map[string]any
	if err := json.Unmarshal(recSC.Body.Bytes(), &scResp); err != nil {
		t.Fatal(err)
	}
	if len(scResp["activity_heatmap"].([]any)) == 0 || len(scResp["hourly_cadence"].([]any)) != 24 || len(scResp["weekday_cadence"].([]any)) != 7 {
		t.Fatalf("unexpected static-charts shape: %+v", scResp)
	}
	ins, ok := scResp["insights"].(map[string]any)
	if !ok || len(ins["achievements"].([]any)) < 6 {
		t.Fatalf("expected insights achievements populated, got %+v", scResp["insights"])
	}

	// Active last 5m + LimitHit telemetry & authoritative filtering of local_jsonl shadow buckets
	_, _ = s.InsertUsageEvent(store.UsageEvent{
		Provider: "codex", EventID: "recent-5m-1", TS: time.Now().UTC().Add(-2 * time.Minute),
		ClientApp: "codex-cli", HostID: "laptop", SessionID: "s-now", Model: "gpt-6.3-astra", Effort: "high",
		InputTokens: 5000, OutputTokens: 500,
	})
	_, _ = s.InsertQuotaSnapshot(store.QuotaSnapshot{
		TS: time.Now().UTC().Add(-48 * time.Hour), Provider: "codex", BucketGroup: "base_model_inference",
		Source: "local_jsonl", Has5hWindow: true, Used5hPct: 71,
	})
	_, _ = s.InsertQuotaSnapshot(store.QuotaSnapshot{
		TS: time.Now().UTC(), Provider: "codex", BucketGroup: "codex",
		Source: "official_poll", Has5hWindow: true, Used5hPct: 100, HasWeeklyWindow: true, UsedWeeklyPct: 60,
	})
	reqDash2 := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard?range=all", nil)
	recDash2 := httptest.NewRecorder()
	handler.ServeHTTP(recDash2, reqDash2)
	var dash2 struct {
		Buckets []DashboardBucketView `json:"buckets"`
		ROI     []struct {
			Provider          string  `json:"provider"`
			PlanCostSource    string  `json:"plan_cost_source"`
			PeriodPlanCostUSD float64 `json:"period_plan_cost_usd"`
		} `json:"roi"`
	}
	if err := json.Unmarshal(recDash2.Body.Bytes(), &dash2); err != nil {
		t.Fatal(err)
	}
	for _, b := range dash2.Buckets {
		if b.BucketGroup == "base_model_inference" {
			t.Fatalf("shadow local_jsonl bucket leaked into dashboard buckets: %+v", b)
		}
		if b.Provider == "codex" && b.BucketGroup == "codex" {
			if !b.LimitHit || b.LimitHitWindow != "5h" || !b.ActiveLast5m {
				t.Fatalf("expected codex limit_hit=true(5h) and active_last_5m=true, got %+v", b)
			}
		}
	}
	for _, r := range dash2.ROI {
		if r.Provider == "antigravity" && r.PlanCostSource != "billing_history" {
			t.Fatalf("expected antigravity billing_history plan cost source, got %+v", r)
		}
	}

	// Morning brief preview and manual send endpoints.
	reqPrev := httptest.NewRequest(http.MethodPost, "/api/v1/alerts/morning-brief/preview", bytes.NewBufferString(`{"format":"detailed"}`))
	recPrev := httptest.NewRecorder()
	handler.ServeHTTP(recPrev, reqPrev)
	if recPrev.Code != http.StatusOK {
		t.Fatalf("expected 200 from morning-brief/preview, got %d body=%s", recPrev.Code, recPrev.Body.String())
	}
	var prevResp struct {
		Title      string `json:"title"`
		Body       string `json:"body"`
		HasContent bool   `json:"has_content"`
	}
	if err := json.Unmarshal(recPrev.Body.Bytes(), &prevResp); err != nil {
		t.Fatal(err)
	}
	if !prevResp.HasContent || prevResp.Title == "" || prevResp.Body == "" {
		t.Fatalf("expected non-empty morning brief preview, got %+v", prevResp)
	}

	reqSend := httptest.NewRequest(http.MethodPost, "/api/v1/alerts/morning-brief", nil)
	recSend := httptest.NewRecorder()
	handler.ServeHTTP(recSend, reqSend)
	if recSend.Code != http.StatusOK {
		t.Fatalf("expected 200 from morning-brief send, got %d body=%s", recSend.Code, recSend.Body.String())
	}
}

func TestLogsAcknowledgeAndClearEndpoints(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "api-logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	now := time.Now().UTC()
	for _, lg := range []store.ActivityLog{
		{TS: now.Add(-3 * time.Minute), Level: "info", Provider: "codex", Source: "poller", Summary: "poll ok"},
		{TS: now.Add(-2 * time.Minute), Level: "warn", Provider: "codex", Source: "poller", Summary: "codex warn"},
		{TS: now.Add(-1 * time.Minute), Level: "error", Provider: "opencode", Source: "alerts", Summary: "opencode err"},
		{TS: now, Level: "warn", Provider: "opencode", Source: "hermes", Summary: "opencode warn"},
	} {
		if err := s.InsertActivityLog(lg); err != nil {
			t.Fatal(err)
		}
	}

	srv := NewServer(cfg, s, nil, alerts.NewEngine(s, func() *config.Config { return cfg }, nil), metrics.NewExporter(), t.TempDir())
	handler := srv.Handler()

	// List unacknowledged issues.
	reqList := httptest.NewRequest(http.MethodGet, "/api/v1/logs?level=issues&status=unacknowledged", nil)
	recList := httptest.NewRecorder()
	handler.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 logs list, got %d body=%s", recList.Code, recList.Body.String())
	}
	var listResp struct {
		Logs      []store.ActivityLog `json:"logs"`
		LogCounts map[string]int      `json:"log_counts"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Logs) != 3 || listResp.LogCounts["unacknowledged_errors"] != 1 || listResp.LogCounts["unacknowledged_warnings"] != 2 || listResp.LogCounts["issues_total"] != 3 {
		t.Fatalf("unexpected initial logs response: %+v", listResp)
	}

	errID := int(listResp.Logs[1].ID) // opencode err

	// Invalid inputs return 400/404.
	reqBadAck := httptest.NewRequest(http.MethodPost, "/api/v1/logs/abc/acknowledge", nil)
	recBadAck := httptest.NewRecorder()
	handler.ServeHTTP(recBadAck, reqBadAck)
	if recBadAck.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid log id, got %d", recBadAck.Code)
	}
	reqMissingAck := httptest.NewRequest(http.MethodPost, "/api/v1/logs/99999/acknowledge", nil)
	recMissingAck := httptest.NewRecorder()
	handler.ServeHTTP(recMissingAck, reqMissingAck)
	if recMissingAck.Code != http.StatusNotFound {
		t.Fatalf("expected 404 missing log id, got %d", recMissingAck.Code)
	}
	reqBadBulk := httptest.NewRequest(http.MethodPost, "/api/v1/logs/acknowledge", bytes.NewBufferString(`{"level":"info"}`))
	recBadBulk := httptest.NewRecorder()
	handler.ServeHTTP(recBadBulk, reqBadBulk)
	if recBadBulk.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid bulk level, got %d", recBadBulk.Code)
	}
	reqBadClear := httptest.NewRequest(http.MethodDelete, "/api/v1/logs?level=info", nil)
	recBadClear := httptest.NewRecorder()
	handler.ServeHTTP(recBadClear, reqBadClear)
	if recBadClear.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid clear level, got %d", recBadClear.Code)
	}

	// Acknowledge single error.
	reqAckOne := httptest.NewRequest(http.MethodPost, "/api/v1/logs/"+itoaSimple(errID)+"/acknowledge", nil)
	recAckOne := httptest.NewRecorder()
	handler.ServeHTTP(recAckOne, reqAckOne)
	if recAckOne.Code != http.StatusOK {
		t.Fatalf("expected 200 ack one, got %d body=%s", recAckOne.Code, recAckOne.Body.String())
	}

	// Dashboard log_counts reflect acknowledgement immediately.
	reqDash := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard?range=7d", nil)
	recDash := httptest.NewRecorder()
	handler.ServeHTTP(recDash, reqDash)
	if recDash.Code != http.StatusOK {
		t.Fatalf("expected 200 dashboard, got %d body=%s", recDash.Code, recDash.Body.String())
	}
	var dashResp struct {
		LogCounts map[string]int `json:"log_counts"`
	}
	if err := json.Unmarshal(recDash.Body.Bytes(), &dashResp); err != nil {
		t.Fatal(err)
	}
	if dashResp.LogCounts["errors_24h"] != 0 || dashResp.LogCounts["warnings_24h"] != 2 || dashResp.LogCounts["unacknowledged_errors"] != 0 || dashResp.LogCounts["issues_total"] != 3 {
		t.Fatalf("unexpected dashboard log_counts after single ack: %+v", dashResp.LogCounts)
	}

	// Bulk acknowledge with empty body acknowledges remaining warnings.
	reqAckAll := httptest.NewRequest(http.MethodPost, "/api/v1/logs/acknowledge", nil)
	recAckAll := httptest.NewRecorder()
	handler.ServeHTTP(recAckAll, reqAckAll)
	if recAckAll.Code != http.StatusOK {
		t.Fatalf("expected 200 ack all, got %d body=%s", recAckAll.Code, recAckAll.Body.String())
	}
	var ackAllResp struct {
		Acknowledged int            `json:"acknowledged"`
		LogCounts    map[string]int `json:"log_counts"`
	}
	if err := json.Unmarshal(recAckAll.Body.Bytes(), &ackAllResp); err != nil {
		t.Fatal(err)
	}
	if ackAllResp.Acknowledged != 2 || ackAllResp.LogCounts["unacknowledged_warnings"] != 0 || ackAllResp.LogCounts["warnings_24h"] != 0 || ackAllResp.LogCounts["issues_total"] != 3 {
		t.Fatalf("unexpected bulk ack response: %+v", ackAllResp)
	}

	// Delete single error log.
	reqDelOne := httptest.NewRequest(http.MethodDelete, "/api/v1/logs/"+itoaSimple(errID), nil)
	recDelOne := httptest.NewRecorder()
	handler.ServeHTTP(recDelOne, reqDelOne)
	if recDelOne.Code != http.StatusOK {
		t.Fatalf("expected 200 delete one, got %d body=%s", recDelOne.Code, recDelOne.Body.String())
	}
	reqDelMissing := httptest.NewRequest(http.MethodDelete, "/api/v1/logs/"+itoaSimple(errID), nil)
	recDelMissing := httptest.NewRecorder()
	handler.ServeHTTP(recDelMissing, reqDelMissing)
	if recDelMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting missing log, got %d", recDelMissing.Code)
	}

	// Clear filtered warning logs for opencode, then clear remaining codex warning.
	reqClearOC := httptest.NewRequest(http.MethodDelete, "/api/v1/logs?level=warn&provider=opencode", nil)
	recClearOC := httptest.NewRecorder()
	handler.ServeHTTP(recClearOC, reqClearOC)
	if recClearOC.Code != http.StatusOK {
		t.Fatalf("expected 200 clear opencode warns, got %d body=%s", recClearOC.Code, recClearOC.Body.String())
	}
	var clearOCResp struct {
		Deleted   int            `json:"deleted"`
		LogCounts map[string]int `json:"log_counts"`
	}
	if err := json.Unmarshal(recClearOC.Body.Bytes(), &clearOCResp); err != nil {
		t.Fatal(err)
	}
	if clearOCResp.Deleted != 1 || clearOCResp.LogCounts["issues_total"] != 1 {
		t.Fatalf("unexpected filtered clear response: %+v", clearOCResp)
	}

	reqClearAll := httptest.NewRequest(http.MethodDelete, "/api/v1/logs", nil)
	recClearAll := httptest.NewRecorder()
	handler.ServeHTTP(recClearAll, reqClearAll)
	if recClearAll.Code != http.StatusOK {
		t.Fatalf("expected 200 clear all issues, got %d body=%s", recClearAll.Code, recClearAll.Body.String())
	}

	// Only the info log remains.
	reqVerify := httptest.NewRequest(http.MethodGet, "/api/v1/logs?level=all", nil)
	recVerify := httptest.NewRecorder()
	handler.ServeHTTP(recVerify, reqVerify)
	var verifyResp struct {
		Logs      []store.ActivityLog `json:"logs"`
		LogCounts map[string]int      `json:"log_counts"`
	}
	if err := json.Unmarshal(recVerify.Body.Bytes(), &verifyResp); err != nil {
		t.Fatal(err)
	}
	if len(verifyResp.Logs) != 1 || verifyResp.Logs[0].Level != "info" || verifyResp.LogCounts["issues_total"] != 0 {
		t.Fatalf("expected only info log remaining, got %+v", verifyResp)
	}
}

func TestRatiosEndpointsForecastsAndScopedExternalDrift(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "api-ratios.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	now := time.Now().UTC()
	if err := SeedDemoData(s, cfg, now); err != nil {
		t.Fatal(err)
	}

	// Insert an ancient 120-day-old external drift spike that must NOT inflate 7d ROI or card badges.
	if err := s.InsertExternalUsage(store.ExternalUsageEvent{
		TS:          now.AddDate(0, 0, -120),
		Provider:    "opencode",
		BucketGroup: "opencode-go",
		WindowType:  "weekly",
		DeltaPct:    500.0,
		Note:        "ancient external drift",
	}); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(cfg, s, nil, alerts.NewEngine(s, func() *config.Config { return cfg }, nil), metrics.NewExporter(), t.TempDir())
	handler := srv.Handler()

	// 1. Dashboard returns ratios, monthly_planner, and range-scoped external drift.
	reqDash := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard?range=7d", nil)
	recDash := httptest.NewRecorder()
	handler.ServeHTTP(recDash, reqDash)
	if recDash.Code != http.StatusOK {
		t.Fatalf("expected 200 dashboard, got %d body=%s", recDash.Code, recDash.Body.String())
	}
	var dash struct {
		Buckets []DashboardBucketView `json:"buckets"`
		ROI     []struct {
			Provider          string  `json:"provider"`
			ExternalWeeklyPct float64 `json:"external_weekly_pct"`
		} `json:"roi"`
	}
	if err := json.Unmarshal(recDash.Body.Bytes(), &dash); err != nil {
		t.Fatal(err)
	}
	foundOC := false
	for _, b := range dash.Buckets {
		if b.Provider == "opencode" {
			foundOC = true
			if b.ExternalWeeklyPct > 1.0 {
				t.Fatalf("ancient 120d external drift leaked into active window badge: %.1f", b.ExternalWeeklyPct)
			}
			if b.Ratios.FiveHToWeekly == nil || b.Ratios.WeeklyToMonthly == nil || b.Ratios.FiveHToMonthly == nil {
				t.Fatalf("expected complete opencode ratio profile on dashboard, got %+v", b.Ratios)
			}
			if b.MonthlyPlanner == nil || b.MonthlyPlanner.Exact5hBlocksMid <= 0 {
				t.Fatalf("expected opencode monthly_planner with chained 5h blocks, got %+v", b.MonthlyPlanner)
			}
		}
	}
	if !foundOC {
		t.Fatal("expected opencode bucket in dashboard")
	}
	for _, r := range dash.ROI {
		if r.Provider == "opencode" && r.ExternalWeeklyPct > 1.0 {
			t.Fatalf("ancient 120d external drift leaked into 7d ROI: %.1f", r.ExternalWeeklyPct)
		}
	}

	// 2. Static charts returns server-side forecasts and previous_cycle_weekly ghost points.
	reqSC := httptest.NewRequest(http.MethodGet, "/api/v1/static-charts", nil)
	recSC := httptest.NewRecorder()
	handler.ServeHTTP(recSC, reqSC)
	if recSC.Code != http.StatusOK {
		t.Fatalf("expected 200 static-charts, got %d", recSC.Code)
	}
	var sc struct {
		Forecasts           []map[string]any `json:"forecasts"`
		PreviousCycleWeekly []map[string]any `json:"previous_cycle_weekly"`
	}
	if err := json.Unmarshal(recSC.Body.Bytes(), &sc); err != nil {
		t.Fatal(err)
	}
	if len(sc.Forecasts) < 6 {
		t.Fatalf("expected forecasts across buckets & windows, got %d", len(sc.Forecasts))
	}
	if len(sc.PreviousCycleWeekly) == 0 {
		t.Fatal("expected previous_cycle_weekly ghost series populated from 14d demo snapshots")
	}

	// 3. GET /api/v1/ratios and DELETE /api/v1/ratios/codex/codex.
	reqRatios := httptest.NewRequest(http.MethodGet, "/api/v1/ratios", nil)
	recRatios := httptest.NewRecorder()
	handler.ServeHTTP(recRatios, reqRatios)
	if recRatios.Code != http.StatusOK {
		t.Fatalf("expected 200 ratios, got %d body=%s", recRatios.Code, recRatios.Body.String())
	}
	var ratiosResp struct {
		Buckets []struct {
			Provider      string `json:"provider"`
			BucketGroup   string `json:"bucket_group"`
			FiveHToWeekly *struct {
				SamplesSeen int    `json:"samples_seen"`
				Source      string `json:"source"`
			} `json:"five_h_to_weekly"`
		} `json:"buckets"`
	}
	if err := json.Unmarshal(recRatios.Body.Bytes(), &ratiosResp); err != nil {
		t.Fatal(err)
	}
	codexSamplesBefore := 0
	for _, b := range ratiosResp.Buckets {
		if b.Provider == "codex" && b.BucketGroup == "codex" && b.FiveHToWeekly != nil {
			codexSamplesBefore = b.FiveHToWeekly.SamplesSeen
		}
	}
	if codexSamplesBefore == 0 {
		t.Fatalf("expected seeded codex ratio samples before reset, got %+v", ratiosResp.Buckets)
	}

	reqReset := httptest.NewRequest(http.MethodDelete, "/api/v1/ratios/codex/codex", nil)
	recReset := httptest.NewRecorder()
	handler.ServeHTTP(recReset, reqReset)
	if recReset.Code != http.StatusOK {
		t.Fatalf("expected 200 reset ratios, got %d body=%s", recReset.Code, recReset.Body.String())
	}
	var afterReset struct {
		Buckets []struct {
			Provider      string `json:"provider"`
			BucketGroup   string `json:"bucket_group"`
			FiveHToWeekly *struct {
				SamplesSeen int    `json:"samples_seen"`
				Source      string `json:"source"`
			} `json:"five_h_to_weekly"`
		} `json:"buckets"`
	}
	if err := json.Unmarshal(recReset.Body.Bytes(), &afterReset); err != nil {
		t.Fatal(err)
	}
	for _, b := range afterReset.Buckets {
		if b.Provider == "codex" && b.BucketGroup == "codex" && b.FiveHToWeekly != nil {
			if b.FiveHToWeekly.SamplesSeen != 0 || b.FiveHToWeekly.Source != "prior" {
				t.Fatalf("expected codex ratio reset to prior with 0 samples, got %+v", b.FiveHToWeekly)
			}
		}
	}

	// 4. Ingest remote agent CLI versions, verify per-host health & GET /api/v1/history/periods + utilization score.
	verPayload := `{"events":[],"snapshots":[],"cli_versions":[{"provider":"codex","host_id":"t420","host_role":"agent","cli_binary":"codex","installed_version":"0.41.0"}]}`
	reqVer := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/events", bytes.NewBufferString(verPayload))
	recVer := httptest.NewRecorder()
	handler.ServeHTTP(recVer, reqVer)
	if recVer.Code != http.StatusAccepted {
		t.Fatalf("expected 202 ingest cli_versions, got %d body=%s", recVer.Code, recVer.Body.String())
	}

	reqDash3 := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard?range=30d", nil)
	recDash3 := httptest.NewRecorder()
	handler.ServeHTTP(recDash3, reqDash3)
	var dash3 struct {
		Health []struct {
			Provider      string               `json:"provider"`
			HostVersions  []HostCLIVersionView `json:"host_versions"`
			OutdatedHosts []string             `json:"outdated_hosts"`
		} `json:"health"`
		Utilization struct {
			OverallScorePct float64 `json:"overall_score_pct"`
			Grade           string  `json:"grade"`
		} `json:"utilization"`
	}
	if err := json.Unmarshal(recDash3.Body.Bytes(), &dash3); err != nil {
		t.Fatal(err)
	}
	if dash3.Utilization.OverallScorePct <= 0 || dash3.Utilization.Grade == "" {
		t.Fatalf("expected non-zero utilization score in demo dashboard, got %+v", dash3.Utilization)
	}
	foundT420 := false
	for _, h := range dash3.Health {
		if h.Provider == "codex" {
			for _, hv := range h.HostVersions {
				if hv.HostID == "t420" && hv.UpdateAvailable {
					foundT420 = true
				}
			}
		}
	}
	if !foundT420 {
		t.Fatalf("expected outdated remote host t420 in codex health.host_versions, got %+v", dash3.Health)
	}

	reqHist := httptest.NewRequest(http.MethodGet, "/api/v1/history/periods?provider=opencode", nil)
	recHist := httptest.NewRecorder()
	handler.ServeHTTP(recHist, reqHist)
	if recHist.Code != http.StatusOK {
		t.Fatalf("expected 200 history/periods, got %d body=%s", recHist.Code, recHist.Body.String())
	}
	var histResp struct {
		Buckets []struct {
			Provider      string           `json:"provider"`
			WeeklyCycles  []map[string]any `json:"weekly_cycles"`
			MonthlyCycles []map[string]any `json:"monthly_cycles"`
		} `json:"buckets"`
		Utilization map[string]any `json:"utilization"`
	}
	if err := json.Unmarshal(recHist.Body.Bytes(), &histResp); err != nil {
		t.Fatal(err)
	}
	if len(histResp.Buckets) != 1 || len(histResp.Buckets[0].WeeklyCycles) < 5 || len(histResp.Buckets[0].MonthlyCycles) < 3 {
		t.Fatalf("expected seeded opencode weekly & monthly period history, got %+v", histResp.Buckets)
	}
}

type fakeVersionRunner struct {
	stdout string
}

func (f fakeVersionRunner) Run(_ context.Context, _ string, _ ...string) ([]byte, []byte, error) {
	return []byte(f.stdout), nil, nil
}

func (f fakeVersionRunner) RunInteractive(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, []byte, error) {
	return []byte(f.stdout), nil, nil
}

func TestProviderProvenanceAndCheckVersionEndpoint(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "api-ver.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	now := time.Now().UTC()
	if err := SeedDemoData(s, cfg, now); err != nil {
		t.Fatal(err)
	}

	npmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"0.180.0"}`))
	}))
	defer npmSrv.Close()

	srv := NewServer(cfg, s, nil, alerts.NewEngine(s, func() *config.Config { return cfg }, nil), metrics.NewExporter(), t.TempDir())
	srv.versionChecker = &poller.VersionChecker{
		Store:      s,
		Runner:     fakeVersionRunner{stdout: "codex-cli 0.179.0\n"},
		HTTPClient: npmSrv.Client(),
		NPMBaseURL: npmSrv.URL,
		HostID:     cfg.EffectiveHubHostID(),
		HostRole:   "hub",
	}
	handler := srv.Handler()

	// 1. Seeded dashboard exposes provenance fields, upgrade_commands, and version_source_url.
	reqDash := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard?range=7d", nil)
	recDash := httptest.NewRecorder()
	handler.ServeHTTP(recDash, reqDash)
	if recDash.Code != http.StatusOK {
		t.Fatalf("expected 200 dashboard, got %d body=%s", recDash.Code, recDash.Body.String())
	}
	var dash struct {
		Health []ProviderHealthView `json:"health"`
	}
	if err := json.Unmarshal(recDash.Body.Bytes(), &dash); err != nil {
		t.Fatal(err)
	}
	foundCodexBind := false
	for _, h := range dash.Health {
		if h.Provider != "codex" {
			continue
		}
		if h.VersionSourceURL != "https://registry.npmjs.org/@openai/codex/latest" {
			t.Fatalf("unexpected codex version_source_url: %q", h.VersionSourceURL)
		}
		for _, hv := range h.HostVersions {
			if hv.Environment == "docker-bind-mount" {
				foundCodexBind = true
				if hv.BinaryPath == "" || hv.ResolvedPath == "" || len(hv.UpgradeCommands) < 2 {
					t.Fatalf("expected bind-mount provenance and upgrade_commands, got %+v", hv)
				}
			}
		}
	}
	if !foundCodexBind {
		t.Fatalf("expected seeded codex docker-bind-mount provenance in health: %+v", dash.Health)
	}

	// 2. Unknown provider returns 404.
	req404 := httptest.NewRequest(http.MethodPost, "/api/v1/providers/nonexistent/check-version", nil)
	rec404 := httptest.NewRecorder()
	handler.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown provider, got %d", rec404.Code)
	}

	// 3. Provider without CLIBinary returns 400.
	cfg.Providers["nocli"] = config.ProviderConf{Enabled: true, DisplayName: "No CLI"}
	req400 := httptest.NewRequest(http.MethodPost, "/api/v1/providers/nocli/check-version", nil)
	rec400 := httptest.NewRecorder()
	handler.ServeHTTP(rec400, req400)
	if rec400.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for provider without CLIBinary, got %d body=%s", rec400.Code, rec400.Body.String())
	}

	// 4. Valid provider runs VersionChecker and returns refreshed ProviderHealthView.
	reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/providers/codex/check-version", nil)
	recOK := httptest.NewRecorder()
	handler.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 check-version for codex, got %d body=%s", recOK.Code, recOK.Body.String())
	}
	var verResp struct {
		Health ProviderHealthView `json:"health"`
	}
	if err := json.Unmarshal(recOK.Body.Bytes(), &verResp); err != nil {
		t.Fatal(err)
	}
	if verResp.Health.Provider != "codex" || verResp.Health.InstalledCLIVersion != "0.179.0" || verResp.Health.LatestCLIVersion != "0.180.0" || !verResp.Health.UpdateAvailable {
		t.Fatalf("unexpected check-version health response: %+v", verResp.Health)
	}
}

func TestProbabilisticAnalyticsEndpoints(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "api-prob.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	sidecarPayload := `{"schema_version":1,"engine":"polars+numpy+scipy","computed_at":"2026-12-29T12:00:00Z","compute_ms":88.5,"timezone":"UTC","lookback_days":90,"simulations":2000,"events_analyzed":100,"snapshots_analyzed":20,"burn_profiles":{},"forecasts":[{"provider":"codex","display_name":"Codex","bucket_group":"codex","window":"weekly","hit_100_probability":64.2}]}`
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/refresh" && r.Method == http.MethodPost {
			_, _ = w.Write([]byte(sidecarPayload))
			return
		}
		if r.URL.Path == "/insights" && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(sidecarPayload))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer sidecar.Close()

	cfg := config.DefaultConfig()
	cfg.AnalyticsURL = sidecar.URL
	srv := NewServer(cfg, s, nil, alerts.NewEngine(s, func() *config.Config { return cfg }, nil), metrics.NewExporter(), t.TempDir())
	handler := srv.Handler()

	// 1. GET fetches from sidecar when cache is empty and persists into derived_insights.
	reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/analytics/probabilistic", nil)
	recGet := httptest.NewRecorder()
	handler.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("expected 200 probabilistic GET, got %d body=%s", recGet.Code, recGet.Body.String())
	}
	var resp ProbabilisticAnalyticsResponse
	if err := json.Unmarshal(recGet.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Available || !resp.SidecarConfigured || resp.Engine != "polars+numpy+scipy" || len(resp.Data) == 0 {
		t.Fatalf("unexpected probabilistic GET response: %+v", resp)
	}

	// 2. POST /refresh triggers sidecar recompute and updates stored insight.
	reqRef := httptest.NewRequest(http.MethodPost, "/api/v1/analytics/refresh", nil)
	recRef := httptest.NewRecorder()
	handler.ServeHTTP(recRef, reqRef)
	if recRef.Code != http.StatusOK {
		t.Fatalf("expected 200 probabilistic refresh, got %d body=%s", recRef.Code, recRef.Body.String())
	}
	ins, err := s.GetDerivedInsight(probabilisticInsightKey)
	if err != nil || ins == nil || ins.Engine != "polars+numpy+scipy" {
		t.Fatalf("expected derived_insights persisted, got %+v err=%v", ins, err)
	}
}

func TestSpecialResetsEndpointsAndReclassification(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "api-sr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	now := time.Now().UTC()
	if err := SeedDemoData(s, cfg, now); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(cfg, s, nil, alerts.NewEngine(s, func() *config.Config { return cfg }, nil), metrics.NewExporter(), t.TempDir())
	handler := srv.Handler()

	// 1. GET /api/v1/resets/special returns seeded goodwill, user_credit, and early_unscheduled resets.
	reqList := httptest.NewRequest(http.MethodGet, "/api/v1/resets/special", nil)
	recList := httptest.NewRecorder()
	handler.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 resets/special, got %d body=%s", recList.Code, recList.Body.String())
	}
	var listResp struct {
		Resets  []store.SpecialResetEvent `json:"resets"`
		Summary struct {
			TotalCount            int     `json:"total_count"`
			GoodwillCount         int     `json:"goodwill_count"`
			UserCreditCount       int     `json:"user_credit_count"`
			EarlyUnscheduledCount int     `json:"early_unscheduled_count"`
			TotalFreedPct         float64 `json:"total_freed_pct"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Summary.TotalCount != 3 || listResp.Summary.GoodwillCount != 1 || listResp.Summary.UserCreditCount != 1 || listResp.Summary.EarlyUnscheduledCount != 1 {
		t.Fatalf("unexpected special resets summary: %+v", listResp.Summary)
	}

	// Find the early_unscheduled reset to reclassify as goodwill.
	var targetID int64
	for _, r := range listResp.Resets {
		if r.ResetKind == "early_unscheduled" {
			targetID = r.ID
		}
	}
	if targetID == 0 {
		t.Fatalf("expected seeded early_unscheduled reset, got %+v", listResp.Resets)
	}

	// 2. Invalid kind returns 400.
	reqBad := httptest.NewRequest(http.MethodPatch, "/api/v1/resets/special/"+itoaSimple(int(targetID)), bytes.NewBufferString(`{"reset_kind":"scheduled"}`))
	recBad := httptest.NewRecorder()
	handler.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid reset_kind, got %d", recBad.Code)
	}

	// 3. Valid PATCH reclassifies and marks confidence=manual.
	reqPatch := httptest.NewRequest(http.MethodPatch, "/api/v1/resets/special/"+itoaSimple(int(targetID)), bytes.NewBufferString(`{"reset_kind":"goodwill","note":"confirmed holiday promo"}`))
	recPatch := httptest.NewRecorder()
	handler.ServeHTTP(recPatch, reqPatch)
	if recPatch.Code != http.StatusOK {
		t.Fatalf("expected 200 PATCH special reset, got %d body=%s", recPatch.Code, recPatch.Body.String())
	}
	var patchResp struct {
		Reset   store.SpecialResetEvent `json:"reset"`
		Summary struct {
			GoodwillCount         int `json:"goodwill_count"`
			EarlyUnscheduledCount int `json:"early_unscheduled_count"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(recPatch.Body.Bytes(), &patchResp); err != nil {
		t.Fatal(err)
	}
	if patchResp.Reset.ResetKind != "goodwill" || patchResp.Reset.Confidence != "manual" || patchResp.Summary.GoodwillCount != 2 || patchResp.Summary.EarlyUnscheduledCount != 0 {
		t.Fatalf("unexpected PATCH response: %+v", patchResp)
	}
}

type captureNotifier struct {
	titles []string
	bodies []string
}

func (c *captureNotifier) Send(_ context.Context, title, body string) error {
	c.titles = append(c.titles, title)
	c.bodies = append(c.bodies, body)
	return nil
}

func TestSettingsPersistenceAndDetailedMorningBriefSend(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "persist.db")
	s, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	cfg.Telegram.BotToken = "secret-bot-token"
	cfg.Telegram.ChatID = "55555"
	cfg.Telegram.Enabled = true
	if err := SeedDemoData(s, cfg, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	capNotif := &captureNotifier{}
	var srv *Server
	eng := alerts.NewEngine(s, func() *config.Config {
		if srv != nil {
			return srv.GetConfig()
		}
		return cfg
	}, capNotif)
	srv = NewServer(cfg, s, nil, eng, metrics.NewExporter(), t.TempDir())
	handler := srv.Handler()

	// 1. PUT /api/v1/settings persists detailed layout and quiet_hours to SQLite.
	reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	recGet := httptest.NewRecorder()
	handler.ServeHTTP(recGet, reqGet)
	var rs config.RuntimeSettings
	if err := json.Unmarshal(recGet.Body.Bytes(), &rs); err != nil {
		t.Fatal(err)
	}
	rs.QuietHours = config.HoursWindow{StartHour: 23, EndHour: 8}
	rs.Alerts.MorningBrief.Format = "detailed"
	rs.Alerts.MorningBrief.Silent = false

	bodyBytes, _ := json.Marshal(rs)
	reqPut := httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader(bodyBytes))
	recPut := httptest.NewRecorder()
	handler.ServeHTTP(recPut, reqPut)
	if recPut.Code != http.StatusOK {
		t.Fatalf("expected 200 PUT settings, got %d body=%s", recPut.Code, recPut.Body.String())
	}

	// Invalid PUT must reject with 400 and leave persisted/in-memory detailed format intact.
	reqBad := httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewBufferString(`{"alerts":{"morning_brief":{"format":"invalid"}}}`))
	recBad := httptest.NewRecorder()
	handler.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid PUT settings, got %d", recBad.Code)
	}
	if srv.GetConfig().Alerts.MorningBrief.Format != "detailed" {
		t.Fatalf("invalid PUT mutated in-memory format: %q", srv.GetConfig().Alerts.MorningBrief.Format)
	}

	// 2. Sending morning brief with empty body uses persisted detailed format (includes progress bars).
	reqSend := httptest.NewRequest(http.MethodPost, "/api/v1/alerts/morning-brief", nil)
	recSend := httptest.NewRecorder()
	handler.ServeHTTP(recSend, reqSend)
	if recSend.Code != http.StatusOK {
		t.Fatalf("expected 200 morning-brief send, got %d body=%s", recSend.Code, recSend.Body.String())
	}
	if len(capNotif.bodies) != 1 || !strings.Contains(capNotif.bodies[0], "█") {
		t.Fatalf("expected progress bars in detailed morning brief, got: %+v", capNotif.bodies)
	}

	// 3. Explicit override body in POST /api/v1/alerts/morning-brief is respected immediately.
	reqOverride := httptest.NewRequest(http.MethodPost, "/api/v1/alerts/morning-brief", bytes.NewBufferString(`{"format":"compact"}`))
	recOverride := httptest.NewRecorder()
	handler.ServeHTTP(recOverride, reqOverride)
	if recOverride.Code != http.StatusOK {
		t.Fatalf("expected 200 morning-brief override send, got %d body=%s", recOverride.Code, recOverride.Body.String())
	}
	if len(capNotif.bodies) != 2 || strings.Contains(capNotif.bodies[1], "█") {
		t.Fatalf("expected compact override without bars, got: %q", capNotif.bodies[1])
	}

	// 4. Simulate full hub restart from SQLite and verify detailed layout & quiet hours persist.
	restarted := config.DefaultConfig()
	restarted.Telegram.BotToken = "secret-bot-token"
	raw, found, err := s.LoadSettingRaw("runtime_settings")
	if err != nil || !found {
		t.Fatalf("expected runtime_settings in SQLite, found=%v err=%v", found, err)
	}
	if err := restarted.ApplyRuntimeSettingsJSON(raw, true); err != nil {
		t.Fatalf("startup restore failed: %v", err)
	}
	if restarted.Alerts.MorningBrief.Format != "detailed" || restarted.Alerts.MorningBrief.Silent {
		t.Fatalf("expected detailed non-silent morning_brief persisted across restart, got %+v", restarted.Alerts.MorningBrief)
	}
	if restarted.QuietHours.StartHour != 23 || restarted.QuietHours.EndHour != 8 {
		t.Fatalf("expected quiet_hours 23-8 persisted across restart, got %+v", restarted.QuietHours)
	}
	if restarted.Telegram.BotToken != "secret-bot-token" {
		t.Fatal("expected BotToken preserved across restart")
	}
}
