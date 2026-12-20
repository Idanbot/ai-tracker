package poller

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

const defaultOpenCodeUsageURL = "https://opencode.ai/zen/go/v1/usage"

// OpenCodePoller queries the official OpenCode Go Usage API when OPENCODE_GO_API_KEY is configured,
// and falls back to passive rolling-window estimation (without scraping opencode.ai/console) otherwise.
type OpenCodePoller struct {
	Store      *store.Store
	GetConfig  func() config.ProviderConf
	APIKey     func() string
	UsageURL   string
	HTTPClient *http.Client
	Clock      Clock
}

func (p *OpenCodePoller) Provider() string { return "opencode" }

func (p *OpenCodePoller) Poll(ctx context.Context) ([]store.QuotaSnapshot, error) {
	now := time.Now().UTC()
	if p.Clock != nil {
		now = p.Clock.Now().UTC()
	}

	if p.APIKey != nil {
		if key := strings.TrimSpace(p.APIKey()); key != "" {
			return p.pollOfficialAPI(ctx, key, now)
		}
	}
	return p.pollPassive(now)
}

func (p *OpenCodePoller) pollOfficialAPI(ctx context.Context, apiKey string, now time.Time) ([]store.QuotaSnapshot, error) {
	endpoint := strings.TrimSpace(p.UsageURL)
	if endpoint == "" {
		endpoint = defaultOpenCodeUsageURL
	}
	client := p.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request opencode usage api: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: opencode usage api returned HTTP %d", ErrAuthRequired, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("opencode usage api returned HTTP %d", resp.StatusCode)
	}

	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("%w: invalid opencode usage JSON: %v", ErrSchemaDrift, err)
	}
	return ParseOpenCodeUsageJSON(raw, now)
}

