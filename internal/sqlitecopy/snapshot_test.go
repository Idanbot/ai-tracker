package sqlitecopy

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestWithSnapshotReadsLiveWALAndDoesNotTouchSourceDir(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "live.db")

	srcDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer srcDB.Close()

	if _, err := srcDB.Exec(`PRAGMA journal_mode=WAL; CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT);`); err != nil {
		t.Fatal(err)
	}
	if _, err := srcDB.Exec(`INSERT INTO items (name) VALUES ('alpha'), ('beta');`); err != nil {
		t.Fatal(err)
	}
	// Keep srcDB open with active WAL writes!
	if _, err := srcDB.Exec(`INSERT INTO items (name) VALUES ('gamma');`); err != nil {
		t.Fatal(err)
	}

	var count int
	err = WithSnapshot(dbPath, func(db *sql.DB) error {
		return db.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&count)
	})
	if err != nil {
		t.Fatalf("WithSnapshot failed: %v", err)
	}
	if count != 3 {
		t.Fatalf("expected 3 rows including live WAL write, got %d", count)
	}

	// Ensure no extra snapshot files leaked into source dir.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if name != "live.db" && name != "live.db-wal" && name != "live.db-shm" {
			t.Fatalf("unexpected file created in source dir: %s", name)
		}
	}

	// Verify FileSignature changes after a write and WithReadOnly works.
	sig1 := FileSignature(dbPath)
	if sig1 == "" {
		t.Fatal("expected non-empty FileSignature")
	}
	if _, err := srcDB.Exec(`INSERT INTO items (name) VALUES ('delta');`); err != nil {
		t.Fatal(err)
	}
	sig2 := FileSignature(dbPath)
	if sig1 == sig2 {
		t.Fatalf("expected FileSignature to change after insert, still %q", sig1)
	}
	var countRO int
	if err := WithReadOnly(dbPath, func(db *sql.DB) error {
		return db.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&countRO)
	}); err != nil || countRO != 4 {
		t.Fatalf("WithReadOnly failed: count=%d err=%v", countRO, err)
	}
}
