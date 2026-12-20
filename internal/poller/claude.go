package poller

import (
	"context"

	"github.com/Idanbot/ai-tracker/internal/store"
)

// ClaudePoller is a future-ready placeholder for Claude CLI integration (disabled by default).
type ClaudePoller struct{}

func (ClaudePoller) Provider() string { return "claude" }

func (ClaudePoller) Poll(_ context.Context) ([]store.QuotaSnapshot, error) {
	return nil, nil
}
