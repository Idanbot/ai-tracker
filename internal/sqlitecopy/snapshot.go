package sqlitecopy

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// maxSnapshotBytes caps temporary copies so large live DBs (e.g. 221 MB Hermes or 2.1 GB OpenCode)
// are queried directly in read-only mode instead of copying gigabytes to /tmp.
const maxSnapshotBytes = 64 << 20

// FileSignature returns a cheap mtime+size signature covering dbPath and its -wal sidecar
// so callers can skip querying unchanged huge SQLite databases.
func FileSignature(dbPath string) string {
	var dbSize, dbMod, walSize, walMod int64
	if info, err := os.Stat(dbPath); err == nil {
		dbSize = info.Size()
		dbMod = info.ModTime().UnixNano()
	}
	if info, err := os.Stat(dbPath + "-wal"); err == nil {
		walSize = info.Size()
		walMod = info.ModTime().UnixNano()
	}
	return fmt.Sprintf("%d:%d|%d:%d", dbSize, dbMod, walSize, walMod)
}

// WithReadOnly reads small SQLite DBs via a lock-free snapshot copy and opens large DBs (>64 MiB)
// directly in read-only mode with busy_timeout, falling back to WithSnapshot if direct open fails.
func WithReadOnly(dbPath string, fn func(db *sql.DB) error) error {
	info, err := os.Stat(dbPath)
	if err != nil {
		return fmt.Errorf("stat sqlite db %s: %w", dbPath, err)
	}
	if info.Size() <= maxSnapshotBytes {
		return WithSnapshot(dbPath, fn)
	}
	dsn := fmt.Sprintf("file:%s?mode=ro&_busy_timeout=5000", filepath.ToSlash(dbPath))
	db, openErr := sql.Open("sqlite", dsn)
	if openErr == nil {
		db.SetMaxOpenConns(1)
		if pingErr := db.Ping(); pingErr == nil {
			defer db.Close()
			return fn(db)
		}
		_ = db.Close()
	}
	// Fall back to snapshot copy if direct read-only open cannot read WAL metadata.
	return WithSnapshot(dbPath, fn)
}

// WithSnapshot copies dbPath (along with sibling -wal and -shm files if present)
// into a temporary directory, opens the copy in read-only mode, and invokes fn.
// It never writes to the source directory, making it safe for Docker :ro mounts
// and active WAL databases such as Hermes state.db or OpenCode opencode.db.
func WithSnapshot(dbPath string, fn func(db *sql.DB) error) error {
	if _, err := os.Stat(dbPath); err != nil {
		return fmt.Errorf("stat sqlite db %s: %w", dbPath, err)
	}

	tmpDir, err := os.MkdirTemp("", "ai-tracker-snap-*")
	if err != nil {
		return fmt.Errorf("create temp snapshot dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	baseName := filepath.Base(dbPath)
	dstDB := filepath.Join(tmpDir, baseName)
	if err := copyFile(dbPath, dstDB); err != nil {
		return fmt.Errorf("copy sqlite db: %w", err)
	}

	// Best-effort copy of WAL and SHM sidecar files so uncommitted checkpoints are visible.
	for _, suffix := range []string{"-wal", "-shm"} {
		srcSidecar := dbPath + suffix
		if info, err := os.Stat(srcSidecar); err == nil && !info.IsDir() {
			if err := copyFile(srcSidecar, dstDB+suffix); err != nil {
				return fmt.Errorf("copy sqlite sidecar %s: %w", suffix, err)
			}
		}
	}

	dsn := fmt.Sprintf("file:%s?mode=ro", filepath.ToSlash(dstDB))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("open snapshot sqlite: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	return fn(db)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
