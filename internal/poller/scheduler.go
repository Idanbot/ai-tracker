package poller

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// RandIntFunc returns a uniform random integer in [0, max) (max > 0).
type RandIntFunc func(max int) int

func cryptoRandInt(max int) int {
	if max <= 1 {
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0
	}
	return int(n.Int64())
}

// EventCallback is invoked after poll completion or circuit-breaker / drift events so alerts can fire.
type EventCallback func(provider string, rec analytics.ReconciliationResult, health store.ProviderHealth)

// Scheduler manages jittered waking-hours polling, post-reset verification polls,
// auth circuit breakers, and manual rate-limited polls.
type Scheduler struct {
	mu           sync.Mutex
	store        *store.Store
	getConfig    func() *config.Config
	pollers      map[string]Poller
	clock        Clock
	randInt      RandIntFunc
	onEvent      EventCallback
	lastManual   map[string]time.Time
	manualMinGap time.Duration
	nextDue      map[string]time.Time
}

// NewScheduler creates a jittered Scheduler.
func NewScheduler(s *store.Store, getConfig func() *config.Config, pollers []Poller, clock Clock, randInt RandIntFunc, onEvent EventCallback) *Scheduler {
	if clock == nil {
		clock = RealClock{}
	}
	if randInt == nil {
		randInt = cryptoRandInt
	}
	pm := make(map[string]Poller, len(pollers))
	for _, p := range pollers {
		pm[p.Provider()] = p
	}
	return &Scheduler{
		store:        s,
		getConfig:    getConfig,
		pollers:      pm,
		clock:        clock,
		randInt:      randInt,
		onEvent:      onEvent,
		lastManual:   map[string]time.Time{},
		manualMinGap: 60 * time.Second,
		nextDue:      map[string]time.Time{},
	}
}

// EffectivePollingConfig returns cfg.Polling with any per-provider poll_interval_minutes override applied.
func EffectivePollingConfig(cfg *config.Config, provider string) config.PollingConfig {
	pc := cfg.Polling
	if prov, ok := cfg.Providers[provider]; ok && prov.PollIntervalMinutes > 0 {
		pc.IntervalMinutes = prov.PollIntervalMinutes
	}
	return pc
}

// NextPollTime returns the next poll time: now + interval + uniform jitter in [jitterMin, jitterMax].
// If wakingHoursOnly is true and the computed time falls outside activeHours, it advances to the
// start of the next active window plus jitter so polls never fire on :00.
func (sc *Scheduler) NextPollTime(now time.Time, pc config.PollingConfig, active config.HoursWindow, loc *time.Location) time.Time {
	jitter := sc.jitterDuration(pc.JitterMinMinutes, pc.JitterMaxMinutes)
	base := now.Add(time.Duration(pc.IntervalMinutes) * time.Minute)
	next := base.Add(jitter)
	if pc.WakingHoursOnly && !active.Contains(next, loc) {
		lt := next.In(loc)
		cand := time.Date(lt.Year(), lt.Month(), lt.Day(), active.StartHour, 0, 0, 0, loc)
		if !cand.After(lt) {
			cand = cand.AddDate(0, 0, 1)
		}
		next = cand.Add(jitter).UTC()
	}
	return next.UTC()
}

// PostResetPollTime schedules a single verification poll 2–5 min (configured) after resetAt.
func (sc *Scheduler) PostResetPollTime(resetAt time.Time, pc config.PollingConfig) time.Time {
	return resetAt.Add(sc.jitterDuration(pc.PostResetDelayMinMinutes, pc.PostResetDelayMaxMinutes)).UTC()
}

// InitialJitterDelay returns a randomized delay within [JitterMinMinutes, JitterMaxMinutes].
func (sc *Scheduler) InitialJitterDelay(pc config.PollingConfig) time.Duration {
	return sc.jitterDuration(pc.JitterMinMinutes, pc.JitterMaxMinutes)
}

// NextVersionCheckDelay returns VersionCheckIntervalHours plus randomized jitter in [JitterMinMinutes, JitterMaxMinutes].
func (sc *Scheduler) NextVersionCheckDelay(pc config.PollingConfig) time.Duration {
	hours := pc.VersionCheckIntervalHours
	if hours <= 0 {
		hours = 24
	}
	return time.Duration(hours)*time.Hour + sc.jitterDuration(pc.JitterMinMinutes, pc.JitterMaxMinutes)
}

func (sc *Scheduler) jitterDuration(minMins, maxMins int) time.Duration {
	if maxMins <= minMins {
		return time.Duration(minMins) * time.Minute
	}
	spanSec := (maxMins - minMins) * 60
	return time.Duration(minMins)*time.Minute + time.Duration(sc.randInt(spanSec+1))*time.Second
}

