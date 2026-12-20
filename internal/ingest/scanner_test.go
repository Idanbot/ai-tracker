package ingest

import (
	"os"
	"path/filepath"
	"testing"
)

type memCursorStore map[string]string

func (m memCursorStore) GetCursor(k string) (string, error) { return m[k], nil }
func (m memCursorStore) SetCursor(k, v string) error        { m[k] = v; return nil }

func TestScanLocalSourcesSharedAndIncremental(t *testing.T) {
	dir := t.TempDir()
	codexSess := filepath.Join(dir, ".codex", "sessions")
	codexArch := filepath.Join(dir, ".codex", "archived_sessions")
	agyDir := filepath.Join(dir, ".gemini", "antigravity-cli", "brain", "s1")
	gemDir := filepath.Join(dir, ".gemini", "tmp", "p1", "chats")
	for _, p := range []string{codexSess, codexArch, agyDir, gemDir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	rollout := `{"timestamp":"2026-12-20T10:00:00Z","type":"session_meta","payload":{"id":"s1","cwd":"/app","model":"gpt-6.2-sol","reasoning_effort":"high"}}
{"timestamp":"2026-12-20T10:01:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1000,"output_tokens":100}},"rate_limits":{"limit_id":"codex","primary":{"used_percent":20,"window_minutes":300,"resets_at":1797811635}}}}
`
	if err := os.WriteFile(filepath.Join(codexSess, "rollout-1.jsonl"), []byte(rollout), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexArch, "rollout-2.jsonl"), []byte(rollout), 0o600); err != nil {
		t.Fatal(err)
	}
	agy := `{"source":"MODEL","created_at":"2026-12-20T10:02:00Z","model":"gemini-4-neon-high","input_tokens":500,"output_tokens":50}
`
	if err := os.WriteFile(filepath.Join(agyDir, "transcript.jsonl"), []byte(agy), 0o600); err != nil {
		t.Fatal(err)
	}
	chat := `{"sessionId":"g1","projectHash":"abcdef123456","startTime":"2026-01-10T10:00:00Z","messages":[{"id":"m1","type":"gemini","model":"gemini-3-pro-preview","tokens":{"input":400,"cached":100,"output":20,"thoughts":5,"total":425}}]}`
	if err := os.WriteFile(filepath.Join(gemDir, "session-2026-01-10.json"), []byte(chat), 0o600); err != nil {
		t.Fatal(err)
	}

	cursors := memCursorStore{}
	opts := LocalScanOptions{
		HostID:           "workstation",
		CodexDir:         codexSess,
		GeminiDir:        filepath.Join(dir, ".gemini"),
		CursorPrefix:     "local:",
		IncludeSnapshots: false,
	}
	res := ScanLocalSources(opts, cursors)
	if len(res.Batch.Events) != 4 {
		t.Fatalf("expected 4 events across codex/archived/agy/gemini, got %d", len(res.Batch.Events))
	}
	if len(res.Batch.Snapshots) != 0 {
		t.Fatalf("expected 0 snapshots when IncludeSnapshots=false, got %d", len(res.Batch.Snapshots))
	}

	// Second scan returns zero events because cursors are set.
	res2 := ScanLocalSources(opts, cursors)
	if len(res2.Batch.Events) != 0 {
		t.Fatalf("expected 0 events on unchanged rescan, got %d", len(res2.Batch.Events))
	}

	// With IncludeSnapshots=true and separate prefix, snapshots are returned.
	opts.CursorPrefix = "agent:"
	opts.IncludeSnapshots = true
	res3 := ScanLocalSources(opts, cursors)
	if len(res3.Batch.Snapshots) != 2 {
		t.Fatalf("expected 2 snapshots when IncludeSnapshots=true, got %d", len(res3.Batch.Snapshots))
	}
}
