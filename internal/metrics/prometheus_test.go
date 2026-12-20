package metrics

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
}
