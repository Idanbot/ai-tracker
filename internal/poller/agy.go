package poller

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

// AgyPoller runs the official `agy usage --json` subcommand to read Google AI Pro quota buckets.
type AgyPoller struct {
	Binary string
	Runner CommandRunner
	Clock  Clock
}

type agyUsageResponse struct {
	Command *struct {
		Name string `json:"name"`
		Data *struct {
			Groups []struct {
				ID          string `json:"id"`
				Name        string `json:"name"`
				Description string `json:"description"`
				Buckets     []struct {
					ID                string   `json:"id"`
					Name              string   `json:"name"`
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func (p *AgyPoller) Provider() string { return "antigravity" }

func (p *AgyPoller) Poll(ctx context.Context) ([]store.QuotaSnapshot, error) {
	bin := p.Binary
	if bin == "" {
		bin = "agy"
	}
	runner := p.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	now := time.Now().UTC()
	if p.Clock != nil {
		now = p.Clock.Now().UTC()
	}

	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stdout, stderr, err := runner.Run(pctx, bin, "usage", "--json")
	if err != nil {
		if isNotFoundErr(err) {
			return nil, fmt.Errorf("%w: %q not found on hub (running in passive mode — bind-mount/install CLI, push via hooks/agent, or calibrate manually)", ErrCLINotInstalled, bin)
		}
		if looksLikeAuthError(stdout, stderr, err) {
			return nil, fmt.Errorf("%w: %s", ErrAuthRequired, strings.TrimSpace(string(stderr)))
		}
		return nil, fmt.Errorf("run %s usage --json: %w (%s)", bin, err, strings.TrimSpace(string(stderr)))
	}
	if looksLikeAuthError(stdout, stderr, nil) && !strings.Contains(string(stdout), `"groups"`) {
		return nil, fmt.Errorf("%w: %s", ErrAuthRequired, strings.TrimSpace(string(stdout)))
	}

	return ParseAgyUsageJSON(stdout, now)
}

// ParseAgyUsageJSON parses the JSON output of `agy usage --json`.
func ParseAgyUsageJSON(raw []byte, now time.Time) ([]store.QuotaSnapshot, error) {
	var resp agyUsageResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%w: invalid agy JSON: %v", ErrSchemaDrift, err)
	}
	if resp.Command == nil || resp.Command.Data == nil || len(resp.Command.Data.Groups) == 0 {
		return nil, fmt.Errorf("%w: missing command.data.groups in agy usage output", ErrSchemaDrift)
	}

	var snaps []store.QuotaSnapshot
	for _, g := range resp.Command.Data.Groups {
		bucketGroup := strings.TrimSpace(g.ID)
		if bucketGroup == "" {
			bucketGroup = slugifyGroup(g.Name)
		}
		if bucketGroup == "" {
			continue
		}
		snap := store.QuotaSnapshot{
			TS:          now,
			Provider:    "antigravity",
			BucketGroup: bucketGroup,
			PlanType:    "pro",
			Source:      "official_poll",
			RawJSON:     string(raw),
		}
		for _, b := range g.Buckets {
			if b.RemainingFraction == nil {
				continue
			}
			usedPct := (1.0 - *b.RemainingFraction) * 100.0
			if usedPct < 0 {
				usedPct = 0
			} else if usedPct > 100 {
				usedPct = 100
			}
			var rt *time.Time
			if strings.TrimSpace(b.ResetTime) != "" {
				if parsed, err := time.Parse(time.RFC3339, b.ResetTime); err == nil {
					u := parsed.UTC()
					rt = &u
				}
			}
			winLower := strings.ToLower(strings.TrimSpace(b.Window))
			idLower := strings.ToLower(b.ID)
			switch {
			case winLower == "5h" || (winLower == "" && (strings.Contains(idLower, "5") || strings.Contains(idLower, "hour"))):
				snap.Has5hWindow = true
				snap.Used5hPct = usedPct
				snap.Window5hMins = 300
				snap.Reset5hAt = rt
			case winLower == "weekly" || (winLower == "" && (strings.Contains(idLower, "week") || strings.Contains(idLower, "7"))):
				snap.HasWeeklyWindow = true
				snap.UsedWeeklyPct = usedPct
				snap.WindowWeeklyMins = 10080
				snap.ResetWeeklyAt = rt
			}
		}
		snaps = append(snaps, snap)
	}
	if len(snaps) == 0 {
		return nil, fmt.Errorf("%w: agy returned no parseable groups", ErrSchemaDrift)
	}
	return snaps, nil
}

func slugifyGroup(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}
