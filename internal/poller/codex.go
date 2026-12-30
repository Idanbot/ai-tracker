package poller

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

// CodexPoller invokes OpenAI's official `codex app-server` over ephemeral stdio JSON-RPC
// and reads `account/rateLimits/read` — zero scraping, zero LLM calls.
type CodexPoller struct {
	Binary string
	Runner CommandRunner
	Clock  Clock
}

func (p *CodexPoller) Provider() string { return "codex" }

func (p *CodexPoller) Poll(ctx context.Context) ([]store.QuotaSnapshot, error) {
	bin := p.Binary
	if bin == "" {
		bin = "codex"
	}
	runner := p.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	now := time.Now().UTC()
	if p.Clock != nil {
		now = p.Clock.Now().UTC()
	}

	reqPayload := strings.Join([]string{
		`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"ai-tracker-hub","version":"1.0.0"}}}`,
		`{"method":"initialized","params":{}}`,
		`{"id":2,"method":"account/rateLimits/read","params":{}}`,
		"",
	}, "\n")

	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stdout, stderr, err := runner.RunInteractive(pctx, []byte(reqPayload), bin, "app-server")
	if err != nil {
		if isNotFoundErr(err) {
			return nil, fmt.Errorf("%w: %q not found on hub (running in passive mode — install/mount CLI, push via OTLP/agent, or calibrate manually)", ErrCLINotInstalled, bin)
		}
		if looksLikeAuthError(stdout, stderr, err) {
			return nil, fmt.Errorf("%w: %s", ErrAuthRequired, strings.TrimSpace(string(stderr)))
		}
		if len(bytes.TrimSpace(stdout)) == 0 {
			return nil, fmt.Errorf("run %s app-server: %w (%s)", bin, err, strings.TrimSpace(string(stderr)))
		}
	}
	if looksLikeAuthError(stdout, stderr, nil) && !bytes.Contains(stdout, []byte(`"rateLimits`)) {
		return nil, fmt.Errorf("%w: %s", ErrAuthRequired, strings.TrimSpace(string(stdout)))
	}

	return ParseCodexRateLimitsRPC(stdout, now)
}

// PollAccountUsage queries OpenAI's official `codex app-server` `account/usage/read` RPC
// to fetch account-wide lifetime totals and daily token buckets without double-counting local events.
func (p *CodexPoller) PollAccountUsage(ctx context.Context) (*store.ProviderAccountSummary, []store.ProviderDailyTotal, error) {
	bin := p.Binary
	if bin == "" {
		bin = "codex"
	}
	runner := p.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	now := time.Now().UTC()
	if p.Clock != nil {
		now = p.Clock.Now().UTC()
	}

	reqPayload := strings.Join([]string{
		`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"ai-tracker-hub","version":"1.0.0"}}}`,
		`{"method":"initialized","params":{}}`,
		`{"id":2,"method":"account/usage/read","params":{}}`,
		"",
	}, "\n")

	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stdout, stderr, err := runner.RunInteractive(pctx, []byte(reqPayload), bin, "app-server")
	if err != nil && len(bytes.TrimSpace(stdout)) == 0 {
		return nil, nil, fmt.Errorf("run %s app-server account/usage/read: %w (%s)", bin, err, strings.TrimSpace(string(stderr)))
	}
	if looksLikeAuthError(stdout, stderr, nil) && !bytes.Contains(stdout, []byte(`"dailyUsageBuckets"`)) {
		return nil, nil, fmt.Errorf("%w: %s", ErrAuthRequired, strings.TrimSpace(string(stdout)))
	}
	return ParseCodexAccountUsageRPC(stdout, now)
}