// ParseOpenCodeUsageJSON parses the response from GET https://opencode.ai/zen/go/v1/usage.
func ParseOpenCodeUsageJSON(raw []byte, now time.Time) ([]store.QuotaSnapshot, error) {
	type usageWindow struct {
		Status   string   `json:"status"`
		Percent  *float64 `json:"percent"`
		ResetsAt string   `json:"resetsAt"`
	}
	var payload struct {
		Usage *struct {
			Rolling *usageWindow `json:"rolling"`
			Weekly  *usageWindow `json:"weekly"`
			Monthly *usageWindow `json:"monthly"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode opencode usage JSON: %v", ErrSchemaDrift, err)
	}
	if payload.Usage == nil {
		return nil, fmt.Errorf("%w: missing 'usage' object in opencode usage response", ErrSchemaDrift)
	}

	snap := store.QuotaSnapshot{
		TS:               now,
		Provider:         "opencode",
		BucketGroup:      "opencode-go",
		PlanType:         "go",
		Source:           "official_poll",
		Window5hMins:     300,
		WindowWeeklyMins: 10080,
		RawJSON:          string(raw),
	}
	if r := payload.Usage.Rolling; r != nil {
		snap.Has5hWindow = true
		if r.Percent != nil {
			snap.Used5hPct = clampPct0100(*r.Percent)
		}
		snap.Reset5hAt = parseOptionalRFC3339(r.ResetsAt)
	}
	if w := payload.Usage.Weekly; w != nil {
		snap.HasWeeklyWindow = true
		if w.Percent != nil {
			snap.UsedWeeklyPct = clampPct0100(*w.Percent)
		}
		snap.ResetWeeklyAt = parseOptionalRFC3339(w.ResetsAt)
	}
	if m := payload.Usage.Monthly; m != nil {
		snap.HasMonthlyWindow = true
		if m.Percent != nil {
			snap.UsedMonthlyPct = clampPct0100(*m.Percent)
		}
		snap.ResetMonthlyAt = parseOptionalRFC3339(m.ResetsAt)
	}
	return []store.QuotaSnapshot{snap}, nil
}

func (p *OpenCodePoller) pollPassive(now time.Time) ([]store.QuotaSnapshot, error) {
	billingDay := 1
	if p.GetConfig != nil {
		if pc := p.GetConfig(); pc.BillingResetDay >= 1 && pc.BillingResetDay <= 28 {
			billingDay = pc.BillingResetDay
		}
	}

	nextWeekly := NextMondayUTC(now)
	nextMonthly := NextMonthlyResetUTC(now, billingDay)

	var prev *store.QuotaSnapshot
	if p.Store != nil {
		prev, _ = p.Store.LatestQuotaSnapshot("opencode", "opencode-go")
	}

	snap := store.QuotaSnapshot{
		TS:               now,
		Provider:         "opencode",
		BucketGroup:      "opencode-go",
		PlanType:         "go",
		Source:           "passive_estimate",
		Has5hWindow:      true,
		Window5hMins:     300,
		HasWeeklyWindow:  true,
		WindowWeeklyMins: 10080,
		ResetWeeklyAt:    &nextWeekly,
		HasMonthlyWindow: true,
		ResetMonthlyAt:   &nextMonthly,
	}

	if prev != nil {
		snap.Used5hPct = prev.Used5hPct
		snap.Reset5hAt = prev.Reset5hAt
		snap.UsedWeeklyPct = prev.UsedWeeklyPct
		snap.UsedMonthlyPct = prev.UsedMonthlyPct
		if prev.Reset5hAt != nil && !now.Before(*prev.Reset5hAt) {
			snap.Used5hPct = 0
			r := now.Add(5 * time.Hour)
			snap.Reset5hAt = &r
		}
		if prev.ResetWeeklyAt != nil && !now.Before(*prev.ResetWeeklyAt) {
			snap.UsedWeeklyPct = 0
		}
		if prev.ResetMonthlyAt != nil && !now.Before(*prev.ResetMonthlyAt) {
			snap.UsedMonthlyPct = 0
		}
	}

	// Fall back to summing recent tracked event estimates when no calibration anchor has been set.
	if p.Store != nil && (prev == nil || prev.Source == "passive_estimate") {
		if evs, err := p.Store.ListUsageEventsSince("opencode", now.Add(-5*time.Hour)); err == nil && len(evs) > 0 {
			var sum5 float64
			for _, ev := range evs {
				sum5 += ev.Estimated5hPct
			}
			if sum5 > snap.Used5hPct {
				snap.Used5hPct = clampPct0100(sum5)
			}
		}
		weekStart := nextWeekly.Add(-7 * 24 * time.Hour)
		if evs, err := p.Store.ListUsageEventsSince("opencode", weekStart); err == nil && len(evs) > 0 {
			var sumW float64
			for _, ev := range evs {
				sumW += ev.EstimatedWeeklyPct
			}
			if sumW > snap.UsedWeeklyPct {
				snap.UsedWeeklyPct = clampPct0100(sumW)
			}
		}
	}
	return []store.QuotaSnapshot{snap}, nil
}

func parseOptionalRFC3339(raw string) *time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			u := t.UTC()
			return &u
		}
	}
	return nil
}

func clampPct0100(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// NextMondayUTC returns the next Monday at 00:00:00 UTC strictly after now.
func NextMondayUTC(now time.Time) time.Time {
	u := now.UTC()
	daysUntil := (int(time.Monday) - int(u.Weekday()) + 7) % 7
	if daysUntil == 0 {
		daysUntil = 7
	}
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, daysUntil)
}

// NextMonthlyResetUTC returns the next billing day at 00:00:00 UTC strictly after now.
func NextMonthlyResetUTC(now time.Time, billingDay int) time.Time {
	if billingDay < 1 || billingDay > 28 {
		billingDay = 1
	}
	u := now.UTC()
	cand := time.Date(u.Year(), u.Month(), billingDay, 0, 0, 0, 0, time.UTC)
	if !cand.After(u) {
		cand = cand.AddDate(0, 1, 0)
	}
	return cand
}
