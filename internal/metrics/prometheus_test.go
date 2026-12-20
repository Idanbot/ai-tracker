package metrics

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func TestExporterEmitsLowCardinalityMetrics(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "prom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Now().UTC()
	_, _ = s.InsertUsageEvent(store.UsageEvent{
		Provider:     "codex",
		EventID:      "evt-secret-1",
		TS:           now,
		ClientApp:    "codex-cli",
		HostID:       "devbox",
		SessionID:    "session-must-not-appear-in-labels",
		Model:        "gpt-6.3-astra",
		Effort:       "high",
		InputTokens:  50000,
		OutputTokens: 10000,
		DurationMS:   60000,
	})
	reset5 := now.Add(4 * time.Hour)
	_, _ = s.InsertQuotaSnapshot(store.QuotaSnapshot{
		TS:          now,
		Provider:    "codex",
		BucketGroup: "codex",
		Source:      "official_poll",
		Has5hWindow: true,
		Used5hPct:   30,
		Reset5hAt:   &reset5,
	})

	exp := NewExporter()
	cfg := config.DefaultConfig()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	exp.Handler(s, func() *config.Config { return cfg }).ServeHTTP(rec, req)

	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(body, "ai_tracker_tokens_total") || !strings.Contains(body, "ai_tracker_quota_used_percent") {
		t.Fatalf("missing expected metrics in body:\n%s", body)
	}
	if strings.Contains(body, "session-must-not-appear-in-labels") {
		t.Fatal("high-cardinality session_id leaked into Prometheus labels")
	}
	for _, metric := range []string{
		"ai_tracker_subscription_total_spent_usd",
		"ai_tracker_subscription_monthly_run_rate_usd",
		"ai_tracker_subscription_months_paid",
	} {
		if !strings.Contains(body, metric) {
			t.Fatalf("expected new metric %s in /metrics output", metric)
		}
	}
}

func TestGrafanaDashboardsValidAndReferenceKnownMetrics(t *testing.T) {
	exp := NewExporter()
	mfs, err := exp.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	// Trigger a refresh on an empty temp DB so every registered gauge family appears in mfs.
	s, err := store.Open(filepath.Join(t.TempDir(), "g.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := config.DefaultConfig()
	now := time.Now().UTC()
	_, _ = s.InsertUsageEvent(store.UsageEvent{
		Provider: "codex", EventID: "e1", TS: now, ClientApp: "codex-cli", HostID: "h1",
		SessionID: "s1", Model: "m1", Effort: "low", InputTokens: 10, CachedInputTokens: 10, OutputTokens: 5,
	})
	reset5 := now.Add(4 * time.Hour)
	resetW := now.Add(72 * time.Hour)
	_, _ = s.InsertQuotaSnapshot(store.QuotaSnapshot{
		TS: now, Provider: "codex", BucketGroup: "codex", Source: "official_poll",
		Has5hWindow: true, Used5hPct: 10, Reset5hAt: &reset5,
		HasWeeklyWindow: true, UsedWeeklyPct: 20, ResetWeeklyAt: &resetW,
	})
	_ = s.InsertExternalUsage(store.ExternalUsageEvent{
		TS: now, Provider: "codex", BucketGroup: "codex", WindowType: "weekly", DeltaPct: 5,
	})
	_ = s.UpsertProviderHealth(store.ProviderHealth{
		Provider: "codex", AuthOK: true, LastSuccessAt: &now,
	})
	_ = s.UpsertProviderAccountSummary(store.ProviderAccountSummary{Provider: "codex", LifetimeTokens: 100, CurrentStreakDays: 2})
	exp.Refresh(s, cfg, now)
	mfs, err = exp.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, mf := range mfs {
		known[mf.GetName()] = true
	}

	dashDir := filepath.Join("..", "..", "deploy", "grafana", "dashboards")
	entries, err := os.ReadDir(dashDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 4 {
		t.Fatalf("expected at least 4 Grafana dashboards, got %d", len(entries))
	}
	uids := map[string]string{}
	metricRe := regexp.MustCompile(`ai_tracker_[a-z0-9_]+`)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dashDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			UID    string `json:"uid"`
			Title  string `json:"title"`
			Panels []struct {
				Targets []struct {
					Expr string `json:"expr"`
				} `json:"targets"`
			} `json:"panels"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s invalid JSON: %v", entry.Name(), err)
		}
		if doc.UID == "" || doc.Title == "" {
			t.Fatalf("%s missing uid or title", entry.Name())
		}
		if prev, dup := uids[doc.UID]; dup {
			t.Fatalf("duplicate dashboard uid %q in %s and %s", doc.UID, prev, entry.Name())
		}
		uids[doc.UID] = entry.Name()
		for _, p := range doc.Panels {
			for _, tgt := range p.Targets {
				for _, m := range metricRe.FindAllString(tgt.Expr, -1) {
					if !known[m] {
						t.Errorf("dashboard %s references unknown metric %q in expr %q", entry.Name(), m, tgt.Expr)
					}
				}
			}
		}
	}
}
