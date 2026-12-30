package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/ingest"
	"github.com/Idanbot/ai-tracker/internal/poller"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// Config configures the lightweight dev-machine collector daemon.
type Config struct {
	HubURL            string
	IngestToken       string
	HostID            string
	StateDBPath       string
	CodexDir          string
	GeminiDir         string
	OpenCodeDBPath    string
	PollInterval      time.Duration
	ReportCLIVersions bool
	VersionProbe      func(ctx context.Context, hostID string) []store.HostCLIVersion
}

// DefaultConfig resolves standard user home directories safely without hardcoding any username.
func DefaultConfig() Config {
	home, _ := os.UserHomeDir()
	hubURL := strings.TrimSpace(os.Getenv("AI_TRACKER_HUB_URL"))
	if hubURL == "" {
		hubURL = "http://127.0.0.1:8080"
	}
	hostID := strings.TrimSpace(os.Getenv("AI_TRACKER_HOST_ID"))
	if hostID == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			hostID = h
		} else {
			hostID = "devbox"
		}
	}
	return Config{
		HubURL:            strings.TrimRight(hubURL, "/"),
		IngestToken:       strings.TrimSpace(os.Getenv("HUB_INGEST_TOKEN")),
		HostID:            hostID,
		StateDBPath:       filepath.Join(home, ".local", "state", "ai-tracker-agent", "queue.db"),
		CodexDir:          filepath.Join(home, ".codex", "sessions"),
		GeminiDir:         filepath.Join(home, ".gemini"),
		OpenCodeDBPath:    filepath.Join(home, ".local", "share", "opencode", "opencode.db"),
		PollInterval:      60 * time.Second,
		ReportCLIVersions: true,
	}
}

// Daemon scans local agent logs/DBs, buffers batches offline, and flushes idempotently to hub.
type Daemon struct {
	cfg    Config
	queue  *Queue
	client *http.Client
}

// NewDaemon constructs a Daemon backed by queue.
func NewDaemon(cfg Config, queue *Queue) *Daemon {
	return &Daemon{
		cfg:    cfg,
		queue:  queue,
		client: &http.Client{Timeout: 15 * time.Second},
	}
}

// ScanAndFlush collects new local events, enqueues them in chunks (<=500 events per batch),
// and attempts to flush pending batches.
func (d *Daemon) ScanAndFlush(ctx context.Context) (flushed int, err error) {
	res := ingest.ScanLocalSources(ingest.LocalScanOptions{
		HostID:           d.cfg.HostID,
		CodexDir:         d.cfg.CodexDir,
		GeminiDir:        d.cfg.GeminiDir,
		OpenCodeDBPath:   d.cfg.OpenCodeDBPath,
		CursorPrefix:     "",
		IncludeSnapshots: true,
	}, d.queue)
	batch := res.Batch
	cliVersions := d.maybeProbeCLIVersions(ctx)
	if len(batch.Events) > 0 || len(batch.Snapshots) > 0 || len(cliVersions) > 0 {
		const maxChunk = 500
		if len(batch.Events) == 0 {
			batch.CLIVersions = cliVersions
			if enqErr := d.queue.Enqueue(batch); enqErr != nil {
				return 0, enqErr
			}
		} else {
			for i := 0; i < len(batch.Events); i += maxChunk {
				end := i + maxChunk
				if end > len(batch.Events) {
					end = len(batch.Events)
				}
				chunk := ingest.BatchResult{Events: batch.Events[i:end]}
				if i == 0 {
					if len(batch.Snapshots) > 0 {
						chunk.Snapshots = latestSnapshotsByBucket(batch.Snapshots)
					}
					if len(cliVersions) > 0 {
						chunk.CLIVersions = cliVersions
					}
				}
				if enqErr := d.queue.Enqueue(chunk); enqErr != nil {
					return 0, enqErr
				}
			}
		}
	}
	return d.flush(ctx)
}

