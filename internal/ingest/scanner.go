package ingest

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Idanbot/ai-tracker/internal/sqlitecopy"
)

// CursorStore persists per-source scan offsets and file signatures.
// Satisfied by both *agent.Queue and *store.Store.
type CursorStore interface {
	GetCursor(sourceName string) (string, error)
	SetCursor(sourceName, val string) error
}

// LocalScanOptions configures ScanLocalSources for both the dev-machine agent and hub host watcher.
type LocalScanOptions struct {
	HostID           string
	CodexDir         string
	GeminiDir        string
	OpenCodeDBPath   string
	CursorPrefix     string
	IncludeSnapshots bool
}

// ScanResult bundles parsed events/snapshots plus any non-fatal OpenCode DB read error.
type ScanResult struct {
	Batch       BatchResult
	OpenCodeErr error
}

// ScanLocalSources walks local Codex, Antigravity, Gemini CLI, and OpenCode stores
// incrementally using cursors so repeated scans skip unchanged files and DBs.
func ScanLocalSources(opts LocalScanOptions, cursors CursorStore) ScanResult {
	var out ScanResult
	prefix := opts.CursorPrefix

	// 1. Codex rollout JSONL files (active sessions + sibling archived_sessions)
	if opts.CodexDir != "" {
		codexDirs := []string{}
		if info, err := os.Stat(opts.CodexDir); err == nil && info.IsDir() {
			codexDirs = append(codexDirs, opts.CodexDir)
		}
		archived := filepath.Join(filepath.Dir(opts.CodexDir), "archived_sessions")
		if archived != opts.CodexDir {
			if info, err := os.Stat(archived); err == nil && info.IsDir() {
				codexDirs = append(codexDirs, archived)
			}
		}
		for _, dir := range codexDirs {
			_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return nil
				}
				if !strings.HasPrefix(entry.Name(), "rollout-") || !strings.HasSuffix(entry.Name(), ".jsonl") {
					return nil
				}
				key := prefix + "codex:" + path
				curStr, _ := cursors.GetCursor(key)
				offset, _ := strconv.ParseInt(curStr, 10, 64)
				res, perr := ParseCodexRolloutFile(path, opts.HostID, offset)
				if perr != nil {
					return nil
				}
				out.Batch.Events = append(out.Batch.Events, res.Events...)
				if opts.IncludeSnapshots {
					out.Batch.Snapshots = append(out.Batch.Snapshots, res.Snapshots...)
				}
				if res.NewCursor != "" {
					_ = cursors.SetCursor(key, res.NewCursor)
				}
				return nil
			})
		}
	}

	// 2. Antigravity CLI/App transcripts and Gemini CLI historic tmp chats
	if opts.GeminiDir != "" {
		for _, pair := range []struct{ subdir, client string }{
			{filepath.Join("antigravity-cli", "brain"), "agy-cli"},
			{filepath.Join("antigravity", "brain"), "agy-app"},
		} {
			root := filepath.Join(opts.GeminiDir, pair.subdir)
			if info, err := os.Stat(root); err != nil || !info.IsDir() {
				continue
			}
			_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
				if err != nil || entry.IsDir() || entry.Name() != "transcript.jsonl" {
					return nil
				}
				key := prefix + "agy:" + path
				curStr, _ := cursors.GetCursor(key)
				offset, _ := strconv.ParseInt(curStr, 10, 64)
				res, perr := ParseAntigravityTranscript(path, pair.client, opts.HostID, offset)
				if perr != nil {
					return nil
				}
				out.Batch.Events = append(out.Batch.Events, res.Events...)
				if res.NewCursor != "" {
					_ = cursors.SetCursor(key, res.NewCursor)
				}
				return nil
			})
		}

		tmpRoot := filepath.Join(opts.GeminiDir, "tmp")
		if info, err := os.Stat(tmpRoot); err == nil && info.IsDir() {
			_ = filepath.WalkDir(tmpRoot, func(path string, entry os.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return nil
				}
				if filepath.Base(filepath.Dir(path)) != "chats" {
					return nil
				}
				if !strings.HasPrefix(entry.Name(), "session-") || !strings.HasSuffix(entry.Name(), ".json") {
					return nil
				}
				sigKey := prefix + "sig:gemini-chat:" + path
				sig := sqlitecopy.FileSignature(path)
				prevSig, _ := cursors.GetCursor(sigKey)
				if sig != "" && sig == prevSig {
					return nil
				}
				res, perr := ParseGeminiChatFile(path, opts.HostID)
				if perr != nil {
					return nil
				}
				out.Batch.Events = append(out.Batch.Events, res.Events...)
				if sig != "" {
					_ = cursors.SetCursor(sigKey, sig)
				}
				return nil
			})
		}
	}

	// 3. OpenCode SQLite DB (safe on :ro mounts via FileSignature + WithReadOnly)
	if opts.OpenCodeDBPath != "" {
		if _, err := os.Stat(opts.OpenCodeDBPath); err == nil {
			sigKey := prefix + "sig:opencode:" + opts.OpenCodeDBPath
			sig := sqlitecopy.FileSignature(opts.OpenCodeDBPath)
			prevSig, _ := cursors.GetCursor(sigKey)
			if sig != "" && sig != prevSig {
				curKey := prefix + "opencode:" + opts.OpenCodeDBPath
				curStr, _ := cursors.GetCursor(curKey)
				sinceUnix, _ := strconv.ParseInt(curStr, 10, 64)
				res, perr := ParseOpenCodeDB(opts.OpenCodeDBPath, opts.HostID, sinceUnix)
				if perr != nil {
					out.OpenCodeErr = perr
				} else {
					out.Batch.Events = append(out.Batch.Events, res.Events...)
					if res.NewCursor != "" {
						_ = cursors.SetCursor(curKey, res.NewCursor)
					}
					_ = cursors.SetCursor(sigKey, sig)
				}
			}
		}
	}

	return out
}
