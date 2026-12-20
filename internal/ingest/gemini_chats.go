package ingest

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

type geminiChatDoc struct {
	SessionID   string          `json:"sessionId"`
	ProjectHash string          `json:"projectHash"`
	StartTime   string          `json:"startTime"`
	LastUpdated string          `json:"lastUpdated"`
	Messages    []geminiChatMsg `json:"messages"`
}

type geminiChatMsg struct {
	ID        string          `json:"id"`
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Model     string          `json:"model"`
	ToolCalls json.RawMessage `json:"toolCalls"`
	Tokens    *struct {
		Input    int64 `json:"input"`
		Cached   int64 `json:"cached"`
		Output   int64 `json:"output"`
		Thoughts int64 `json:"thoughts"`
		Tool     int64 `json:"tool"`
		Total    int64 `json:"total"`
	} `json:"tokens"`
}

// ParseGeminiChatFile extracts token usage metadata from a Gemini CLI
// `~/.gemini/tmp/*/chats/session-*.json` file.
// Message content, thought prose, and session summaries are never decoded or stored.
func ParseGeminiChatFile(path, hostID string) (BatchResult, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return BatchResult{}, fmt.Errorf("read gemini chat %s: %w", path, err)
	}
	var doc geminiChatDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return BatchResult{}, fmt.Errorf("parse gemini chat %s: %w", path, err)
	}

	sessionID := strings.TrimSpace(doc.SessionID)
	if sessionID == "" {
		sessionID = stableID("gemini-chat-sess", path)
	}
	project := strings.TrimSpace(doc.ProjectHash)
	if len(project) > 12 {
		project = project[:12]
	}
	fallbackTS := parseTimestamp(firstNonEmpty(doc.StartTime, doc.LastUpdated), time.Now().UTC())

	var result BatchResult
	for idx, m := range doc.Messages {
		if m.Tokens == nil {
			continue
		}
		mt := strings.ToLower(strings.TrimSpace(m.Type))
		if mt == "user" || mt == "info" || mt == "error" || mt == "system" {
			continue
		}
		// In Gemini CLI JSON, tokens.input INCLUDES tokens.cached (verified on real files:
		// input + output + thoughts == total). Subtract cached to avoid double-counting.
		cachedTok := max64(0, m.Tokens.Cached)
		uncachedIn := max64(0, m.Tokens.Input-cachedTok)
		outTok := max64(0, m.Tokens.Output)
		reasonTok := max64(0, m.Tokens.Thoughts)
		if uncachedIn == 0 && cachedTok == 0 && outTok == 0 && reasonTok == 0 {
			continue
		}

		modelName, inferredEffort := splitModelEffort(m.Model)
		ts := parseTimestamp(m.Timestamp, fallbackTS)
		msgKey := firstNonEmpty(strings.TrimSpace(m.ID), strconv.Itoa(idx))
		evID := stableID("gemini-chat", sessionID, msgKey)

		result.Events = append(result.Events, store.UsageEvent{
			Provider:          "antigravity",
			EventID:           evID,
			TS:                ts,
			ClientApp:         "gemini-cli",
			HostID:            hostID,
			SessionID:         sessionID,
			Project:           project,
			Model:             normalizeModel(modelName),
			Effort:            normalizeEffort(inferredEffort),
			InputTokens:       uncachedIn,
			CachedInputTokens: cachedTok,
			OutputTokens:      outTok,
			ReasoningTokens:   reasonTok,
			ToolCalls:         parseToolCallsCount(m.ToolCalls),
		})
	}
	return result, nil
}
