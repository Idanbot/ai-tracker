package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

const probabilisticInsightKey = "probabilistic_analytics_v1"

// ProbabilisticAnalyticsResponse wraps the Polars + NumPy derived_insights payload for the UI.
type ProbabilisticAnalyticsResponse struct {
	Available         bool            `json:"available"`
	Stale             bool            `json:"stale"`
	SidecarConfigured bool            `json:"sidecar_configured"`
	Engine            string          `json:"engine,omitempty"`
	ComputedAt        *time.Time      `json:"computed_at,omitempty"`
	Data              json.RawMessage `json:"data,omitempty"`
	Error             string          `json:"error,omitempty"`
}

func (s *Server) handleGetProbabilisticAnalytics(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetConfig()
	sidecarURL := strings.TrimRight(strings.TrimSpace(cfg.AnalyticsURL), "/")
	now := time.Now().UTC()

	ins, err := s.store.GetDerivedInsight(probabilisticInsightKey)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	// If nothing cached yet and sidecar is configured, fetch live from sidecar once.
	if ins == nil && sidecarURL != "" {
		if fetched, ferr := fetchSidecarInsights(r.Context(), sidecarURL+"/insights", 8*time.Second); ferr == nil && len(fetched) > 0 {
			rec := store.DerivedInsight{
				Key:           probabilisticInsightKey,
				SchemaVersion: 1,
				ComputedAt:    now,
				Engine:        extractEngineName(fetched),
				PayloadJSON:   string(fetched),
			}
			_ = s.store.UpsertDerivedInsight(rec)
			ins = &rec
		}
	}

	if ins == nil || strings.TrimSpace(ins.PayloadJSON) == "" {
		writeJSON(w, http.StatusOK, ProbabilisticAnalyticsResponse{
			Available:         false,
			Stale:             true,
			SidecarConfigured: sidecarURL != "",
		})
		return
	}

	ts := ins.ComputedAt
	stale := now.Sub(ts) > 2*time.Hour
	writeJSON(w, http.StatusOK, ProbabilisticAnalyticsResponse{
		Available:         true,
		Stale:             stale,
		SidecarConfigured: sidecarURL != "",
		Engine:            ins.Engine,
		ComputedAt:        &ts,
		Data:              json.RawMessage(ins.PayloadJSON),
	})
}

func (s *Server) handleRefreshProbabilisticAnalytics(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetConfig()
	sidecarURL := strings.TrimRight(strings.TrimSpace(cfg.AnalyticsURL), "/")
	now := time.Now().UTC()

	if sidecarURL == "" {
		// Return cached insight if present with clear status when no sidecar is configured.
		if ins, err := s.store.GetDerivedInsight(probabilisticInsightKey); err == nil && ins != nil {
			ts := ins.ComputedAt
			writeJSON(w, http.StatusOK, ProbabilisticAnalyticsResponse{
				Available:         true,
				Stale:             now.Sub(ts) > 2*time.Hour,
				SidecarConfigured: false,
				Engine:            ins.Engine,
				ComputedAt:        &ts,
				Data:              json.RawMessage(ins.PayloadJSON),
				Error:             "ANALYTICS_URL not set; showing cached Polars snapshot",
			})
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "analytics sidecar not configured (set ANALYTICS_URL or run: uv run --project analytics ai-tracker-analytics run --db <db> --write-db)",
		})
		return
	}

	raw, err := triggerSidecarRefresh(r.Context(), sidecarURL+"/refresh", 25*time.Second)
	if err != nil {
		_ = s.store.InsertActivityLog(store.ActivityLog{
			TS:       now,
			Level:    "warn",
			Provider: "system",
			Source:   "analytics",
			Summary:  "Polars analytics refresh failed",
			Details:  err.Error(),
		})
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	rec := store.DerivedInsight{
		Key:           probabilisticInsightKey,
		SchemaVersion: 1,
		ComputedAt:    now,
		Engine:        extractEngineName(raw),
		PayloadJSON:   string(raw),
	}
	_ = s.store.UpsertDerivedInsight(rec)
	_ = s.store.InsertActivityLog(store.ActivityLog{
		TS:       now,
		Level:    "info",
		Provider: "system",
		Source:   "analytics",
		Summary:  "Recomputed Polars 7x24 burn profile & Monte Carlo forecasts",
		Details:  "engine=" + rec.Engine,
	})

	writeJSON(w, http.StatusOK, ProbabilisticAnalyticsResponse{
		Available:         true,
		Stale:             false,
		SidecarConfigured: true,
		Engine:            rec.Engine,
		ComputedAt:        &now,
		Data:              json.RawMessage(raw),
	})
}

func fetchSidecarInsights(ctx context.Context, url string, timeout time.Duration) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("analytics sidecar %s returned HTTP %d: %s", url, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if !json.Valid(body) {
		return nil, fmt.Errorf("analytics sidecar returned invalid JSON")
	}
	return body, nil
}

func triggerSidecarRefresh(ctx context.Context, url string, timeout time.Duration) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("analytics sidecar refresh returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if !json.Valid(body) {
		return nil, fmt.Errorf("analytics sidecar refresh returned invalid JSON")
	}
	return body, nil
}

func extractEngineName(raw []byte) string {
	var meta struct {
		Engine string `json:"engine"`
	}
	if err := json.Unmarshal(raw, &meta); err == nil && strings.TrimSpace(meta.Engine) != "" {
		return strings.TrimSpace(meta.Engine)
	}
	return "polars+numpy+scipy"
}
