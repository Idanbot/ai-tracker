package poller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

type fakeRunner struct {
	stdout []byte
	stderr []byte
	err    error
	calls  int
}

func (f *fakeRunner) Run(_ context.Context, _ string, _ ...string) ([]byte, []byte, error) {
	f.calls++
	return f.stdout, f.stderr, f.err
}

func (f *fakeRunner) RunInteractive(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, []byte, error) {
	f.calls++
	return f.stdout, f.stderr, f.err
}

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

func TestParseAgyUsageJSONAndAuthCircuitBreaker(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	raw := []byte(`{
		"command": {
			"name": "usage",
			"data": {
				"groups": [{
					"id": "gemini-flash-pro",
					"buckets": [
						{"id": "5-hour", "remaining_fraction": 0.75, "reset_time": "2026-12-20T17:00:00Z"},
						{"id": "weekly", "remaining_fraction": 0.40, "reset_time": "2026-12-25T00:00:00Z"}
					]
				}]
			}
		}
	}`)
	snaps, err := ParseAgyUsageJSON(raw, now)
	if err != nil || len(snaps) != 1 {
		t.Fatalf("parse agy failed: snaps=%+v err=%v", snaps, err)
	}
	if !snaps[0].Has5hWindow || snaps[0].Used5hPct != 25 || snaps[0].UsedWeeklyPct != 60 {
		t.Fatalf("unexpected agy snapshot: %+v", snaps[0])
	}

	// Schema drift detection
	if _, err := ParseAgyUsageJSON([]byte(`{"unexpected":true}`), now); !errors.Is(err, ErrSchemaDrift) {
		t.Fatalf("expected ErrSchemaDrift, got %v", err)
	}

	// Auth circuit breaker test via Scheduler
	s, err := store.Open(filepath.Join(t.TempDir(), "poll.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := config.DefaultConfig()
	runner := &fakeRunner{stderr: []byte("Error: not logged in"), err: errors.New("exit status 1")}
	p := &AgyPoller{Binary: "agy", Runner: runner, Clock: fixedClock{now}}
	sched := NewScheduler(s, func() *config.Config { return cfg }, []Poller{p}, fixedClock{now}, func(int) int { return 0 }, nil)

	if _, err := sched.PollOnce(context.Background(), "antigravity", false); !errors.Is(err, ErrAuthRequired) {
		t.Fatalf("expected ErrAuthRequired, got %v", err)
	}
	h, _ := s.GetProviderHealth("antigravity")
	if h.AuthOK || !h.CircuitOpen {
		t.Fatalf("expected circuit open after auth failure, got %+v", h)
	}
	// Subsequent non-manual poll must NOT invoke CLI again!
	callsBefore := runner.calls
	if _, err := sched.PollOnce(context.Background(), "antigravity", false); !errors.Is(err, ErrAuthRequired) {
		t.Fatalf("expected circuit breaker short-circuit, got %v", err)
	}
	if runner.calls != callsBefore {
		t.Fatal("circuit breaker failed: CLI was called again while circuit open")
	}
}

func TestParseCodexRateLimitsRPCAndNo5hPlan(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	rpc := []byte(`{"id":1,"result":{"server":"codex"}}
{"id":2,"result":{"planType":"plus","rateLimitsByLimitId":{"codex":{"limitId":"codex","primary":{"usedPercent":42.5,"resetsAt":1797775200,"windowDurationMins":300},"secondary":{"usedPercent":55.0,"resetsAt":1798200000,"windowDurationMins":10080}}}}}
`)
	snaps, err := ParseCodexRateLimitsRPC(rpc, now)
	if err != nil || len(snaps) != 1 {
		t.Fatalf("parse codex failed: snaps=%+v err=%v", snaps, err)
	}
	if !snaps[0].Has5hWindow || !snaps[0].HasWeeklyWindow || snaps[0].Used5hPct != 42.5 || snaps[0].UsedWeeklyPct != 55 {
		t.Fatalf("unexpected codex snapshot: %+v", snaps[0])
	}

	// Plan without 5h window (e.g. $100+ tier)
	no5hRPC := []byte(`{"id":2,"result":{"planType":"pro","rateLimitsByLimitId":{"codex":{"limitId":"codex","primary":{"usedPercent":18.0,"resetsAt":1798200000,"windowDurationMins":10080}}}}}`)
	snaps2, err := ParseCodexRateLimitsRPC(no5hRPC, now)
	if err != nil || len(snaps2) != 1 {
		t.Fatal(err)
	}
	if snaps2[0].Has5hWindow || !snaps2[0].HasWeeklyWindow || snaps2[0].UsedWeeklyPct != 18 {
		t.Fatalf("expected Has5hWindow=false for weekly-only plan, got %+v", snaps2[0])
	}
}

func TestJitterBoundsAndWakingHours(t *testing.T) {
	now := time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC)
	pc := config.PollingConfig{IntervalMinutes: 60, JitterMinMinutes: 1, JitterMaxMinutes: 13, WakingHoursOnly: true}
	active := config.HoursWindow{StartHour: 9, EndHour: 24}

	minSched := NewScheduler(nil, config.DefaultConfig, nil, fixedClock{now}, func(int) int { return 0 }, nil)
	nextMin := minSched.NextPollTime(now, pc, active, time.UTC)
	if nextMin.Hour() != 9 || nextMin.Minute() != 1 || nextMin.Day() != 21 {
		t.Fatalf("expected next day 09:01 UTC, got %v", nextMin)
	}

	maxSched := NewScheduler(nil, config.DefaultConfig, nil, fixedClock{now}, func(max int) int { return max - 1 }, nil)
	nextMax := maxSched.NextPollTime(now, pc, active, time.UTC)
	if nextMax.Hour() != 9 || nextMax.Minute() != 13 || nextMax.Day() != 21 {
		t.Fatalf("expected next day 09:13 UTC, got %v", nextMax)
	}
}

func TestVersionCheckerDetectsUpdate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"2.4.0"}`))
	}))
	defer srv.Close()

	s, err := store.Open(filepath.Join(t.TempDir(), "ver.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var alerted string
	vc := &VersionChecker{
		Store:      s,
		Runner:     &fakeRunner{stdout: []byte("codex-cli 2.1.0\n")},
		HTTPClient: srv.Client(),
		Clock:      fixedClock{time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)},
		NPMBaseURL: srv.URL,
		HostID:     "homelab",
		HostRole:   "hub",
		OnUpdate: func(provider, installed, latest string) {
			alerted = provider + ":" + installed + "->" + latest
		},
	}
	if err := vc.CheckProvider(context.Background(), "codex", config.ProviderConf{
		Enabled: true, CLIBinary: "codex", NPMPackage: "@openai/codex",
	}); err != nil {
		t.Fatal(err)
	}
	if alerted != "codex:2.1.0->2.4.0" {
		t.Fatalf("expected update alert, got %q", alerted)
	}

	// Verify per-machine tracking across hub + remote agent host.
	_ = s.UpsertHostCLIVersion(store.HostCLIVersion{
		Provider:         "codex",
		HostID:           "t420",
		HostRole:         "agent",
		CLIBinary:        "codex",
		InstalledVersion: "2.0.5",
		UpdateHint:       "npm i -g @openai/codex@latest",
		ReportedAt:       time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC),
	})
	var hostAlerts []string
	vc2 := &VersionChecker{
		Store:      s,
		Runner:     &fakeRunner{stdout: []byte("codex-cli 2.4.0\n")},
		HTTPClient: srv.Client(),
		Clock:      fixedClock{time.Date(2026, 12, 20, 13, 0, 0, 0, time.UTC)},
		NPMBaseURL: srv.URL,
		HostID:     "homelab",
		HostRole:   "hub",
		OnHostUpdate: func(provider, hostID, hostRole, installed, latest, updateHint string) {
			hostAlerts = append(hostAlerts, hostID+"("+hostRole+"):"+installed+"->"+latest)
		},
	}
	if err := vc2.CheckProvider(context.Background(), "codex", config.ProviderConf{
		Enabled: true, CLIBinary: "codex", NPMPackage: "@openai/codex",
	}); err != nil {
		t.Fatal(err)
	}
	if len(hostAlerts) != 1 || hostAlerts[0] != "t420(agent):2.0.5->2.4.0" {
		t.Fatalf("expected only outdated remote host t420 alerted, got %+v", hostAlerts)
	}
	hAfter, _ := s.GetProviderHealth("codex")
	if !hAfter.UpdateAvailable || hAfter.CheckedHostID != "homelab" {
		t.Fatalf("expected UpdateAvailable=true (from remote host) and CheckedHostID=homelab, got %+v", hAfter)
	}
}

func TestNextVersionCheckDelayBounds(t *testing.T) {
	pc := config.PollingConfig{
		JitterMinMinutes:          1,
		JitterMaxMinutes:          13,
		VersionCheckIntervalHours: 24,
	}
	minSched := NewScheduler(nil, config.DefaultConfig, nil, nil, func(int) int { return 0 }, nil)
	if got, want := minSched.NextVersionCheckDelay(pc), 24*time.Hour+1*time.Minute; got != want {
		t.Fatalf("min NextVersionCheckDelay = %v, want %v", got, want)
	}
	if got, want := minSched.InitialJitterDelay(pc), 1*time.Minute; got != want {
		t.Fatalf("min InitialJitterDelay = %v, want %v", got, want)
	}

	maxSched := NewScheduler(nil, config.DefaultConfig, nil, nil, func(max int) int { return max - 1 }, nil)
	if got, want := maxSched.NextVersionCheckDelay(pc), 24*time.Hour+13*time.Minute; got != want {
		t.Fatalf("max NextVersionCheckDelay = %v, want %v", got, want)
	}
}

func TestParseRealAgy161AndCodex0179Schemas(t *testing.T) {
	now := time.Date(2026, 12, 20, 19, 0, 0, 0, time.UTC)

	realAgy := []byte(`{"command":{"name":"usage","data":{"groups":[
		{"name":"Gemini Models","buckets":[
			{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.9328,"reset_time":"2026-12-27T15:35:50Z"},
			{"id":"gemini-5h","window":"5h","remaining_fraction":0.74,"reset_time":"2026-12-20T20:35:50Z"}
		]},
		{"name":"Claude and GPT models","buckets":[
			{"id":"thirdparty-weekly","window":"weekly","remaining_fraction":1.0,"reset_time":""},
			{"id":"thirdparty-5h","window":"5h","remaining_fraction":1.0,"reset_time":""}
		]}
	]}}}`)
	agySnaps, err := ParseAgyUsageJSON(realAgy, now)
	if err != nil || len(agySnaps) != 2 {
		t.Fatalf("expected 2 real agy snaps, got %+v err=%v", agySnaps, err)
	}
	if agySnaps[0].BucketGroup != "gemini-models" || !agySnaps[0].Has5hWindow || !agySnaps[0].HasWeeklyWindow {
		t.Fatalf("unexpected gemini group: %+v", agySnaps[0])
	}
	if agySnaps[0].Used5hPct < 25.9 || agySnaps[0].Used5hPct > 26.1 {
		t.Fatalf("expected ~26%% used 5h, got %v", agySnaps[0].Used5hPct)
	}
	if agySnaps[1].BucketGroup != "claude-and-gpt-models" || agySnaps[1].Reset5hAt != nil {
		t.Fatalf("unexpected empty reset_time handling: %+v", agySnaps[1])
	}

	realCodex := []byte(`{"id":1,"result":{"codexHome":"/home/user/.codex"}}
{"id":2,"result":{"rateLimitsByLimitId":{"codex":{"limitId":"codex","planType":"plus","primary":{"usedPercent":0,"windowDurationMins":300,"resetsAt":1797811284},"secondary":{"usedPercent":44,"windowDurationMins":10080,"resetsAt":1798323914}}},"rateLimitResetCredits":{"availableCount":1,"credits":[{"title":"Full reset (Weekly + 5 hr)","status":"available","expiresAt":1798264543}]}}}`)
	codexSnaps, err := ParseCodexRateLimitsRPC(realCodex, now)
	if err != nil || len(codexSnaps) != 1 {
		t.Fatalf("expected 1 real codex snap, got %+v err=%v", codexSnaps, err)
	}
	cs := codexSnaps[0]
	if cs.PlanType != "plus" || cs.UsedWeeklyPct != 44 || cs.ResetCreditsCount != 1 {
		t.Fatalf("unexpected codex snap: %+v", cs)
	}
	if cs.ResetCreditsSummary != "Full reset (Weekly + 5 hr), expires 2026-12-26" {
		t.Fatalf("unexpected reset credit summary: %q", cs.ResetCreditsSummary)
	}
}

func TestOpenCodeOfficialUsageAPIAndAuthError(t *testing.T) {
	now := time.Date(2026, 12, 20, 19, 30, 0, 0, time.UTC)
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"usage":{"rolling":{"status":"ok","percent":19.5,"resetsAt":"2026-12-20T22:15:36.000Z"},"weekly":{"status":"ok","percent":29.7,"resetsAt":"2026-12-21T00:00:00.000Z"},"monthly":{"status":"ok","percent":44,"resetsAt":"2027-01-05T19:46:54.000Z"}}}`))
		case "/unauth":
			w.WriteHeader(http.StatusUnauthorized)
		case "/bad":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"unexpected":true}`))
		}
	}))
	defer srv.Close()

	p := &OpenCodePoller{
		APIKey:     func() string { return "oc-test-key" },
		UsageURL:   srv.URL + "/ok",
		HTTPClient: srv.Client(),
		Clock:      fixedClock{now},
	}
	snaps, err := p.Poll(context.Background())
	if err != nil || len(snaps) != 1 {
		t.Fatalf("expected 1 opencode snap, got %+v err=%v", snaps, err)
	}
	if gotAuth != "Bearer oc-test-key" {
		t.Fatalf("expected Bearer auth header, got %q", gotAuth)
	}
	s := snaps[0]
	if s.Source != "official_poll" || s.BucketGroup != "opencode-go" || !s.Has5hWindow || !s.HasWeeklyWindow || !s.HasMonthlyWindow {
		t.Fatalf("unexpected snap metadata: %+v", s)
	}
	if s.Used5hPct != 19.5 || s.UsedWeeklyPct != 29.7 || s.UsedMonthlyPct != 44 {
		t.Fatalf("unexpected snap percentages: %+v", s)
	}
	if s.ResetMonthlyAt == nil || s.ResetMonthlyAt.Format("2006-01-02") != "2027-01-05" {
		t.Fatalf("unexpected monthly reset: %v", s.ResetMonthlyAt)
	}

	// 401 triggers ErrAuthRequired for circuit breaker
	p.UsageURL = srv.URL + "/unauth"
	if _, err := p.Poll(context.Background()); !errors.Is(err, ErrAuthRequired) {
		t.Fatalf("expected ErrAuthRequired on 401, got %v", err)
	}

	// Missing usage object triggers ErrSchemaDrift
	p.UsageURL = srv.URL + "/bad"
	if _, err := p.Poll(context.Background()); !errors.Is(err, ErrSchemaDrift) {
		t.Fatalf("expected ErrSchemaDrift on unexpected payload, got %v", err)
	}
}

func TestNextMondayAndMonthlyReset(t *testing.T) {
	// 2026-12-20 is Sunday -> next Monday is 2026-12-21 00:00 UTC.
	sun := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	if got := NextMondayUTC(sun); got != time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC) {
		t.Fatalf("unexpected next Monday: %v", got)
	}
	if got := NextMonthlyResetUTC(sun, 5); got != time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC) {
		t.Fatalf("unexpected next monthly reset: %v", got)
	}
}

func TestParseCodexAccountUsageRPC(t *testing.T) {
	now := time.Date(2026, 12, 20, 20, 0, 0, 0, time.UTC)
	rpc := []byte(`{"id":1,"result":{"server":"codex"}}
{"id":2,"result":{"summary":{"lifetimeTokens":9727270017,"peakDailyTokens":260321342,"longestRunningTurnSec":30782,"currentStreakDays":4,"longestStreakDays":43},"dailyUsageBuckets":[{"startDate":"2025-12-21","tokens":11140385},{"startDate":"2026-12-19","tokens":0},{"startDate":"2026-12-20","tokens":25254149}],"threadUsage":null}}`)

	sum, daily, err := ParseCodexAccountUsageRPC(rpc, now)
	if err != nil {
		t.Fatal(err)
	}
	if sum == nil || sum.LifetimeTokens != 9727270017 || sum.PeakDailyTokens != 260321342 || sum.LongestTurnSec != 30782 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	if sum.CurrentStreakDays != 4 || sum.LongestStreakDays != 43 {
		t.Fatalf("unexpected streaks: %+v", sum)
	}
	if sum.EarliestDate != "2025-12-21" || sum.LatestDate != "2026-12-20" || sum.ActiveDays != 2 {
		t.Fatalf("unexpected active date bounds: %+v", sum)
	}
	if len(daily) != 3 || daily[0].Date != "2025-12-21" || daily[2].Tokens != 25254149 {
		t.Fatalf("unexpected daily buckets: %+v", daily)
	}

	// Schema drift when summary missing
	if _, _, err := ParseCodexAccountUsageRPC([]byte(`{"id":2,"result":{}}`), now); !errors.Is(err, ErrSchemaDrift) {
		t.Fatalf("expected ErrSchemaDrift, got %v", err)
	}
}

func TestPerProviderPollOverrideAndReschedule(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	cfg := config.DefaultConfig()
	cfg.Polling.IntervalMinutes = 60
	cfg.Polling.JitterMinMinutes = 0
	cfg.Polling.JitterMaxMinutes = 0
	cfg.Polling.WakingHoursOnly = false
	pc := cfg.Providers["codex"]
	pc.PollIntervalMinutes = 15
	cfg.Providers["codex"] = pc

	if eff := EffectivePollingConfig(cfg, "codex"); eff.IntervalMinutes != 15 {
		t.Fatalf("expected codex override 15m, got %d", eff.IntervalMinutes)
	}
	if eff := EffectivePollingConfig(cfg, "antigravity"); eff.IntervalMinutes != 60 {
		t.Fatalf("expected antigravity inherit 60m, got %d", eff.IntervalMinutes)
	}

	runner := &fakeRunner{}
	p := &AgyPoller{Binary: "agy", Runner: runner, Clock: fixedClock{now}}
	sched := NewScheduler(nil, func() *config.Config { return cfg }, []Poller{p}, fixedClock{now}, func(int) int { return 0 }, nil)
	sched.Reschedule()
	due := sched.NextPollTimes()["antigravity"]
	if due != now.Add(60*time.Minute) {
		t.Fatalf("expected initial due +60m (%v), got %v", now.Add(60*time.Minute), due)
	}

	// Shorten antigravity override to 10m -> Reschedule pulls nextDue forward immediately.
	ag := cfg.Providers["antigravity"]
	ag.PollIntervalMinutes = 10
	cfg.Providers["antigravity"] = ag
	sched.Reschedule()
	due2 := sched.NextPollTimes()["antigravity"]
	if due2 != now.Add(10*time.Minute) {
		t.Fatalf("expected shortened due +10m (%v), got %v", now.Add(10*time.Minute), due2)
	}
}

type staticSnapPoller struct {
	provider string
	snaps    []store.QuotaSnapshot
}

func (p staticSnapPoller) Provider() string { return p.provider }
func (p staticSnapPoller) Poll(context.Context) ([]store.QuotaSnapshot, error) {
	return p.snaps, nil
}

func TestTickPreservesPostResetPollAndIgnoresIdle5h(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "sched.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	cfg := config.DefaultConfig()
	cfg.Polling.IntervalMinutes = 60
	cfg.Polling.JitterMinMinutes = 0
	cfg.Polling.JitterMaxMinutes = 0
	cfg.Polling.PostResetDelayMinMinutes = 3
	cfg.Polling.PostResetDelayMaxMinutes = 3
	cfg.Polling.WakingHoursOnly = false

	activeReset := now.Add(20 * time.Minute)
	idleReset := now.Add(15 * time.Minute)
	pActive := staticSnapPoller{
		provider: "codex",
		snaps: []store.QuotaSnapshot{{
			TS: now, Provider: "codex", BucketGroup: "codex", Source: "official_poll",
			Has5hWindow: true, Used5hPct: 55, Reset5hAt: &activeReset,
		}},
	}
	pIdle := staticSnapPoller{
		provider: "opencode",
		snaps: []store.QuotaSnapshot{{
			TS: now, Provider: "opencode", BucketGroup: "opencode-go", Source: "official_poll",
			Has5hWindow: true, Used5hPct: 0, Reset5hAt: &idleReset,
		}},
	}

	sched := NewScheduler(s, func() *config.Config { return cfg }, []Poller{pActive, pIdle}, fixedClock{now}, func(int) int { return 0 }, nil)
	sched.Tick(context.Background())

	dues := sched.NextPollTimes()
	wantActive := activeReset.Add(3 * time.Minute)
	if !dues["codex"].Equal(wantActive) {
		t.Fatalf("expected codex post-reset due %v preserved, got %v", wantActive, dues["codex"])
	}
	wantIdle := now.Add(60 * time.Minute)
	if !dues["opencode"].Equal(wantIdle) {
		t.Fatalf("expected idle opencode 5h reset ignored (due %v), got %v", wantIdle, dues["opencode"])
	}
}

func TestBuildUpgradeCommandsAndVersionSourceURL(t *testing.T) {
	codexPC := config.ProviderConf{
		Enabled:    true,
		CLIBinary:  "codex",
		NPMPackage: "@openai/codex",
	}
	if got := VersionSourceURL(codexPC); got != "https://registry.npmjs.org/@openai/codex/latest" {
		t.Fatalf("unexpected npm VersionSourceURL: %q", got)
	}
	agyPC := config.ProviderConf{
		Enabled:     true,
		CLIBinary:   "agy",
		ReleasesURL: "https://example.invalid/releases.json",
	}
	if got := VersionSourceURL(agyPC); got != "https://example.invalid/releases.json" {
		t.Fatalf("unexpected releases VersionSourceURL: %q", got)
	}

	// docker-bind-mount with mise path produces mise upgrade + docker compose force-recreate
	bindCmds := BuildUpgradeCommands(
		"codex", "homelab-hub", "hub", "docker-bind-mount",
		"/usr/local/bin/codex", "/home/dev/.local/share/mise/installs/codex/0.179.0/bin/codex", codexPC,
	)
	if len(bindCmds) != 2 {
		t.Fatalf("expected 2 commands for docker-bind-mount, got %+v", bindCmds)
	}
	if bindCmds[0].Command != "mise upgrade codex" || !strings.Contains(bindCmds[0].Note, "docker-compose.override.yml") {
		t.Fatalf("unexpected first bind-mount command: %+v", bindCmds[0])
	}
	if !strings.Contains(bindCmds[1].Command, "--env-file .env") || !strings.Contains(bindCmds[1].Command, "--force-recreate hub") {
		t.Fatalf("expected --env-file .env and --force-recreate hub command, got %+v", bindCmds[1])
	}

	// docker-image produces build --no-cache with --env-file .env
	imgCmds := BuildUpgradeCommands("codex", "homelab-hub", "hub", "docker-image", "/usr/local/bin/codex", "/usr/local/bin/codex", codexPC)
	if len(imgCmds) != 1 || !strings.Contains(imgCmds[0].Command, "--env-file .env") || !strings.Contains(imgCmds[0].Command, "build --no-cache hub") {
		t.Fatalf("unexpected docker-image commands: %+v", imgCmds)
	}

	// host-mise produces mise upgrade + mise use -g
	miseCmds := BuildUpgradeCommands("codex", "t420", "agent", "host-mise", "/home/dev/.local/share/mise/shims/codex", "/home/dev/.local/share/mise/installs/codex/0.180.0/bin/codex", codexPC)
	if len(miseCmds) != 2 || miseCmds[0].Command != "mise upgrade codex" || miseCmds[1].Command != "mise use -g codex@latest" {
		t.Fatalf("unexpected host-mise commands: %+v", miseCmds)
	}

	// host-npm produces npm i -g
	npmCmds := BuildUpgradeCommands("codex", "t14", "agent", "host-npm", "/usr/bin/codex", "/usr/lib/node_modules/@openai/codex/bin/codex", codexPC)
	if len(npmCmds) != 1 || npmCmds[0].Command != "npm i -g @openai/codex@latest" {
		t.Fatalf("unexpected host-npm commands: %+v", npmCmds)
	}

	// mountinfo escape decoding
	if got := unescapeMountInfoField(`/home/my\040user/codex`); got != "/home/my user/codex" {
		t.Fatalf("unexpected unescaped mountinfo field: %q", got)
	}

	// Verify CheckProvider stores RawOutput on host_cli_versions
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"0.180.0"}`))
	}))
	defer srv.Close()
	s, err := store.Open(filepath.Join(t.TempDir(), "prov.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	vc := &VersionChecker{
		Store:      s,
		Runner:     &fakeRunner{stdout: []byte("codex-cli 0.179.0\nextra line\n")},
		HTTPClient: srv.Client(),
		Clock:      fixedClock{time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)},
		NPMBaseURL: srv.URL,
		HostID:     "homelab",
		HostRole:   "hub",
	}
	if err := vc.CheckProvider(context.Background(), "codex", codexPC); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListHostCLIVersions("codex")
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected 1 host_cli_versions row, got %+v err=%v", rows, err)
	}
	if rows[0].RawOutput != "codex-cli 0.179.0" || rows[0].InstalledVersion != "0.179.0" || rows[0].UpdateHint == "" {
		t.Fatalf("unexpected stored host_cli_versions provenance: %+v", rows[0])
	}
}