// PollOnce runs a single poll for provider, enforcing the auth circuit breaker,
// running reconciliation/external drift attribution, and persisting health state.
func (sc *Scheduler) PollOnce(ctx context.Context, provider string, manual bool) ([]store.QuotaSnapshot, error) {
	p, ok := sc.pollers[provider]
	if !ok {
		return nil, errors.New("unknown provider: " + provider)
	}
	cfg := sc.getConfig()
	if pc, exists := cfg.Providers[provider]; !exists || !pc.Enabled {
		return nil, errors.New("provider disabled: " + provider)
	}

	now := sc.clock.Now().UTC()
	if manual {
		sc.mu.Lock()
		last := sc.lastManual[provider]
		if !last.IsZero() && now.Sub(last) < sc.manualMinGap {
			sc.mu.Unlock()
			return nil, errors.New("rate limited: wait 60s between manual polls")
		}
		sc.lastManual[provider] = now
		sc.mu.Unlock()
	}

	health, err := sc.store.GetProviderHealth(provider)
	if err != nil {
		return nil, err
	}
	if health.CircuitOpen && !manual {
		return nil, ErrAuthRequired
	}
	health.LastPollAt = &now

	snaps, pollErr := p.Poll(ctx)
	if pollErr != nil {
		prevErr := health.LastError
		health.LastError = pollErr.Error()
		level := "error"
		summary := fmt.Sprintf("Quota poll failed for %s", provider)
		skipLog := false
		switch {
		case errors.Is(pollErr, ErrCLINotInstalled):
			health.AuthOK = true
			health.CircuitOpen = false
			level = "info"
			summary = fmt.Sprintf("CLI poller unavailable for %s (passive mode)", provider)
			skipLog = !manual && prevErr == health.LastError
		case errors.Is(pollErr, ErrAuthRequired):
			health.AuthOK = false
			health.CircuitOpen = true
			summary = fmt.Sprintf("Auth circuit breaker opened for %s", provider)
		case errors.Is(pollErr, ErrSchemaDrift):
			health.SchemaDriftDetected = true
			level = "warn"
			summary = fmt.Sprintf("CLI output schema drift detected for %s", provider)
		}
		_ = sc.store.UpsertProviderHealth(health)
		if !skipLog {
			_ = sc.store.InsertActivityLog(store.ActivityLog{
				TS:       now,
				Level:    level,
				Provider: provider,
				Source:   "poller",
				Summary:  summary,
				Details:  pollErr.Error(),
			})
		}
		if sc.onEvent != nil && !errors.Is(pollErr, ErrCLINotInstalled) {
			sc.onEvent(provider, analytics.ReconciliationResult{}, health)
		}
		return nil, pollErr
	}

	health.AuthOK = true
	health.CircuitOpen = false
	health.SchemaDriftDetected = false
	health.LastError = ""
	health.LastSuccessAt = &now
	_ = sc.store.UpsertProviderHealth(health)
	_ = sc.store.InsertActivityLog(store.ActivityLog{
		TS:       now,
		Level:    "info",
		Provider: provider,
		Source:   "poller",
		Summary:  fmt.Sprintf("Polled %d quota bucket(s) for %s", len(snaps), provider),
		Details:  fmt.Sprintf("manual=%v", manual),
	})

	var combined analytics.ReconciliationResult
	for _, snap := range snaps {
		if snap.TS.IsZero() {
			snap.TS = now
		}
		prev, _ := sc.store.LatestQuotaSnapshot(snap.Provider, snap.BucketGroup)
		if _, err := sc.store.InsertQuotaSnapshot(snap); err != nil {
			return snaps, err
		}
		if rec, err := analytics.ReconcileSnapshot(sc.store, prev, snap); err == nil {
			combined.External5hDeltaPct += rec.External5hDeltaPct
			combined.ExternalWeeklyDeltaPct += rec.ExternalWeeklyDeltaPct
			combined.UpdatedWeights = combined.UpdatedWeights || rec.UpdatedWeights
			combined.UpdatedWindowRatio = combined.UpdatedWindowRatio || rec.UpdatedWindowRatio
			combined.FiveHourResetDetected = combined.FiveHourResetDetected || rec.FiveHourResetDetected
			combined.WeeklyResetDetected = combined.WeeklyResetDetected || rec.WeeklyResetDetected
			combined.MonthlyResetDetected = combined.MonthlyResetDetected || rec.MonthlyResetDetected
			if rec.Prev5hUsedPct > combined.Prev5hUsedPct {
				combined.Prev5hUsedPct = rec.Prev5hUsedPct
			}
			if rec.PrevWeeklyUsedPct > combined.PrevWeeklyUsedPct {
				combined.PrevWeeklyUsedPct = rec.PrevWeeklyUsedPct
			}
			combined.BucketEvents = append(combined.BucketEvents, rec.BucketEvents...)
			combined.SpecialResets = append(combined.SpecialResets, rec.SpecialResets...)
		}
		// Schedule a verification poll shortly after the earliest upcoming reset.
		sc.maybeSchedulePostReset(provider, snap, now, EffectivePollingConfig(cfg, provider))
	}

	if sc.onEvent != nil {
		sc.onEvent(provider, combined, health)
	}

	if aup, ok := p.(AccountUsagePoller); ok {
		sum, daily, aerr := aup.PollAccountUsage(ctx)
		if aerr != nil {
			_ = sc.store.InsertActivityLog(store.ActivityLog{
				TS:       now,
				Level:    "warn",
				Provider: provider,
				Source:   "poller",
				Summary:  fmt.Sprintf("Account-wide usage history poll failed for %s", provider),
				Details:  aerr.Error(),
			})
		} else {
			if sum != nil {
				_ = sc.store.UpsertProviderAccountSummary(*sum)
			}
			if len(daily) > 0 {
				_ = sc.store.UpsertProviderDailyTotals(provider, daily)
			}
		}
	}

	return snaps, nil
}

