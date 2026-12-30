package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/Idanbot/ai-tracker/internal/store"
)

// BatchResult bundles parsed usage events, optional quota snapshots, and optional host CLI versions.
type BatchResult struct {
	Events      []store.UsageEvent     `json:"events"`
	Snapshots   []store.QuotaSnapshot  `json:"snapshots"`
	CLIVersions []store.HostCLIVersion `json:"cli_versions,omitempty"`
	SchemaDrift bool                   `json:"schema_drift,omitempty"`
	DriftDetail string                 `json:"drift_detail,omitempty"`
	NewCursor   string                 `json:"new_cursor,omitempty"`
}

func stableID(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

func normalizeModel(m string) string {
	m = strings.TrimSpace(m)
	if m == "" {
		return "default"
	}
	return m
}

func normalizeEffort(e string) string {
	e = strings.ToLower(strings.TrimSpace(e))
	if e == "" {
		return "default"
	}
	return e
}

func int64FromAny(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		var n int64
		_, _ = fmt.Sscanf(strings.TrimSpace(x), "%d", &n)
		return n
	default:
		return 0
	}
}
