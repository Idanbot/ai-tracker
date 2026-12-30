package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Idanbot/ai-tracker/internal/ingest"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func TestQueueOfflineBufferingAndFlush(t *testing.T) {
	dir := t.TempDir()
	q, err := OpenQueue(filepath.Join(dir, "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	// Prepare a fake Codex rollout file
	codexDir := filepath.Join(dir, "codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rollout := `{"timestamp":"2026-12-20T10:00:00Z","type":"session_meta","payload":{"id":"s1","cwd":"/proj/app","model":"gpt-6.3-astra","reasoning_effort":"high"}}
{"timestamp":"2026-12-20T10:01:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":2000,"output_tokens":500}}}}
`
	if err := os.WriteFile(filepath.Join(codexDir, "rollout-1.jsonl"), []byte(rollout), 0o600); err != nil {
		t.Fatal(err)
	}

	// First run with unreachable hub -> must keep queued!
	dOffline := NewDaemon(Config{HubURL: "http://127.0.0.1:1", HostID: "devbox", CodexDir: codexDir}, q)
	if flushed, err := dOffline.ScanAndFlush(context.Background()); err == nil || flushed != 0 {
		t.Fatalf("expected offline flush failure, got flushed=%d err=%v", flushed, err)
	}
	pending, _ := q.Peek(10)
	if len(pending) != 1 || len(pending[0].Payload.Events) != 1 {
		t.Fatalf("expected 1 buffered batch with 1 event, got %+v", pending)
	}

	// Second run when hub comes online -> flushes cleanly with bearer auth!
	var gotAuth string
	var gotBatch ingest.BatchResult
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBatch)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	dOnline := NewDaemon(Config{HubURL: srv.URL, IngestToken: "tok", HostID: "devbox", CodexDir: codexDir}, q)
	flushed, err := dOnline.ScanAndFlush(context.Background())
	if err != nil || flushed != 1 {
		t.Fatalf("expected flush=1, got %d err=%v", flushed, err)
	}
	if gotAuth != "Bearer tok" || len(gotBatch.Events) != 1 {
		t.Fatalf("unexpected hub request: auth=%q batch=%+v", gotAuth, gotBatch)
	}
	remaining, _ := q.Peek(10)
	if len(remaining) != 0 {
		t.Fatalf("expected empty queue after flush, got %d", len(remaining))
	}
}

func TestDaemonScansArchivedCodexAndGeminiChats(t *testing.T) {
	dir := t.TempDir()
	q, err := OpenQueue(filepath.Join(dir, "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	codexSessions := filepath.Join(dir, ".codex", "sessions")
	codexArchived := filepath.Join(dir, ".codex", "archived_sessions")
	geminiChats := filepath.Join(dir, ".gemini", "tmp", "projhash", "chats")
	for _, p := range []string{codexSessions, codexArchived, geminiChats} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	rollout := `{"timestamp":"2026-11-01T10:00:00Z","type":"session_meta","payload":{"id":"arch-1","cwd":"/proj/old","model":"gpt-6.2-sol","reasoning_effort":"medium"}}
{"timestamp":"2026-11-01T10:01:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1000,"output_tokens":200}}}}
`
	if err := os.WriteFile(filepath.Join(codexArchived, "rollout-arch.jsonl"), []byte(rollout), 0o600); err != nil {
		t.Fatal(err)
	}

	chat := `{
		"sessionId": "gem-1",
		"projectHash": "abcdef1234567890",
		"startTime": "2026-01-10T21:00:00Z",
		"messages": [
			{"id": "m1", "timestamp": "2026-01-10T21:01:00Z", "type": "gemini", "model": "gemini-3-pro-preview", "tokens": {"input": 500, "cached": 200, "output": 50, "thoughts": 10, "total": 560}}
		]
	}`
	if err := os.WriteFile(filepath.Join(geminiChats, "session-2026-01-10.json"), []byte(chat), 0o600); err != nil {
		t.Fatal(err)
	}

	var got ingest.BatchResult
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	d := NewDaemon(Config{
		HubURL:    srv.URL,
		HostID:    "laptop",
		CodexDir:  codexSessions,
		GeminiDir: filepath.Join(dir, ".gemini"),
	}, q)

	flushed, err := d.ScanAndFlush(context.Background())
	if err != nil || flushed != 1 {
		t.Fatalf("expected 1 flushed batch, got %d err=%v", flushed, err)
	}
	if len(got.Events) != 2 {
		t.Fatalf("expected 2 events (archived codex + gemini chat), got %d: %+v", len(got.Events), got.Events)
	}

	// Re-scanning unchanged files should enqueue nothing.
	flushed2, err := d.ScanAndFlush(context.Background())
	if err != nil || flushed2 != 0 {
		t.Fatalf("expected 0 flushed on unchanged re-scan, got %d err=%v", flushed2, err)
	}
}

func TestDaemonReportsHostCLIVersionsWithThrottle(t *testing.T) {
	dir := t.TempDir()
	q, err := OpenQueue(filepath.Join(dir, "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	var received []ingest.BatchResult
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b ingest.BatchResult
		_ = json.NewDecoder(r.Body).Decode(&b)
		received = append(received, b)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	probeCalls := 0
	d := NewDaemon(Config{
		HubURL:            srv.URL,
		HostID:            "t420",
		ReportCLIVersions: true,
		VersionProbe: func(_ context.Context, hostID string) []store.HostCLIVersion {
			probeCalls++
			return []store.HostCLIVersion{{
				Provider:         "codex",
				HostID:           hostID,
				HostRole:         "agent",
				CLIBinary:        "codex",
				InstalledVersion: "0.42.0",
			}}
		},
	}, q)

	flushed, err := d.ScanAndFlush(context.Background())
	if err != nil || flushed != 1 || len(received) != 1 || len(received[0].CLIVersions) != 1 {
		t.Fatalf("expected 1 cli version batch flushed, got flushed=%d err=%v received=%+v", flushed, err, received)
	}
	if received[0].CLIVersions[0].HostID != "t420" || received[0].CLIVersions[0].InstalledVersion != "0.42.0" {
		t.Fatalf("unexpected reported cli version: %+v", received[0].CLIVersions[0])
	}

	// Second call within 6h must throttle CLI probe and enqueue nothing.
	flushed2, err := d.ScanAndFlush(context.Background())
	if err != nil || flushed2 != 0 || probeCalls != 1 {
		t.Fatalf("expected throttled second probe, got flushed=%d probeCalls=%d err=%v", flushed2, probeCalls, err)
	}
}
