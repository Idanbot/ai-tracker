package ingest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseGeminiChatFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session-2026-01-10T21-10-test.json")
	raw := `{
		"sessionId": "sess-abc-123",
		"projectHash": "33e9fcc1409fa43e158dd58112e14142",
		"startTime": "2026-01-10T21:14:50.964Z",
		"lastUpdated": "2026-01-12T05:57:31.651Z",
		"summary": "should never be stored",
		"messages": [
			{"id": "u1", "timestamp": "2026-01-10T21:14:55.000Z", "type": "user", "content": "secret prompt"},
			{"id": "i1", "timestamp": "2026-01-10T21:14:56.000Z", "type": "info", "content": "status"},
			{"id": "e1", "timestamp": "2026-01-10T21:14:57.000Z", "type": "error", "content": "boom"},
			{
				"id": "g1",
				"timestamp": "2026-01-10T21:15:01.765Z",
				"type": "gemini",
				"content": "secret response",
				"thoughts": [{"subject": "private thought"}],
				"model": "gemini-3-pro-preview",
				"toolCalls": [{"id": "t1"}, {"id": "t2"}],
				"tokens": {"input": 10173, "output": 38, "cached": 8991, "thoughts": 54, "tool": 0, "total": 10265}
			},
			{
				"id": "g2",
				"timestamp": "2026-01-10T21:16:00.000Z",
				"type": "gemini",
				"model": "gemini-3-flash-preview-high",
				"tokens": {"input": 500, "output": 100, "cached": 800, "thoughts": 0, "tool": 0, "total": 600}
			},
			{
				"id": "g3",
				"timestamp": "2026-01-10T21:17:00.000Z",
				"type": "gemini",
				"model": "gemini-3-flash-preview",
				"tokens": {"input": 0, "output": 0, "cached": 0, "thoughts": 0, "tool": 0, "total": 0}
			}
		]
	}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := ParseGeminiChatFile(path, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 2 {
		t.Fatalf("expected 2 events, got %d: %+v", len(res.Events), res.Events)
	}

	e0 := res.Events[0]
	if e0.Provider != "antigravity" || e0.ClientApp != "gemini-cli" || e0.HostID != "laptop" {
		t.Fatalf("unexpected metadata: %+v", e0)
	}
	if e0.SessionID != "sess-abc-123" || e0.Project != "33e9fcc1409f" {
		t.Fatalf("unexpected session/project: %+v", e0)
	}
	if e0.Model != "gemini-3-pro-preview" || e0.Effort != "default" {
		t.Fatalf("unexpected model/effort: %+v", e0)
	}
	if e0.InputTokens != 1182 || e0.CachedInputTokens != 8991 || e0.OutputTokens != 38 || e0.ReasoningTokens != 54 {
		t.Fatalf("unexpected token math (input should subtract cached): %+v", e0)
	}
	if e0.ToolCalls != 2 {
		t.Fatalf("expected 2 tool calls, got %d", e0.ToolCalls)
	}

	e1 := res.Events[1]
	if e1.Model != "gemini-3-flash-preview" || e1.Effort != "high" || e1.InputTokens != 0 || e1.CachedInputTokens != 800 {
		t.Fatalf("unexpected second event: %+v", e1)
	}

	// Idempotent event IDs on re-parse
	res2, err := ParseGeminiChatFile(path, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if res2.Events[0].EventID != e0.EventID || res2.Events[1].EventID != e1.EventID {
		t.Fatalf("event IDs must be deterministic across re-parses")
	}
}
