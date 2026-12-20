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

type agyTranscriptEntry struct {
	ID              string          `json:"id"`
	EventID         string          `json:"event_id"`
	CreatedAt       string          `json:"created_at"`
	Timestamp       string          `json:"timestamp"`
	Source          string          `json:"source"`
	Role            string          `json:"role"`
	Type            string          `json:"type"`
	Model           string          `json:"model"`
	Effort          string          `json:"effort"`
	ThinkingLevel   string          `json:"thinking_level"`
	Project         string          `json:"project"`
	DurationMS      int64           `json:"duration_ms"`
	ToolCalls       json.RawMessage `json:"tool_calls"`
	InputTokens     int64           `json:"input_tokens"`
	CacheReadTokens int64           `json:"cache_read_tokens"`
	OutputTokens    int64           `json:"output_tokens"`
	ReasoningTokens int64           `json:"reasoning_tokens"`
	Usage           *struct {
		InputTokens       int64 `json:"input_tokens"`
		CachedInputTokens int64 `json:"cached_input_tokens"`
		OutputTokens      int64 `json:"output_tokens"`
		ReasoningTokens   int64 `json:"reasoning_tokens"`
	} `json:"usage"`
	UsageMetadata *struct {
		PromptTokenCount     int64 `json:"prompt_token_count"`
		CachedContentTokens  int64 `json:"cached_content_token_count"`
		CandidatesTokenCount int64 `json:"candidates_token_count"`
		ThoughtsTokenCount   int64 `json:"thoughts_token_count"`
	} `json:"usage_metadata"`
}

// ParseAntigravityTranscript reads an Antigravity CLI or App transcript.jsonl file.
// Only timing, model/effort, tool counts, and token metadata are extracted — never prompt/response text.
func ParseAntigravityTranscript(path, clientApp, hostID string, startOffset int64) (BatchResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return BatchResult{}, fmt.Errorf("open antigravity transcript %s: %w", path, err)
	}
	defer f.Close()

	sessionID := extractBrainSessionID(path)
	if clientApp == "" {
		if strings.Contains(path, "antigravity-cli") {
			clientApp = "agy-cli"
		} else {
			clientApp = "agy-app"
		}
	}

	var result BatchResult
	var offset int64
	var lineIdx int64
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		raw := scanner.Bytes()
		lineStart := offset
		offset += int64(len(raw)) + 1
		lineIdx++
		if lineStart < startOffset {
			continue
		}

		var entry agyTranscriptEntry
		if err := json.Unmarshal(raw, &entry); err != nil {
			continue
		}
		role := strings.ToLower(firstNonEmpty(entry.Role, entry.Source, entry.Type))
		if role == "user" || role == "system" {
			continue
		}

		var inTok, cacheTok, outTok, reasonTok int64
		if entry.Usage != nil {
			inTok = entry.Usage.InputTokens
			cacheTok = entry.Usage.CachedInputTokens
			outTok = entry.Usage.OutputTokens
			reasonTok = entry.Usage.ReasoningTokens
		} else if entry.UsageMetadata != nil {
			inTok = entry.UsageMetadata.PromptTokenCount
			cacheTok = entry.UsageMetadata.CachedContentTokens
			outTok = entry.UsageMetadata.CandidatesTokenCount
			reasonTok = entry.UsageMetadata.ThoughtsTokenCount
		} else {
			inTok = entry.InputTokens
			cacheTok = entry.CacheReadTokens
			outTok = entry.OutputTokens
			reasonTok = entry.ReasoningTokens
		}

		toolCalls := parseToolCallsCount(entry.ToolCalls)
		if inTok == 0 && outTok == 0 && cacheTok == 0 && toolCalls == 0 && entry.DurationMS == 0 && role != "model" && role != "agent" {
			continue
		}

		modelName, inferredEffort := splitModelEffort(entry.Model)
		effortVal := firstNonEmpty(entry.Effort, entry.ThinkingLevel, inferredEffort)
		ts := parseTimestamp(firstNonEmpty(entry.CreatedAt, entry.Timestamp), time.Now().UTC())
		evID := firstNonEmpty(entry.EventID, entry.ID)
		if evID == "" {
			evID = stableID("agy", path, strconv.FormatInt(lineIdx, 10))
		}
		result.Events = append(result.Events, store.UsageEvent{
			Provider:          "antigravity",
			EventID:           evID,
			TS:                ts,
			ClientApp:         clientApp,
			HostID:            hostID,
			SessionID:         sessionID,
			Project:           entry.Project,
			Model:             normalizeModel(modelName),
			Effort:            normalizeEffort(effortVal),
			InputTokens:       inTok,
			CachedInputTokens: cacheTok,
			OutputTokens:      outTok,
			ReasoningTokens:   reasonTok,
			DurationMS:        entry.DurationMS,
			ToolCalls:         toolCalls,
		})
	}
	if err := scanner.Err(); err != nil {
		return BatchResult{}, fmt.Errorf("scan antigravity transcript %s: %w", path, err)
	}
	result.NewCursor = strconv.FormatInt(offset, 10)
	return result, nil
}

