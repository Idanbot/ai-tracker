package ingest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

type codexLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexMetaPayload struct {
	ID              string `json:"id"`
	CWD             string `json:"cwd"`
	Model           string `json:"model"`
	Effort          string `json:"effort"`
	ReasoningEffort string `json:"reasoning_effort"`
}

type codexEventPayload struct {
	Type  string `json:"type"`
	Model string `json:"model"`
	Info  *struct {
		LastTokenUsage *struct {
			InputTokens           int64 `json:"input_tokens"`
			CachedInputTokens     int64 `json:"cached_input_tokens"`
			OutputTokens          int64 `json:"output_tokens"`
			ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
		} `json:"last_token_usage"`
		TotalTokenUsage *struct {
			InputTokens           int64 `json:"input_tokens"`
			CachedInputTokens     int64 `json:"cached_input_tokens"`
			OutputTokens          int64 `json:"output_tokens"`
			ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
		} `json:"total_token_usage"`
	} `json:"info"`
	RateLimits *struct {
		LimitID   string            `json:"limit_id"`
		PlanType  string            `json:"plan_type"`
		Primary   *codexLimitWindow `json:"primary"`
		Secondary *codexLimitWindow `json:"secondary"`
	} `json:"rate_limits"`
	DurationMS int64 `json:"duration_ms"`
}

type codexLimitWindow struct {
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes int     `json:"window_minutes"`
	ResetsAt      int64   `json:"resets_at"`
}

// ParseCodexRolloutFile parses a single Codex rollout-*.jsonl file starting at byte offset startOffset.
// Prompt text and tool outputs are never stored.
func ParseCodexRolloutFile(path, hostID string, startOffset int64) (BatchResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return BatchResult{}, fmt.Errorf("open codex rollout %s: %w", path, err)
	}
	defer f.Close()

	var result BatchResult
	// Always scan metadata from byte 0 if startOffset > 0 so session/model/effort stay accurate.
	sessionID := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	project := ""
	model := "default"
	effort := "default"
	var lastTotalIn, lastTotalCache, lastTotalOut, lastTotalReason int64
	var lineIdx int64

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var offset int64
	for scanner.Scan() {
		raw := scanner.Bytes()
		lineStart := offset
		offset += int64(len(raw)) + 1 // approximate newline length
		lineIdx++

		var line codexLine
		if err := json.Unmarshal(raw, &line); err != nil {
			continue
		}
		ts := parseTimestamp(line.Timestamp, time.Now().UTC())

		switch line.Type {
		case "session_meta", "turn_context":
			var meta codexMetaPayload
			if err := json.Unmarshal(line.Payload, &meta); err == nil {
				if meta.ID != "" {
					sessionID = meta.ID
				}
				if meta.CWD != "" {
					project = filepath.Base(filepath.Clean(meta.CWD))
				}
				if meta.Model != "" {
					model = meta.Model
				}
				if meta.ReasoningEffort != "" {
					effort = meta.ReasoningEffort
				} else if meta.Effort != "" {
					effort = meta.Effort
				}
			}
		case "event_msg":
			var ep codexEventPayload
			if err := json.Unmarshal(line.Payload, &ep); err != nil {
				continue
			}
			if ep.Model != "" {
				model = ep.Model
			}
			if ep.Type == "token_count" {
				var inTok, cacheTok, outTok, reasonTok int64
				if ep.Info != nil && ep.Info.LastTokenUsage != nil {
					inTok = ep.Info.LastTokenUsage.InputTokens
					cacheTok = ep.Info.LastTokenUsage.CachedInputTokens
					outTok = ep.Info.LastTokenUsage.OutputTokens
					reasonTok = ep.Info.LastTokenUsage.ReasoningOutputTokens
				} else if ep.Info != nil && ep.Info.TotalTokenUsage != nil {
					tu := ep.Info.TotalTokenUsage
					inTok = max64(0, tu.InputTokens-lastTotalIn)
					cacheTok = max64(0, tu.CachedInputTokens-lastTotalCache)
					outTok = max64(0, tu.OutputTokens-lastTotalOut)
					reasonTok = max64(0, tu.ReasoningOutputTokens-lastTotalReason)
					lastTotalIn = tu.InputTokens
					lastTotalCache = tu.CachedInputTokens
					lastTotalOut = tu.OutputTokens
					lastTotalReason = tu.ReasoningOutputTokens
				}
				// In Codex rollout JSONL, input_tokens INCLUDES cached_input_tokens
				// (verified: input_tokens + output_tokens == total_tokens).
				// Subtract cached_input_tokens so local totals match official account totals.
				uncachedIn := max64(0, inTok-cacheTok)
				if lineStart >= startOffset && (uncachedIn > 0 || outTok > 0 || cacheTok > 0 || reasonTok > 0) {
					result.Events = append(result.Events, store.UsageEvent{
						Provider:          "codex",
						EventID:           stableID("codex-jsonl", path, strconv.FormatInt(lineIdx, 10)),
						TS:                ts,
						ClientApp:         "codex-cli",
						HostID:            hostID,
						SessionID:         sessionID,
						Project:           project,
						Model:             normalizeModel(model),
						Effort:            normalizeEffort(effort),
						InputTokens:       uncachedIn,
						CachedInputTokens: cacheTok,
						OutputTokens:      outTok,
						ReasoningTokens:   reasonTok,
						DurationMS:        ep.DurationMS,
					})
				}
				if lineStart >= startOffset && ep.RateLimits != nil {
					limitID := strings.TrimSpace(ep.RateLimits.LimitID)
					if limitID != "" && !strings.EqualFold(limitID, "codex") {
						continue
					}
					snap := store.QuotaSnapshot{
						TS:          ts,
						Provider:    "codex",
						BucketGroup: "codex",
						PlanType:    ep.RateLimits.PlanType,
						Source:      "local_jsonl",
					}
					if p := ep.RateLimits.Primary; p != nil {
						snap.Has5hWindow = p.WindowMinutes >= 60 && p.WindowMinutes <= 720
						snap.Used5hPct = p.UsedPercent
						snap.Window5hMins = p.WindowMinutes
						if p.ResetsAt > 0 {
							rt := time.Unix(p.ResetsAt, 0).UTC()
							snap.Reset5hAt = &rt
						}
					}
					if sec := ep.RateLimits.Secondary; sec != nil {
						snap.HasWeeklyWindow = sec.WindowMinutes > 720
						snap.UsedWeeklyPct = sec.UsedPercent
						snap.WindowWeeklyMins = sec.WindowMinutes
						if sec.ResetsAt > 0 {
							rt := time.Unix(sec.ResetsAt, 0).UTC()
							snap.ResetWeeklyAt = &rt
						}
					}
					result.Snapshots = append(result.Snapshots, snap)
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return BatchResult{}, fmt.Errorf("scan codex rollout %s: %w", path, err)
	}
	result.NewCursor = strconv.FormatInt(offset, 10)
	return result, nil
}

func parseTimestamp(raw string, fallback time.Time) time.Time {
	if raw == "" {
		return fallback
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return fallback
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
