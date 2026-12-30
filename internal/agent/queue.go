package agent

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Idanbot/ai-tracker/internal/ingest"
)

// Queue persists outbound batches in a tiny local SQLite database so offline laptops
// never lose usage events when the homelab or Tailscale is unreachable.
type Queue struct {
	mu sync.Mutex
	db *sql.DB
}

// PendingBatch represents a queued outbound batch awaiting delivery to hub.
type PendingBatch struct {
	ID      int64
	Payload ingest.BatchResult
}

// OpenQueue creates or opens the local agent WAL queue database.
func OpenQueue(path string) (*Queue, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("create queue dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		`PRAGMA journal_mode=WAL;`,
		`CREATE TABLE IF NOT EXISTS pending_batches (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at INTEGER NOT NULL,
			payload_json TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS cursors (
			source_key TEXT PRIMARY KEY,
			cursor_val TEXT NOT NULL
		);`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &Queue{db: db}, nil
}

// Close closes the queue database.
func (q *Queue) Close() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.db.Close()
}

// Enqueue adds a batch to the offline queue.
func (q *Queue) Enqueue(batch ingest.BatchResult) error {
	if len(batch.Events) == 0 && len(batch.Snapshots) == 0 && len(batch.CLIVersions) == 0 {
		return nil
	}
	raw, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	_, err = q.db.Exec(`INSERT INTO pending_batches (created_at, payload_json) VALUES (?, ?)`, time.Now().UTC().Unix(), string(raw))
	return err
}

// Peek returns up to limit oldest queued batches.
func (q *Queue) Peek(limit int) ([]PendingBatch, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rows, err := q.db.Query(`SELECT id, payload_json FROM pending_batches ORDER BY id ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingBatch
	for rows.Next() {
		var pb PendingBatch
		var raw string
		if err := rows.Scan(&pb.ID, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &pb.Payload); err != nil {
			continue
		}
		out = append(out, pb)
	}
	return out, rows.Err()
}

// Delete removes a delivered batch by ID.
func (q *Queue) Delete(id int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, err := q.db.Exec(`DELETE FROM pending_batches WHERE id = ?`, id)
	return err
}

// GetCursor loads the saved file/DB cursor for sourceKey.
func (q *Queue) GetCursor(sourceKey string) (string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var val string
	err := q.db.QueryRow(`SELECT cursor_val FROM cursors WHERE source_key = ?`, sourceKey).Scan(&val)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return val, err
}

// SetCursor persists the updated cursor for sourceKey.
func (q *Queue) SetCursor(sourceKey, val string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, err := q.db.Exec(`
		INSERT INTO cursors (source_key, cursor_val) VALUES (?, ?)
		ON CONFLICT(source_key) DO UPDATE SET cursor_val=excluded.cursor_val`, sourceKey, val)
	return err
}