func (d *Daemon) maybeProbeCLIVersions(ctx context.Context) []store.HostCLIVersion {
	if !d.cfg.ReportCLIVersions {
		return nil
	}
	const cursorKey = "cli_versions_last_probe"
	now := time.Now().UTC()
	if raw, err := d.queue.GetCursor(cursorKey); err == nil && raw != "" {
		if ts, perr := strconv.ParseInt(raw, 10, 64); perr == nil && now.Sub(time.Unix(ts, 0).UTC()) < 6*time.Hour {
			return nil
		}
	}
	var found []store.HostCLIVersion
	if d.cfg.VersionProbe != nil {
		found = d.cfg.VersionProbe(ctx, d.cfg.HostID)
	} else {
		found = probeLocalCLIVersions(ctx, d.cfg.HostID, now)
	}
	_ = d.queue.SetCursor(cursorKey, strconv.FormatInt(now.Unix(), 10))
	return found
}

func probeLocalCLIVersions(ctx context.Context, hostID string, now time.Time) []store.HostCLIVersion {
	specs := []struct {
		provider, bin, hint string
	}{
		{"codex", "codex", "npm i -g @openai/codex@latest"},
		{"antigravity", "agy", "update agy CLI on " + hostID},
		{"opencode", "opencode", "npm i -g opencode-ai@latest"},
		{"claude", "claude", "npm i -g @anthropic-ai/claude-code@latest"},
	}
	var out []store.HostCLIVersion
	for _, sp := range specs {
		path, err := exec.LookPath(sp.bin)
		if err != nil || path == "" {
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		cmd := exec.CommandContext(pctx, path, "--version")
		raw, _ := cmd.CombinedOutput()
		cancel()
		rawLine := strings.TrimSpace(string(raw))
		if idx := strings.IndexByte(rawLine, '\n'); idx >= 0 {
			rawLine = strings.TrimSpace(rawLine[:idx])
		}
		ver := poller.ExtractSemver(string(raw))
		if ver == "" {
			continue
		}
		prov := poller.InspectBinaryProvenance(sp.bin)
		hint := sp.hint
		if prov.Environment == "host-mise" {
			hint = "mise upgrade " + sp.bin
		}
		out = append(out, store.HostCLIVersion{
			Provider:         sp.provider,
			HostID:           hostID,
			HostRole:         "agent",
			CLIBinary:        sp.bin,
			BinaryPath:       prov.BinaryPath,
			ResolvedPath:     prov.ResolvedPath,
			Environment:      prov.Environment,
			InstallSource:    prov.InstallSource,
			RawOutput:        rawLine,
			InstalledVersion: ver,
			UpdateHint:       hint,
			ReportedAt:       now,
		})
	}
	return out
}

func latestSnapshotsByBucket(snaps []store.QuotaSnapshot) []store.QuotaSnapshot {
	latest := map[string]store.QuotaSnapshot{}
	for _, s := range snaps {
		k := s.Provider + ":" + s.BucketGroup
		if prev, ok := latest[k]; !ok || s.TS.After(prev.TS) {
			latest[k] = s
		}
	}
	out := make([]store.QuotaSnapshot, 0, len(latest))
	for _, s := range latest {
		out = append(out, s)
	}
	return out
}

func (d *Daemon) flush(ctx context.Context) (int, error) {
	endpoint := strings.TrimRight(d.cfg.HubURL, "/") + "/api/v1/ingest/events"
	flushed := 0
	for {
		items, err := d.queue.Peek(20)
		if err != nil || len(items) == 0 {
			return flushed, err
		}
		for _, item := range items {
			body, err := json.Marshal(item.Payload)
			if err != nil {
				continue
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
			if err != nil {
				return flushed, err
			}
			req.Header.Set("Content-Type", "application/json")
			if d.cfg.IngestToken != "" {
				req.Header.Set("Authorization", "Bearer "+d.cfg.IngestToken)
			}
			resp, err := d.client.Do(req)
			if err != nil {
				return flushed, err
			}
			resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return flushed, fmt.Errorf("hub returned HTTP %d", resp.StatusCode)
			}
			_ = d.queue.Delete(item.ID)
			flushed++
		}
	}
}
