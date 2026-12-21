package api

import (
	"bytes"
	"compress/gzip"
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