func (sc *Scheduler) maybeSchedulePostReset(provider string, snap store.QuotaSnapshot, now time.Time, pc config.PollingConfig) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	candidates := make([]*time.Time, 0, 2)
	if snap.Used5hPct > 0 {
		candidates = append(candidates, snap.Reset5hAt)
	}
	candidates = append(candidates, snap.ResetWeeklyAt)
	for _, rt := range candidates {
		if rt == nil || rt.Year() <= 1971 || !rt.After(now) {
			continue
		}
		target := sc.PostResetPollTime(*rt, pc)
		if cur, ok := sc.nextDue[provider]; !ok || target.Before(cur) {
			sc.nextDue[provider] = target
		}
	}
}

// RetryAuth clears a provider's auth circuit breaker after the user re-authenticates via SSH.
func (sc *Scheduler) RetryAuth(ctx context.Context, provider string) ([]store.QuotaSnapshot, error) {
	health, err := sc.store.GetProviderHealth(provider)
	if err != nil {
		return nil, err
	}
	health.CircuitOpen = false
	health.AuthOK = true
	health.LastError = ""
	if err := sc.store.UpsertProviderHealth(health); err != nil {
		return nil, err
	}
	_ = sc.store.InsertActivityLog(store.ActivityLog{
		TS:       sc.clock.Now().UTC(),
		Level:    "info",
		Provider: provider,
		Source:   "poller",
		Summary:  fmt.Sprintf("Auth circuit breaker reset for %s", provider),
		Details:  "Triggering verification poll after re-authentication.",
	})
	return sc.PollOnce(ctx, provider, true)
}

// Run starts the background jittered polling loop until ctx is canceled.
func (sc *Scheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	cfg := sc.getConfig()
	now := sc.clock.Now().UTC()
	sc.mu.Lock()
	for name := range sc.pollers {
		if pc, ok := cfg.Providers[name]; ok && pc.Enabled {
			// Initial staggered check within the jitter window.
			sc.nextDue[name] = now.Add(sc.jitterDuration(cfg.Polling.JitterMinMinutes, cfg.Polling.JitterMaxMinutes))
		}
	}
	sc.mu.Unlock()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sc.Tick(ctx)
		}
	}
}

// Reschedule recalculates due times after runtime settings change, shortening waits
// when a poll interval decreases and scheduling newly enabled providers immediately.
func (sc *Scheduler) Reschedule() {
	cfg := sc.getConfig()
	loc := cfg.Location()
	now := sc.clock.Now().UTC()
	sc.mu.Lock()
	defer sc.mu.Unlock()
	for name := range sc.pollers {
		pc, ok := cfg.Providers[name]
		if !ok || !pc.Enabled {
			delete(sc.nextDue, name)
			continue
		}
		eff := EffectivePollingConfig(cfg, name)
		candidate := sc.NextPollTime(now, eff, cfg.ActiveHours, loc)
		cur, exists := sc.nextDue[name]
		if !exists || candidate.Before(cur) {
			sc.nextDue[name] = candidate
		}
	}
}

// NextPollTimes returns a thread-safe snapshot of scheduled next poll timestamps by provider.
func (sc *Scheduler) NextPollTimes() map[string]time.Time {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	out := make(map[string]time.Time, len(sc.nextDue))
	for k, v := range sc.nextDue {
		out[k] = v
	}
	return out
}

// Tick checks every enabled provider and polls any whose jittered due time has passed.
func (sc *Scheduler) Tick(ctx context.Context) {
	cfg := sc.getConfig()
	loc := cfg.Location()
	now := sc.clock.Now().UTC()

	for name := range sc.pollers {
		pc, ok := cfg.Providers[name]
		if !ok || !pc.Enabled {
			continue
		}
		eff := EffectivePollingConfig(cfg, name)
		sc.mu.Lock()
		due, exists := sc.nextDue[name]
		sc.mu.Unlock()
		if !exists {
			due = now
		}
		if now.Before(due) {
			continue
		}
		if eff.WakingHoursOnly && !cfg.ActiveHours.Contains(now, loc) {
			next := sc.NextPollTime(now, eff, cfg.ActiveHours, loc)
			sc.mu.Lock()
			sc.nextDue[name] = next
			sc.mu.Unlock()
			continue
		}
		// Pre-set nextDue to the regular interval before PollOnce so maybeSchedulePostReset
		// can pull it earlier when a genuine reset falls before the next regular poll.
		next := sc.NextPollTime(now, eff, cfg.ActiveHours, loc)
		sc.mu.Lock()
		sc.nextDue[name] = next
		sc.mu.Unlock()
		_, _ = sc.PollOnce(ctx, name, false)
	}
}