// ParseCodexAccountUsageRPC parses the JSON-RPC id=2 result from `account/usage/read`.
func ParseCodexAccountUsageRPC(stdout []byte, now time.Time) (*store.ProviderAccountSummary, []store.ProviderDailyTotal, error) {
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var env struct {
			ID    int `json:"id"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(line, &env); err != nil {
			continue
		}
		if env.ID != 2 {
			continue
		}
		if env.Error != nil {
			if looksLikeAuthError([]byte(env.Error.Message), nil, nil) {
				return nil, nil, fmt.Errorf("%w: %s", ErrAuthRequired, env.Error.Message)
			}
			return nil, nil, fmt.Errorf("codex account/usage/read error %d: %s", env.Error.Code, env.Error.Message)
		}

		var res struct {
			Summary *struct {
				LifetimeTokens        int64 `json:"lifetimeTokens"`
				PeakDailyTokens       int64 `json:"peakDailyTokens"`
				LongestRunningTurnSec int64 `json:"longestRunningTurnSec"`
				CurrentStreakDays     int   `json:"currentStreakDays"`
				LongestStreakDays     int   `json:"longestStreakDays"`
			} `json:"summary"`
			DailyUsageBuckets []struct {
				StartDate string `json:"startDate"`
				Tokens    int64  `json:"tokens"`
			} `json:"dailyUsageBuckets"`
		}
		if err := json.Unmarshal(env.Result, &res); err != nil {
			return nil, nil, fmt.Errorf("%w: invalid codex account/usage/read JSON: %v", ErrSchemaDrift, err)
		}
		if res.Summary == nil {
			return nil, nil, fmt.Errorf("%w: codex account/usage/read missing summary", ErrSchemaDrift)
		}

		sum := &store.ProviderAccountSummary{
			Provider:          "codex",
			LifetimeTokens:    res.Summary.LifetimeTokens,
			PeakDailyTokens:   res.Summary.PeakDailyTokens,
			LongestTurnSec:    res.Summary.LongestRunningTurnSec,
			CurrentStreakDays: res.Summary.CurrentStreakDays,
			LongestStreakDays: res.Summary.LongestStreakDays,
			UpdatedAt:         now,
		}
		var daily []store.ProviderDailyTotal
		for _, b := range res.DailyUsageBuckets {
			d := strings.TrimSpace(b.StartDate)
			if d == "" {
				continue
			}
			daily = append(daily, store.ProviderDailyTotal{
				Provider: "codex",
				Date:     d,
				Tokens:   b.Tokens,
			})
			if b.Tokens > 0 {
				sum.ActiveDays++
				if sum.EarliestDate == "" || d < sum.EarliestDate {
					sum.EarliestDate = d
				}
				if d > sum.LatestDate {
					sum.LatestDate = d
				}
			}
		}
		return sum, daily, nil
	}
	return nil, nil, fmt.Errorf("%w: missing JSON-RPC response id=2 from codex account/usage/read", ErrSchemaDrift)
}

type codexRPCWindow struct {
	UsedPercent        float64 `json:"usedPercent"`
	UsedPercentSnake   float64 `json:"used_percent"`
	ResetsAt           int64   `json:"resetsAt"`
	ResetAtAlt         int64   `json:"resetAt"`
	ResetsAtSnake      int64   `json:"resets_at"`
	WindowDurationMins int     `json:"windowDurationMins"`
	WindowMinutesAlt   int     `json:"window_minutes"`
	WindowType         string  `json:"windowType"`
}

func (w codexRPCWindow) used() float64 {
	if w.UsedPercent != 0 {
		return w.UsedPercent
	}
	return w.UsedPercentSnake
}

func (w codexRPCWindow) resetAt() *time.Time {
	sec := w.ResetsAt
	if sec == 0 {
		sec = w.ResetAtAlt
	}
	if sec == 0 {
		sec = w.ResetsAtSnake
	}
	if sec <= 0 {
		return nil
	}
	t := time.Unix(sec, 0).UTC()
	return &t
}

func (w codexRPCWindow) mins(defaultMins int) int {
	if w.WindowDurationMins > 0 {
		return w.WindowDurationMins
	}
	if w.WindowMinutesAlt > 0 {
		return w.WindowMinutesAlt
	}
	return defaultMins
}

// ParseCodexRateLimitsRPC parses newline-delimited JSON-RPC responses from `codex app-server`.
// Handles both `rateLimitsByLimitId` map and flat `rateLimits` array/object formats.
func ParseCodexRateLimitsRPC(stdout []byte, now time.Time) ([]store.QuotaSnapshot, error) {
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var env struct {
			ID    int `json:"id"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(line, &env); err != nil {
			continue
		}
		if env.ID != 2 {
			continue
		}
		if env.Error != nil {
			if looksLikeAuthError([]byte(env.Error.Message), nil, nil) {
				return nil, fmt.Errorf("%w: %s", ErrAuthRequired, env.Error.Message)
			}
			return nil, fmt.Errorf("codex rpc error %d: %s", env.Error.Code, env.Error.Message)
		}

		var res struct {
			PlanType            string `json:"planType"`
			RateLimitsByLimitID map[string]struct {
				LimitID   string          `json:"limitId"`
				PlanType  string          `json:"planType"`
				Primary   *codexRPCWindow `json:"primary"`
				Secondary *codexRPCWindow `json:"secondary"`
			} `json:"rateLimitsByLimitId"`
			RateLimits            json.RawMessage `json:"rateLimits"`
			RateLimitResetCredits *struct {
				AvailableCount int `json:"availableCount"`
				Credits        []struct {
					Title     string `json:"title"`
					Status    string `json:"status"`
					ExpiresAt int64  `json:"expiresAt"`
				} `json:"credits"`
			} `json:"rateLimitResetCredits"`
		}
		if err := json.Unmarshal(env.Result, &res); err != nil {
			return nil, fmt.Errorf("%w: invalid codex result JSON: %v", ErrSchemaDrift, err)
		}

		creditsCount := 0
		creditsSummary := ""
		if res.RateLimitResetCredits != nil && res.RateLimitResetCredits.AvailableCount > 0 {
			creditsCount = res.RateLimitResetCredits.AvailableCount
			for _, c := range res.RateLimitResetCredits.Credits {
				if c.Status == "" || strings.EqualFold(c.Status, "available") {
					creditsSummary = c.Title
					if c.ExpiresAt > 0 {
						exp := time.Unix(c.ExpiresAt, 0).UTC().Format("2006-01-02")
						if creditsSummary != "" {
							creditsSummary += ", expires " + exp
						} else {
							creditsSummary = "Expires " + exp
						}
					}
					break
				}
			}
		}

		var snaps []store.QuotaSnapshot
		if len(res.RateLimitsByLimitID) > 0 {
			for key, b := range res.RateLimitsByLimitID {
				bucket := b.LimitID
				if bucket == "" {
					bucket = key
				}
				pt := b.PlanType
				if pt == "" {
					pt = res.PlanType
				}
				snap := buildCodexSnapshot(now, bucket, pt, b.Primary, b.Secondary, string(line))
				snap.ResetCreditsCount = creditsCount
				snap.ResetCreditsSummary = creditsSummary
				snaps = append(snaps, snap)
			}
			return snaps, nil
		}

		// Try legacy object { primary, secondary }
		var obj struct {
			LimitID   string          `json:"limitId"`
			PlanType  string          `json:"planType"`
			Primary   *codexRPCWindow `json:"primary"`
			Secondary *codexRPCWindow `json:"secondary"`
		}
		if len(res.RateLimits) > 0 && res.RateLimits[0] == '{' && json.Unmarshal(res.RateLimits, &obj) == nil && (obj.Primary != nil || obj.Secondary != nil) {
			bucket := obj.LimitID
			if bucket == "" {
				bucket = "codex"
			}
			pt := obj.PlanType
			if pt == "" {
				pt = res.PlanType
			}
			snap := buildCodexSnapshot(now, bucket, pt, obj.Primary, obj.Secondary, string(line))
			snap.ResetCreditsCount = creditsCount
			snap.ResetCreditsSummary = creditsSummary
			return []store.QuotaSnapshot{snap}, nil
		}

		// Try array format [{ windowType: "5h"|"weekly", usedPercent, resetAt }]
		var arr []codexRPCWindow
		if len(res.RateLimits) > 0 && res.RateLimits[0] == '[' && json.Unmarshal(res.RateLimits, &arr) == nil && len(arr) > 0 {
			snap := store.QuotaSnapshot{
				TS:                  now,
				Provider:            "codex",
				BucketGroup:         "codex",
				PlanType:            res.PlanType,
				Source:              "official_poll",
				ResetCreditsCount:   creditsCount,
				ResetCreditsSummary: creditsSummary,
				RawJSON:             string(line),
			}
			for _, w := range arr {
				wt := strings.ToLower(w.WindowType)
				mins := w.mins(0)
				if wt == "5h" || (mins >= 60 && mins <= 720) {
					snap.Has5hWindow = true
					snap.Used5hPct = w.used()
					snap.Window5hMins = w.mins(300)
					snap.Reset5hAt = w.resetAt()
				} else if strings.Contains(wt, "week") || mins > 720 {
					snap.HasWeeklyWindow = true
					snap.UsedWeeklyPct = w.used()
					snap.WindowWeeklyMins = w.mins(10080)
					snap.ResetWeeklyAt = w.resetAt()
				}
			}
			return []store.QuotaSnapshot{snap}, nil
		}

		return nil, fmt.Errorf("%w: codex rateLimits payload missing recognized buckets", ErrSchemaDrift)
	}
	return nil, fmt.Errorf("%w: missing JSON-RPC response id=2 from codex app-server", ErrSchemaDrift)
}

func buildCodexSnapshot(now time.Time, bucket, planType string, primary, secondary *codexRPCWindow, raw string) store.QuotaSnapshot {
	snap := store.QuotaSnapshot{
		TS:          now,
		Provider:    "codex",
		BucketGroup: bucket,
		PlanType:    planType,
		Source:      "official_poll",
		RawJSON:     raw,
	}
	// Classify windows strictly by duration so plans without a 5h limit (e.g., $100+ tiers)
	// cleanly leave Has5hWindow=false.
	for _, w := range []*codexRPCWindow{primary, secondary} {
		if w == nil {
			continue
		}
		mins := w.mins(0)
		if mins == 0 && w == primary {
			mins = 300
		} else if mins == 0 && w == secondary {
			mins = 10080
		}
		if mins >= 60 && mins <= 720 {
			snap.Has5hWindow = true
			snap.Used5hPct = w.used()
			snap.Window5hMins = mins
			snap.Reset5hAt = w.resetAt()
		} else if mins > 720 {
			snap.HasWeeklyWindow = true
			snap.UsedWeeklyPct = w.used()
			snap.WindowWeeklyMins = mins
			snap.ResetWeeklyAt = w.resetAt()
		}
	}
	return snap
}