func TestPollOnceMissingCLIGracefulPassiveMode(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "passive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := config.DefaultConfig()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	missingErr := &exec.Error{Name: "codex", Err: exec.ErrNotFound}

	var onEventCalls int
	sc := NewScheduler(
		s,
		func() *config.Config { return cfg },
		[]Poller{
			&CodexPoller{Binary: "codex", Runner: &fakeRunner{err: missingErr}, Clock: fixedClock{now}},
			&AgyPoller{Binary: "agy", Runner: &fakeRunner{err: &exec.Error{Name: "agy", Err: exec.ErrNotFound}}, Clock: fixedClock{now}},
		},
		fixedClock{now},
		func(int) int { return 0 },
		func(_ string, _ analytics.ReconciliationResult, _ store.ProviderHealth) {
			onEventCalls++
		},
	)

	// First scheduled poll records an info log (not error), leaves auth OK & circuit closed.
	if _, err := sc.PollOnce(context.Background(), "codex", false); !errors.Is(err, ErrCLINotInstalled) {
		t.Fatalf("expected ErrCLINotInstalled for missing codex binary, got %v", err)
	}
	if _, err := sc.PollOnce(context.Background(), "antigravity", false); !errors.Is(err, ErrCLINotInstalled) {
		t.Fatalf("expected ErrCLINotInstalled for missing agy binary, got %v", err)
	}
	if onEventCalls != 0 {
		t.Fatalf("expected no alert event callback for missing CLI passive mode, got %d", onEventCalls)
	}

	h, err := s.GetProviderHealth("codex")
	if err != nil {
		t.Fatal(err)
	}
	if !h.AuthOK || h.CircuitOpen {
		t.Fatalf("expected AuthOK=true and CircuitOpen=false in passive mode, got %+v", h)
	}

	// Second scheduled poll deduplicates the info log so CLI-less servers never spam activity_logs.
	if _, err := sc.PollOnce(context.Background(), "codex", false); !errors.Is(err, ErrCLINotInstalled) {
		t.Fatalf("expected ErrCLINotInstalled on repeat poll, got %v", err)
	}
	logs, err := s.ListActivityLogs(20, "all", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].Level != "info" {
		t.Fatalf("expected exactly 1 deduplicated info log for codex, got %+v", logs)
	}
}