// AntigravityHookPayload represents a sanitized metadata event sent by an Antigravity lifecycle hook.
type AntigravityHookPayload struct {
	EventID           string `json:"event_id"`
	HookEvent         string `json:"hook_event"`
	ClientApp         string `json:"client_app"`
	HostID            string `json:"host_id"`
	SessionID         string `json:"session_id"`
	Project           string `json:"project"`
	Model             string `json:"model"`
	Effort            string `json:"effort"`
	InputTokens       int64  `json:"input_tokens"`
	CachedInputTokens int64  `json:"cached_input_tokens"`
	OutputTokens      int64  `json:"output_tokens"`
	ReasoningTokens   int64  `json:"reasoning_tokens"`
	DurationMS        int64  `json:"duration_ms"`
	ToolCalls         int64  `json:"tool_calls"`
	Timestamp         string `json:"timestamp"`
}

// ToUsageEvent converts an Antigravity hook payload to a normalized UsageEvent.
func (p AntigravityHookPayload) ToUsageEvent(now time.Time) store.UsageEvent {
	ts := parseTimestamp(p.Timestamp, now)
	evID := p.EventID
	if evID == "" {
		evID = stableID("agy-hook", p.HostID, p.SessionID, p.HookEvent, ts.Format(time.RFC3339Nano))
	}
	return store.UsageEvent{
		Provider:          "antigravity",
		EventID:           evID,
		TS:                ts,
		ClientApp:         firstNonEmpty(p.ClientApp, "agy-cli"),
		HostID:            firstNonEmpty(p.HostID, "unknown"),
		SessionID:         p.SessionID,
		Project:           p.Project,
		Model:             normalizeModel(p.Model),
		Effort:            normalizeEffort(p.Effort),
		InputTokens:       p.InputTokens,
		CachedInputTokens: p.CachedInputTokens,
		OutputTokens:      p.OutputTokens,
		ReasoningTokens:   p.ReasoningTokens,
		DurationMS:        p.DurationMS,
		ToolCalls:         p.ToolCalls,
	}
}

func extractBrainSessionID(path string) string {
	clean := filepath.ToSlash(path)
	parts := strings.Split(clean, "/")
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] == "brain" && parts[i+1] != "" {
			return parts[i+1]
		}
	}
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

func parseToolCallsCount(raw json.RawMessage) int64 {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []json.RawMessage
		if err := json.Unmarshal(raw, &arr); err == nil {
			return int64(len(arr))
		}
		return 0
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n
	}
	return 0
}

func splitModelEffort(raw string) (model, effort string) {
	m := strings.TrimSpace(raw)
	ml := strings.ToLower(m)
	for _, suffix := range []string{"-xhigh", "-max", "-high", "-medium", "-low"} {
		if strings.HasSuffix(ml, suffix) && len(m) > len(suffix) {
			return m[:len(m)-len(suffix)], strings.TrimPrefix(suffix, "-")
		}
	}
	return m, ""
}
