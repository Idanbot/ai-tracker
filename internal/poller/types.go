package poller

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

// ErrAuthRequired signals that a CLI requires interactive re-authentication.
// The scheduler immediately opens the provider's circuit breaker so it never loops on expired auth.
var ErrAuthRequired = errors.New("provider authentication required")

// ErrSchemaDrift signals that an official CLI returned unexpected/malformed JSON.
var ErrSchemaDrift = errors.New("provider output schema drift detected")

// ErrCLINotInstalled signals that an optional provider CLI binary is not present on this host.
// The scheduler treats this as passive/manual-calibration mode rather than a recurring hard error.
var ErrCLINotInstalled = errors.New("provider CLI binary not installed")

// Poller fetches quota snapshots for a single provider.
type Poller interface {
	Provider() string
	Poll(ctx context.Context) ([]store.QuotaSnapshot, error)
}

// AccountUsagePoller is optionally implemented by pollers that can also read
// account-wide lifetime and daily token totals via official RPC.
type AccountUsagePoller interface {
	PollAccountUsage(ctx context.Context) (*store.ProviderAccountSummary, []store.ProviderDailyTotal, error)
}

// CommandRunner abstracts subprocess execution for deterministic unit tests.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) (stdout []byte, stderr []byte, err error)
	RunInteractive(ctx context.Context, stdinPayload []byte, name string, args ...string) (stdout []byte, stderr []byte, err error)
}

// ExecRunner executes real system CLI binaries safely.
type ExecRunner struct{}

// Run executes a CLI command and captures stdout/stderr.
func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return outBuf.Bytes(), errBuf.Bytes(), err
}

// RunInteractive keeps stdin open while reading stdout line-by-line until a JSON-RPC
// response for id=2 arrives (or EOF / context timeout), then terminates the child cleanly.
func (ExecRunner) RunInteractive(ctx context.Context, stdinPayload []byte, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, nil, err
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, nil, err
	}
	if _, err := stdin.Write(stdinPayload); err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errBuf.Bytes(), err
	}

	var outBuf bytes.Buffer
	gotTarget := false
	lineCh := make(chan []byte, 16)
	readErrCh := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			cp := append([]byte(nil), scanner.Bytes()...)
			lineCh <- cp
		}
		readErrCh <- scanner.Err()
		close(lineCh)
	}()

loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case line, ok := <-lineCh:
			if !ok {
				break loop
			}
			outBuf.Write(line)
			outBuf.WriteByte('\n')
			trimmed := bytes.TrimSpace(line)
			if bytes.Contains(trimmed, []byte(`"id":2`)) || bytes.Contains(trimmed, []byte(`"id": 2`)) {
				gotTarget = true
				break loop
			}
		}
	}

	_ = stdin.Close()
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if gotTarget {
		return outBuf.Bytes(), errBuf.Bytes(), nil
	}
	if waitErr != nil && outBuf.Len() == 0 {
		return outBuf.Bytes(), errBuf.Bytes(), waitErr
	}
	if ctx.Err() != nil && outBuf.Len() == 0 {
		return outBuf.Bytes(), errBuf.Bytes(), ctx.Err()
	}
	select {
	case rerr := <-readErrCh:
		if rerr != nil && outBuf.Len() == 0 {
			return outBuf.Bytes(), errBuf.Bytes(), rerr
		}
	default:
	}
	return outBuf.Bytes(), errBuf.Bytes(), nil
}

// Clock abstracts time.Now for unit tests.
type Clock interface {
	Now() time.Time
}

// RealClock returns real UTC time.
type RealClock struct{}

// Now returns time.Now().UTC().
func (RealClock) Now() time.Time { return time.Now().UTC() }

func looksLikeAuthError(stdout, stderr []byte, err error) bool {
	msg := strings.ToLower(string(stdout) + "\n" + string(stderr))
	if err != nil {
		msg += "\n" + strings.ToLower(err.Error())
	}
	for _, needle := range []string{
		"not logged in",
		"login required",
		"please log in",
		"unauthenticated",
		"unauthorized",
		"authentication required",
		"auth required",
		"token expired",
		"invalid credentials",
		"401",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func isNotFoundErr(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist)
}

// ReadCloser helper to avoid unused import issues in callers.
var _ = io.EOF

// FormatPollError wraps err with context for provider_health logging.
func FormatPollError(provider string, err error) string {
	return fmt.Sprintf("%s poll error: %v", provider, err)
}
