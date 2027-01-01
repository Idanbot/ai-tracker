package alerts

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

const idleStateSettingKey = "alert_idle_state"

// IdleBucketState tracks consecutive idle 5h cycles per (provider, bucket_group)
// so idle reminders fire at most once until meaningful usage resumes.
type IdleBucketState struct {
	ConsecutiveIdleResets int       `json:"consecutive_idle_resets"`
	LastIdleCycleEnd      time.Time `json:"last_idle_cycle_end,omitempty"`
	IdleNotified          bool      `json:"idle_notified"`
	IdleNotifiedWeekKey   string    `json:"idle_notified_week_key,omitempty"`
}

// DispatchOptions controls grouping, cooldown, and delivery urgency for a single alert.
type DispatchOptions struct {
	BucketGroup  string
	Urgent       bool
	Immediate    bool
	ResetGroup   bool
	HoldUntil    *time.Time
	SkipCooldown bool
}

// Engine evaluates alert rules, enforces deduplication and cooldowns, batches alerts,
// groups nearby resets, queues non-urgent notifications during quiet hours, and delivers via Telegram.
type Engine struct {
	mu        sync.Mutex
	store     *store.Store
	getConfig func() *config.Config
	notifier  Notifier
}

// NewEngine creates an alert Engine.
func NewEngine(s *store.Store, getConfig func() *config.Config, notifier Notifier) *Engine {
	return &Engine{store: s, getConfig: getConfig, notifier: notifier}
}

type styledOptionsNotifier interface {
	SendStyledWithOptions(ctx context.Context, severity, rule, title, body string, silent bool) error
}

type styledNotifier interface {
	SendStyled(ctx context.Context, severity, rule, title, body string) error
}

func (e *Engine) sendFormatted(ctx context.Context, severity, rule, title, body string, silent bool) error {
	if son, ok := e.notifier.(styledOptionsNotifier); ok {
		return son.SendStyledWithOptions(ctx, severity, rule, title, body, silent)
	}
	if sn, ok := e.notifier.(styledNotifier); ok {
		return sn.SendStyled(ctx, severity, rule, title, body)
	}
	return e.notifier.Send(ctx, title, body)
}

func quantizeTimeKey(t *time.Time, step time.Duration) string {
	if t == nil || t.Year() <= 1971 || step <= 0 {
		return "none"
	}
	stepSec := int64(step.Seconds())
	if stepSec <= 0 {
		return fmt.Sprintf("%d", t.UTC().Unix())
	}
	unix := t.UTC().Unix()
	rounded := ((unix + stepSec/2) / stepSec) * stepSec
	return fmt.Sprintf("%d", rounded)
}

func isProviderMuted(cfg *config.Config, provider, rule string) bool {
	if rule == "auth_expired" || rule == "test_alert" {
		return false
	}
	pc, ok := cfg.Providers[provider]
	if !ok {
		return false
	}
	if pc.MuteAlerts {
		return true
	}
	if pc.Mute5hAlerts {
		switch rule {
		case "threshold_5h_warn", "threshold_5h_crit", "reset_5h", "reset_5h_fast", "start_clock_nudge", "idle_unused":
			return true
		}
	}
	return false
}

func isRuleCooldownEligible(rule string) bool {
	switch rule {
	case "threshold_5h_warn", "threshold_5h_crit", "threshold_weekly_warn", "threshold_monthly_warn",
		"weekly_48h_underuse", "reset_5h", "start_clock_nudge", "idle_unused", "schema_drift":
		return true
	default:
		return false
	}
}

func isRuleSilentEligible(severity, rule string) bool {
	switch rule {
	case "auth_expired", "test_alert", "reset_5h_fast", "reset_goodwill", "reset_consumed_credit", "reset_early_unscheduled":
		return false
	}
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical", "warning":
		return false
	default:
		return true
	}
}

func isResetRule(rule string) bool {
	switch rule {
	case "reset_5h", "reset_5h_fast", "reset_weekly", "reset_monthly",
		"reset_goodwill", "reset_consumed_credit", "reset_early_unscheduled":
		return true
	default:
		return false
	}
}

func severityRank(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "critical":
		return 3
	case "warning":
		return 2
	default:
		return 1
	}
}

func (e *Engine) displayName(cfg *config.Config, provider string) string {
	if pc, ok := cfg.Providers[provider]; ok && pc.DisplayName != "" {
		return pc.DisplayName
	}
	return provider
}

func (e *Engine) loadIdleStates() map[string]IdleBucketState {
	out := map[string]IdleBucketState{}
	_, _ = e.store.LoadSettingJSON(idleStateSettingKey, &out)
	if out == nil {
		out = map[string]IdleBucketState{}
	}
	return out
}

func (e *Engine) saveIdleStates(states map[string]IdleBucketState) {
	_ = e.store.SaveSettingJSON(idleStateSettingKey, states)
}

func idleKey(provider, bucketGroup string) string {
	return provider + ":" + bucketGroup
}

// Dispatch persists an alert idempotently via dedupeKey and delivers immediately when urgent/test,
// batches non-urgent daytime alerts briefly, or queues during quiet hours.
func (e *Engine) Dispatch(ctx context.Context, now time.Time, dedupeKey, provider, rule, severity, title, body string, urgent bool) (string, error) {
	return e.dispatchWithOptions(ctx, now, dedupeKey, provider, rule, severity, title, body, DispatchOptions{
		Urgent:    urgent,
		Immediate: urgent || rule == "test_alert",
	})
}

func (e *Engine) dispatchWithOptions(ctx context.Context, now time.Time, dedupeKey, provider, rule, severity, title, body string, opts DispatchOptions) (string, error) {
	cfg := e.getConfig()
	if isProviderMuted(cfg, provider, rule) {
		return "muted", nil
	}
	if !opts.SkipCooldown && cfg.Alerts.SameRuleCooldownMinutes > 0 && isRuleCooldownEligible(rule) {
		if last, err := e.store.LastAlertTime(provider, opts.BucketGroup, rule); err == nil && last != nil {
			if now.Sub(*last) < time.Duration(cfg.Alerts.SameRuleCooldownMinutes)*time.Minute {
				return "cooldown", nil
			}
		}
	}

	loc := cfg.Location()
	inQuiet := !opts.Urgent && cfg.QuietHours.Contains(now, loc)

	initialStatus := "queued_quiet"
	var holdUntil *time.Time
	if !inQuiet {
		if !cfg.Telegram.Enabled || e.notifier == nil {
			initialStatus = "suppressed"
		} else if opts.Immediate {
			initialStatus = "sent"
		} else if opts.ResetGroup {
			initialStatus = "pending_reset_group"
			holdUntil = opts.HoldUntil
		} else if cfg.Alerts.BatchWindowSeconds > 0 {
			initialStatus = "pending_batch"
			h := now.Add(time.Duration(cfg.Alerts.BatchWindowSeconds) * time.Second)
			holdUntil = &h
		} else {
			initialStatus = "sent"
		}
	}

	inserted, id, err := e.store.InsertAlert(store.AlertRecord{
		DedupeKey:   dedupeKey,
		TS:          now,
		Provider:    provider,
		BucketGroup: opts.BucketGroup,
		Rule:        rule,
		Severity:    severity,
		Title:       title,
		Body:        body,
		Status:      initialStatus,
		HoldUntil:   holdUntil,
	})
	if err != nil || !inserted {
		return "duplicate", err
	}

	if initialStatus != "sent" {
		return initialStatus, nil
	}

	silent := cfg.Alerts.SilentInfoNotifications && isRuleSilentEligible(severity, rule)
	if err := e.sendFormatted(ctx, severity, rule, title, body, silent); err != nil {
		_ = e.store.UpdateAlertStatus(id, "queued_quiet", nil)
		_ = e.store.InsertActivityLog(store.ActivityLog{
			TS:       now,
			Level:    "error",
			Provider: provider,
			Source:   "alerts",
			Summary:  "Alert delivery failed: " + title,
			Details:  err.Error(),
		})
		return "queued_quiet", err
	}
	t := now.UTC()
	_ = e.store.UpdateAlertStatus(id, "sent", &t)
	_ = e.store.InsertActivityLog(store.ActivityLog{
		TS:       now,
		Level:    "info",
		Provider: provider,
		Source:   "alerts",
		Summary:  "Alert sent: " + title,
		Details:  body,
	})
	return "sent", nil
}

// FlushQuietQueue sends any alerts queued during quiet hours (plus any leftover pending items)
// as a single digest once active hours resume.
func (e *Engine) FlushQuietQueue(ctx context.Context, now time.Time) (int, error) {
	cfg := e.getConfig()
	if cfg.QuietHours.Contains(now, cfg.Location()) {
		return 0, nil
	}
	if !cfg.Telegram.Enabled || e.notifier == nil {
		return 0, nil
	}
	if e.ShouldDeferQuietFlushForMorningBrief(now) {
		return 0, nil
	}
	queued, err := e.store.ListQueuedQuietAlerts()
	if err != nil || len(queued) == 0 {
		return 0, err
	}
	extra, _ := e.store.ListPendingAlerts("pending_batch", "pending_reset_group")
	all := append(append([]store.AlertRecord(nil), queued...), extra...)
	display := collapseSupersededWarnings(all)

	lines := make([]string, 0, len(display))
	silent := cfg.Alerts.SilentInfoNotifications
	for _, a := range display {
		if !isRuleSilentEligible(a.Severity, a.Rule) {
			silent = false
		}
		lines = append(lines, formatBullet(a))
	}
	title := fmt.Sprintf("%d overnight alert(s)", len(display))
	if err := e.sendFormatted(ctx, "info", "overnight_digest", title, strings.Join(lines, "\n\n"), silent); err != nil {
		return 0, err
	}
	t := now.UTC()
	for _, a := range all {
		_ = e.store.UpdateAlertStatus(a.ID, "sent", &t)
	}
	return len(all), nil
}

// FlushPending delivers ready reset groups and batched daytime alerts as combined Telegram messages.
func (e *Engine) FlushPending(ctx context.Context, now time.Time) (int, error) {
	cfg := e.getConfig()
	if cfg.QuietHours.Contains(now, cfg.Location()) {
		return 0, nil
	}
	if !cfg.Telegram.Enabled || e.notifier == nil {
		return 0, nil
	}

	pendingReset, err := e.store.ListPendingAlerts("pending_reset_group")
	if err != nil {
		return 0, err
	}
	pendingBatch, err := e.store.ListPendingAlerts("pending_batch")
	if err != nil {
		return 0, err
	}

	resetReady := false
	if len(pendingReset) > 0 {
		hasFast := false
		allExpired := true
		var newestTS time.Time
		pendingKeys := map[string]bool{}
		for _, a := range pendingReset {
			pendingKeys[idleKey(a.Provider, a.BucketGroup)] = true
			if a.Rule == "reset_5h_fast" {
				hasFast = true
			}
			if a.HoldUntil != nil && now.Before(*a.HoldUntil) {
				allExpired = false
			}
			if a.TS.After(newestTS) {
				newestTS = a.TS
			}
		}
		if hasFast || allExpired {
			resetReady = true
		} else {
			groupWin := time.Duration(cfg.Alerts.ResetGroupWindowMinutes) * time.Minute
			settle := time.Duration(cfg.Alerts.BatchWindowSeconds) * time.Second
			if settle > 60*time.Second {
				settle = 60 * time.Second
			}
			if e.nextExpectedResetWithin(cfg, now, "", groupWin, pendingKeys) == nil && !now.Before(newestTS.Add(settle)) {
				resetReady = true
			}
		}
	}

	batchReady := false
	if len(pendingBatch) > 0 {
		if resetReady || cfg.Alerts.BatchWindowSeconds == 0 {
			batchReady = true
		} else {
			oldest := pendingBatch[0]
			if oldest.HoldUntil == nil || !now.Before(*oldest.HoldUntil) {
				batchReady = true
			}
		}
	}

	var toFlush []store.AlertRecord
	if resetReady {
		toFlush = append(toFlush, pendingReset...)
	}
	if batchReady {
		toFlush = append(toFlush, pendingBatch...)
	}
	if len(toFlush) == 0 {
		return 0, nil
	}

	display := collapseSupersededWarnings(toFlush)
	var sev, rule, title, body string
	silent := cfg.Alerts.SilentInfoNotifications

	if len(display) == 1 {
		item := display[0]
		sev = item.Severity
		rule = item.Rule
		title = item.Title
		body = item.Body
		silent = silent && isRuleSilentEligible(item.Severity, item.Rule)
	} else {
		allResets := true
		maxRank := 1
		sev = "info"
		lines := make([]string, 0, len(display))
		for _, a := range display {
			if !isResetRule(a.Rule) {
				allResets = false
			}
			if !isRuleSilentEligible(a.Severity, a.Rule) {
				silent = false
			}
			if r := severityRank(a.Severity); r > maxRank {
				maxRank = r
				sev = a.Severity
			}
			lines = append(lines, formatBullet(a))
		}
		if allResets {
			rule = "reset_group"
			title = fmt.Sprintf("%d quota resets ready", len(display))
		} else {
			rule = "alert_group"
			title = fmt.Sprintf("%d updates", len(display))
		}
		body = strings.Join(lines, "\n\n")
	}

	if err := e.sendFormatted(ctx, sev, rule, title, body, silent); err != nil {
		_ = e.store.InsertActivityLog(store.ActivityLog{
			TS:       now,
			Level:    "error",
			Provider: "system",
			Source:   "alerts",
			Summary:  "Batched alert delivery failed: " + title,
			Details:  err.Error(),
		})
		return 0, err
	}

	t := now.UTC()
	for _, a := range toFlush {
		_ = e.store.UpdateAlertStatus(a.ID, "sent", &t)
	}
	_ = e.store.InsertActivityLog(store.ActivityLog{
		TS:       now,
		Level:    "info",
		Provider: "system",
		Source:   "alerts",
		Summary:  "Alert sent: " + title,
		Details:  body,
	})
	return len(toFlush), nil
}

func formatBullet(a store.AlertRecord) string {
	body := strings.TrimSpace(a.Body)
	if body == "" {
		return "• " + a.Title
	}
	bodyLines := strings.Split(body, "\n")
	for i, l := range bodyLines {
		if strings.TrimSpace(l) != "" {
			bodyLines[i] = "  " + l
		}
	}
	return "• " + a.Title + "\n" + strings.Join(bodyLines, "\n")
}

func collapseSupersededWarnings(items []store.AlertRecord) []store.AlertRecord {
	hasCrit := map[string]bool{}
	for _, a := range items {
		if a.Rule == "threshold_5h_crit" {
			hasCrit[idleKey(a.Provider, a.BucketGroup)] = true
		}
	}
	out := make([]store.AlertRecord, 0, len(items))
	for _, a := range items {
		if a.Rule == "threshold_5h_warn" && hasCrit[idleKey(a.Provider, a.BucketGroup)] {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (e *Engine) nextExpectedResetWithin(cfg *config.Config, now time.Time, excludeKey string, window time.Duration, pendingKeys map[string]bool) *time.Time {
	if window <= 0 {
		return nil
	}
	snaps, err := e.store.LatestQuotaSnapshots()
	if err != nil {
		return nil
	}
	snaps = store.FilterAuthoritativeSnapshots(snaps)
	cutoff := now.Add(window)
	var latest *time.Time
	update := func(t *time.Time) {
		if t == nil || t.Year() <= 1971 || !t.After(now) || t.After(cutoff) {
			return
		}
		if latest == nil || t.After(*latest) {
			u := t.UTC()
			latest = &u
		}
	}

	for _, snap := range snaps {
		pc, ok := cfg.Providers[snap.Provider]
		if !ok || !pc.Enabled || pc.MuteAlerts {
			continue
		}
		k := idleKey(snap.Provider, snap.BucketGroup)
		if k == excludeKey || pendingKeys[k] {
			continue
		}
		if snap.Has5hWindow && !pc.Mute5hAlerts && snap.Used5hPct >= cfg.Alerts.Idle5hThresholdPct {
			update(snap.Reset5hAt)
		}
		if snap.HasWeeklyWindow {
			update(snap.ResetWeeklyAt)
		}
	}
	return latest
}

// EvaluateSnapshot checks thresholds, 48h "<5% weekly" underutilization risk, idle streaks, and start-the-clock nudges.
func (e *Engine) EvaluateSnapshot(ctx context.Context, now time.Time, snap store.QuotaSnapshot, est5h, estWeekly float64, plan analytics.WeeklyPlan) {
	cfg := e.getConfig()
	ac := cfg.Alerts
	style := ac.MorningBrief.Format
	display := e.displayName(cfg, snap.Provider)
	window5Key := quantizeTimeKey(snap.Reset5hAt, 30*time.Minute)
	windowWKey := quantizeTimeKey(snap.ResetWeeklyAt, 6*time.Hour)

	idleThresh := ac.Idle5hThresholdPct
	streakTarget := ac.IdleStreakResets
	if streakTarget <= 0 {
		streakTarget = 2
	}

	// Track idle streaks per bucket and fire at most ONE idle_unused notice until active usage resumes.
	e.mu.Lock()
	states := e.loadIdleStates()
	k := idleKey(snap.Provider, snap.BucketGroup)
	st := states[k]
	changed := false
	shouldEmitIdle := false
	if snap.Has5hWindow {
		if est5h >= idleThresh || snap.Used5hPct >= idleThresh {
			if st.ConsecutiveIdleResets != 0 || st.IdleNotified || st.IdleNotifiedWeekKey != "" || !st.LastIdleCycleEnd.Equal(now) {
				st.ConsecutiveIdleResets = 0
				st.IdleNotified = false
				st.IdleNotifiedWeekKey = ""
				st.LastIdleCycleEnd = now
				changed = true
			}
		} else if cfg.ActiveHours.Contains(now, cfg.Location()) {
			if st.LastIdleCycleEnd.IsZero() {
				st.LastIdleCycleEnd = now
				changed = true
			} else if now.Sub(st.LastIdleCycleEnd) >= 5*time.Hour {
				st.ConsecutiveIdleResets++
				st.LastIdleCycleEnd = now
				changed = true
			}
			if st.ConsecutiveIdleResets >= streakTarget && !st.IdleNotified &&
				snap.HasWeeklyWindow && snap.ResetWeeklyAt != nil && snap.ResetWeeklyAt.Year() > 1971 &&
				plan.RemainingWeeklyPct >= 5 {
				shouldEmitIdle = true
			}
		}
	}
	if changed {
		states[k] = st
		e.saveIdleStates(states)
	}
	alreadyIdleNotified := st.IdleNotified
	idleStreak := st.ConsecutiveIdleResets
	e.mu.Unlock()

	if shouldEmitIdle {
		idleLines := []string{
			FormatQuotaLine(style, "Wk", 100-plan.RemainingWeeklyPct, fmt.Sprintf("%.0f%% left", plan.RemainingWeeklyPct)),
			fmt.Sprintf("Bucket: %s (under %.0f%% across %d 5h cycles)", snap.BucketGroup, idleThresh, idleStreak),
			"💡 Muted until active usage resumes.",
		}
		status, _ := e.dispatchWithOptions(ctx, now,
			fmt.Sprintf("%s:%s:idle_unused:%s:%d", snap.Provider, snap.BucketGroup, windowWKey, idleStreak),
			snap.Provider, "idle_unused", "info",
			fmt.Sprintf("[%s] Idle for %d 5h cycles — %.0f%% weekly left", display, idleStreak, plan.RemainingWeeklyPct),
			formatAlertBodyForStyle(style, idleLines),
			DispatchOptions{BucketGroup: snap.BucketGroup})
		if status != "muted" && status != "cooldown" {
			e.mu.Lock()
			states = e.loadIdleStates()
			cur := states[k]
			cur.IdleNotified = true
			cur.IdleNotifiedWeekKey = windowWKey
			states[k] = cur
			e.saveIdleStates(states)
			alreadyIdleNotified = true
			e.mu.Unlock()
		}
	}

	// 5h thresholds (respect quiet hours; urgent=false so late-night usage queues into morning digest).
	if snap.Has5hWindow {
		build5hBody := func() string {
			suffix5 := ""
			if snap.Reset5hAt != nil && snap.Reset5hAt.After(now) {
				suffix5 = "resets in " + formatCountdown(snap.Reset5hAt.Sub(now))
			}
			lines := []string{FormatQuotaLine(style, "5h", est5h, suffix5)}
			if snap.HasWeeklyWindow {
				wMeta := fmt.Sprintf("%.0f%% left", 100-estWeekly)
				if snap.ResetWeeklyAt != nil && snap.ResetWeeklyAt.After(now) {
					wMeta += " · " + formatCountdown(snap.ResetWeeklyAt.Sub(now))
				}
				lines = append(lines, FormatQuotaLine(style, "Wk", estWeekly, wMeta))
			}
			if snap.BucketGroup != "" && snap.BucketGroup != snap.Provider {
				lines = append(lines, "Bucket: "+snap.BucketGroup)
			}
			return formatAlertBodyForStyle(style, lines)
		}
		if est5h >= ac.Crit5hPct {
			_, _ = e.dispatchWithOptions(ctx, now,
				fmt.Sprintf("%s:%s:crit_5h:%s", snap.Provider, snap.BucketGroup, window5Key),
				snap.Provider, "threshold_5h_crit", "critical",
				fmt.Sprintf("[%s] 5h quota critical (%.0f%%)", display, est5h),
				build5hBody(),
				DispatchOptions{BucketGroup: snap.BucketGroup})
		} else if est5h >= ac.Warn5hPct {
			_, _ = e.dispatchWithOptions(ctx, now,
				fmt.Sprintf("%s:%s:warn_5h:%s", snap.Provider, snap.BucketGroup, window5Key),
				snap.Provider, "threshold_5h_warn", "warning",
				fmt.Sprintf("[%s] 5h quota warning (%.0f%%)", display, est5h),
				build5hBody(),
				DispatchOptions{BucketGroup: snap.BucketGroup})
		}
	}

	// Weekly warn
	if snap.HasWeeklyWindow && estWeekly >= ac.WarnWeeklyPct {
		wMeta := fmt.Sprintf("%.0f%% left", 100-estWeekly)
		if snap.ResetWeeklyAt != nil && snap.ResetWeeklyAt.After(now) {
			wMeta += " · resets in " + formatCountdown(snap.ResetWeeklyAt.Sub(now))
		}
		lines := []string{FormatQuotaLine(style, "Wk", estWeekly, wMeta)}
		if snap.Has5hWindow {
			s5 := "ready"
			if est5h >= 1 {
				s5 = ""
				if snap.Reset5hAt != nil && snap.Reset5hAt.After(now) {
					s5 = "resets in " + formatCountdown(snap.Reset5hAt.Sub(now))
				}
			}
			lines = append(lines, FormatQuotaLine(style, "5h", est5h, s5))
		}
		if snap.BucketGroup != "" && snap.BucketGroup != snap.Provider {
			lines = append(lines, "Bucket: "+snap.BucketGroup)
		}
		_, _ = e.dispatchWithOptions(ctx, now,
			fmt.Sprintf("%s:%s:warn_w:%s", snap.Provider, snap.BucketGroup, windowWKey),
			snap.Provider, "threshold_weekly_warn", "warning",
			fmt.Sprintf("[%s] Weekly quota at %.0f%%", display, estWeekly),
			formatAlertBodyForStyle(style, lines),
			DispatchOptions{BucketGroup: snap.BucketGroup})
	}

	// Monthly warn
	if snap.HasMonthlyWindow && snap.UsedMonthlyPct >= ac.WarnWeeklyPct {
		windowMKey := quantizeTimeKey(snap.ResetMonthlyAt, 24*time.Hour)
		mMeta := fmt.Sprintf("%.0f%% left", 100-snap.UsedMonthlyPct)
		if snap.ResetMonthlyAt != nil && snap.ResetMonthlyAt.After(now) {
			mMeta += " · resets in " + formatCountdown(snap.ResetMonthlyAt.Sub(now))
		}
		lines := []string{FormatQuotaLine(style, "Mo", snap.UsedMonthlyPct, mMeta)}
		if snap.HasWeeklyWindow {
			wMeta := fmt.Sprintf("%.0f%% left", 100-estWeekly)
			if snap.ResetWeeklyAt != nil && snap.ResetWeeklyAt.After(now) {
				wMeta += " · " + formatCountdown(snap.ResetWeeklyAt.Sub(now))
			}
			lines = append(lines, FormatQuotaLine(style, "Wk", estWeekly, wMeta))
		}
		if snap.BucketGroup != "" && snap.BucketGroup != snap.Provider {
			lines = append(lines, "Bucket: "+snap.BucketGroup)
		}
		_, _ = e.dispatchWithOptions(ctx, now,
			fmt.Sprintf("%s:%s:warn_m:%s", snap.Provider, snap.BucketGroup, windowMKey),
			snap.Provider, "threshold_monthly_warn", "warning",
			fmt.Sprintf("[%s] Monthly quota at %.0f%%", display, snap.UsedMonthlyPct),
			formatAlertBodyForStyle(style, lines),
			DispatchOptions{BucketGroup: snap.BucketGroup})
	}

	// 48h underutilization planner alert
	if plan.UnderutilizationRisk && snap.HasWeeklyWindow {
		wMeta := fmt.Sprintf("%.1f%% left · resets in %.0fh", plan.RemainingWeeklyPct, plan.HoursUntilWeeklyReset)
		lines := []string{FormatQuotaLine(style, "Wk", 100-plan.RemainingWeeklyPct, wMeta)}
		if plan.Has5hPlanner {
			bandStr := fmt.Sprintf("%.1f%%/5h", plan.LearnedWeeklyPctPer5h)
			if plan.Ratio5hToWeekly != nil && plan.Ratio5hToWeekly.HighPct > plan.Ratio5hToWeekly.LowPct {
				bandStr = fmt.Sprintf("%.1f%%/5h (%.1f–%.1f%%)", plan.Ratio5hToWeekly.MidPct, plan.Ratio5hToWeekly.LowPct, plan.Ratio5hToWeekly.HighPct)
			}
			blocksStr := fmt.Sprintf("~%d full 5h blocks (%.1f exact)", plan.Full5hResetsNeeded, plan.Exact5hBlocksNeeded)
			if plan.Full5hResetsLow > 0 && plan.Full5hResetsHigh > plan.Full5hResetsLow {
				blocksStr = fmt.Sprintf("~%d full 5h blocks (%d–%d range, %.1f–%.1f exact)", plan.Full5hResetsNeeded, plan.Full5hResetsLow, plan.Full5hResetsHigh, plan.Exact5hBlocksLow, plan.Exact5hBlocksHigh)
			}
			lines = append(lines,
				fmt.Sprintf("Need: %s to reach <%.0f%%", blocksStr, plan.TargetRemainingPct),
				fmt.Sprintf("Pace: %s, %s · %d waking blocks fit", bandStr, plan.ConfidenceLabel, plan.Realistic5hBlocksFit),
			)
			if plan.Feasibility == "impossible" && plan.MinWasteAtResetPct > 0 {
				lines = append(lines, fmt.Sprintf("Waste: at least ~%.0f%% will go unused", plan.MinWasteAtResetPct))
			}
		} else {
			lines = append(lines, "💡 No 5h cap on this plan — burn remaining quota before reset.")
		}
		_, _ = e.dispatchWithOptions(ctx, now,
			fmt.Sprintf("%s:%s:underuse_%dh:%s", snap.Provider, snap.BucketGroup, ac.WeeklyUnderuseLeadHours, windowWKey),
			snap.Provider, "weekly_48h_underuse", "warning",
			fmt.Sprintf("[%s] Unused weekly quota — %.0f%% left", display, plan.RemainingWeeklyPct),
			formatAlertBodyForStyle(style, lines), DispatchOptions{BucketGroup: snap.BucketGroup})
	}

	// Start-the-clock nudge (never double-nag after idle_unused).
	if ac.EnableStartClockNudge && plan.StartClockNudge && !alreadyIdleNotified {
		dayKey := now.In(cfg.Location()).Format("2006-01-02")
		nudgeLines := []string{
			FormatQuotaLine(style, "Wk", 100-plan.RemainingWeeklyPct, fmt.Sprintf("%.0f%% left", plan.RemainingWeeklyPct)),
			"💡 Send a quick prompt now to start the 5h clock and fit an extra cycle today.",
		}
		status, _ := e.dispatchWithOptions(ctx, now,
			fmt.Sprintf("%s:%s:start_clock:%s", snap.Provider, snap.BucketGroup, dayKey),
			snap.Provider, "start_clock_nudge", "info",
			fmt.Sprintf("[%s] 5h window idle & full", display),
			formatAlertBodyForStyle(style, nudgeLines),
			DispatchOptions{BucketGroup: snap.BucketGroup})
		if status != "muted" && status != "cooldown" {
			e.mu.Lock()
			states = e.loadIdleStates()
			cur := states[k]
			cur.IdleNotified = true
			cur.IdleNotifiedWeekKey = windowWKey
			states[k] = cur
			e.saveIdleStates(states)
			e.mu.Unlock()
		}
	}
}

// HandlePollEvent emits grouped resets, fast 90-100% unblock alerts, auth-expired, and schema-drift notifications.
func (e *Engine) HandlePollEvent(ctx context.Context, now time.Time, provider string, rec analytics.ReconciliationResult, health store.ProviderHealth) {
	cfg := e.getConfig()
	ac := cfg.Alerts
	style := ac.MorningBrief.Format
	display := e.displayName(cfg, provider)

	if health.CircuitOpen && !health.AuthOK {
		dayKey := now.UTC().Format("2006-01-02")
		_, _ = e.dispatchWithOptions(ctx, now,
			fmt.Sprintf("%s:auth_expired:%s", provider, dayKey),
			provider, "auth_expired", "critical",
			fmt.Sprintf("[%s] Auth refresh required", display),
			"Official CLI polling paused to protect your account.\n💡 Re-login via SSH and click Retry Auth in the Web UI.",
			DispatchOptions{Urgent: true, Immediate: true, SkipCooldown: true})
	}
	if health.SchemaDriftDetected {
		dayKey := now.UTC().Format("2006-01-02")
		_, _ = e.dispatchWithOptions(ctx, now,
			fmt.Sprintf("%s:schema_drift:%s", provider, dayKey),
			provider, "schema_drift", "warning",
			fmt.Sprintf("[%s] CLI output schema drift", display),
			health.LastError,
			DispatchOptions{})
	}

	events := rec.BucketEvents
	if len(events) == 0 && (rec.FiveHourResetDetected || rec.WeeklyResetDetected) {
		events = []analytics.BucketResetEvent{{
			Provider:          provider,
			BucketGroup:       provider,
			FiveHourReset:     rec.FiveHourResetDetected,
			WeeklyReset:       rec.WeeklyResetDetected,
			Prev5hUsedPct:     rec.Prev5hUsedPct,
			PrevWeeklyUsedPct: rec.PrevWeeklyUsedPct,
		}}
	}

	for _, ev := range events {
		// Special largest-window resets (provider goodwill, user-consumed reset credit, or >=1h early fallback)
		// fire dedicated immediate alerts and suppress duplicate scheduled reset notices for that window.
		handledLargestWindow := ""
		if ev.SpecialReset != nil && ac.EnableSpecialResetAlerts {
			sr := ev.SpecialReset
			handledLargestWindow = sr.WindowType
			e.dispatchSpecialResetAlert(ctx, now, display, *sr)
		}

		if ev.WeeklyReset && handledLargestWindow != "weekly" && ac.EnableWeeklyMonthlyReset {
			idleNote, wasIdle := e.consumeIdleForPeriodReset(provider, ev.BucketGroup, now, ev.PrevWeeklyUsedPct < ac.Idle5hThresholdPct)
			key := quantizeTimeKey(ev.CurrResetWeeklyAt, 6*time.Hour)
			if key == "none" {
				key = now.UTC().Format("2006-01-02")
			}
			lines := []string{FormatQuotaLine(style, "Wk", ev.NewWeeklyUsedPct, "fresh weekly allowance ready")}
			if ev.PrevWeeklyUsedPct > 0 {
				lines = append(lines, fmt.Sprintf("Previous peak: %.0f%% (%s)", ev.PrevWeeklyUsedPct, ev.BucketGroup))
			} else if ev.BucketGroup != "" && ev.BucketGroup != provider {
				lines = append(lines, "Bucket: "+ev.BucketGroup)
			}
			if wasIdle {
				lines = append(lines, "Status: fresh cycle"+idleNote)
			}
			e.dispatchResetGrouped(ctx, cfg, now,
				fmt.Sprintf("%s:%s:reset_weekly:%s", provider, ev.BucketGroup, key),
				provider, ev.BucketGroup, "reset_weekly", "info",
				fmt.Sprintf("[%s] Weekly quota reset", display), formatAlertBodyForStyle(style, lines))
		}

		if ev.MonthlyReset && handledLargestWindow != "monthly" && ac.EnableWeeklyMonthlyReset {
			key := quantizeTimeKey(ev.CurrResetMonthlyAt, 24*time.Hour)
			if key == "none" {
				key = now.UTC().Format("2006-01")
			}
			lines := []string{FormatQuotaLine(style, "Mo", ev.NewMonthlyUsedPct, "fresh monthly allowance ready")}
			if ev.BucketGroup != "" && ev.BucketGroup != provider {
				lines = append(lines, "Bucket: "+ev.BucketGroup)
			}
			e.dispatchResetGrouped(ctx, cfg, now,
				fmt.Sprintf("%s:%s:reset_monthly:%s", provider, ev.BucketGroup, key),
				provider, ev.BucketGroup, "reset_monthly", "info",
				fmt.Sprintf("[%s] Monthly quota reset", display),
				formatAlertBodyForStyle(style, lines))
		}

		if ev.FiveHourReset && ac.Enable5hReset {
			if ev.Prev5hUsedPct < ac.Idle5hThresholdPct {
				e.recordIdleReset(ctx, cfg, now, provider, ev.BucketGroup, display)
				continue
			}
			slot := quantizeTimeKey(ev.PrevReset5hAt, 30*time.Minute)
			if slot == "none" {
				slot = now.UTC().Truncate(time.Hour).Format("2006-01-02T15")
			}
			if ev.Prev5hUsedPct >= ac.FastUnblockThresholdPct {
				fastBody := formatAlertBodyForStyle(style, []string{
					FormatQuotaLine(style, "5h", ev.New5hUsedPct, "ready to code"),
					fmt.Sprintf("Previous peak: %.0f%% (%s)", ev.Prev5hUsedPct, ev.BucketGroup),
				})
				_, _ = e.dispatchWithOptions(ctx, now,
					fmt.Sprintf("%s:%s:reset_5h_fast:%s", provider, ev.BucketGroup, slot),
					provider, "reset_5h_fast", "warning",
					fmt.Sprintf("[%s] 5h limit reset — ready to code", display),
					fastBody,
					DispatchOptions{BucketGroup: ev.BucketGroup, ResetGroup: true, SkipCooldown: true})
				_, _ = e.FlushPending(ctx, now)
				continue
			}
			resetBody := formatAlertBodyForStyle(style, []string{
				FormatQuotaLine(style, "5h", ev.New5hUsedPct, "full capacity available"),
				fmt.Sprintf("Previous peak: %.0f%% (%s)", ev.Prev5hUsedPct, ev.BucketGroup),
			})
			e.dispatchResetGrouped(ctx, cfg, now,
				fmt.Sprintf("%s:%s:reset_5h:%s", provider, ev.BucketGroup, slot),
				provider, ev.BucketGroup, "reset_5h", "info",
				fmt.Sprintf("[%s] 5-hour window reset", display),
				resetBody)
		}
	}
}

func (e *Engine) recordIdleReset(ctx context.Context, cfg *config.Config, now time.Time, provider, bucketGroup, display string) {
	ac := cfg.Alerts
	streakTarget := ac.IdleStreakResets
	if streakTarget <= 0 {
		streakTarget = 2
	}
	k := idleKey(provider, bucketGroup)
	e.mu.Lock()
	states := e.loadIdleStates()
	st := states[k]
	st.ConsecutiveIdleResets++
	st.LastIdleCycleEnd = now
	states[k] = st
	e.saveIdleStates(states)
	streak := st.ConsecutiveIdleResets
	already := st.IdleNotified
	e.mu.Unlock()

	if streak < streakTarget || already {
		return
	}
	snap, err := e.store.LatestQuotaSnapshot(provider, bucketGroup)
	if err != nil || snap == nil || !snap.HasWeeklyWindow || snap.ResetWeeklyAt == nil || snap.ResetWeeklyAt.Year() <= 1971 {
		return
	}
	remWeekly := 100 - snap.UsedWeeklyPct
	if remWeekly < 5 {
		return
	}
	weekKey := quantizeTimeKey(snap.ResetWeeklyAt, 6*time.Hour)
	style := ac.MorningBrief.Format
	idleBody := formatAlertBodyForStyle(style, []string{
		FormatQuotaLine(style, "Wk", snap.UsedWeeklyPct, fmt.Sprintf("%.0f%% left", remWeekly)),
		fmt.Sprintf("Bucket: %s (under %.0f%% across %d 5h cycles)", bucketGroup, ac.Idle5hThresholdPct, streak),
		"💡 Muted until active usage resumes.",
	})
	status, _ := e.dispatchWithOptions(ctx, now,
		fmt.Sprintf("%s:%s:idle_unused:%s:%d", provider, bucketGroup, weekKey, streak),
		provider, "idle_unused", "info",
		fmt.Sprintf("[%s] Idle for %d 5h cycles — %.0f%% weekly left", display, streak, remWeekly),
		idleBody,
		DispatchOptions{BucketGroup: bucketGroup})
	if status != "muted" && status != "cooldown" {
		e.mu.Lock()
		states = e.loadIdleStates()
		cur := states[k]
		cur.IdleNotified = true
		cur.IdleNotifiedWeekKey = weekKey
		states[k] = cur
		e.saveIdleStates(states)
		e.mu.Unlock()
	}
}

func (e *Engine) consumeIdleForPeriodReset(provider, bucketGroup string, now time.Time, periodLooksIdle bool) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	states := e.loadIdleStates()
	matchedIdle := periodLooksIdle
	changed := false
	prefix := provider + ":"
	for k, st := range states {
		if (bucketGroup != "" && k == idleKey(provider, bucketGroup)) || (bucketGroup == "" && strings.HasPrefix(k, prefix)) {
			if st.ConsecutiveIdleResets >= 1 || st.IdleNotified {
				matchedIdle = true
			}
			if matchedIdle {
				st.IdleNotified = true
				st.LastIdleCycleEnd = now
				states[k] = st
				changed = true
			}
		}
	}
	if bucketGroup != "" && matchedIdle {
		k := idleKey(provider, bucketGroup)
		st := states[k]
		st.IdleNotified = true
		st.LastIdleCycleEnd = now
		states[k] = st
		changed = true
	}
	if changed {
		e.saveIdleStates(states)
	}
	if matchedIdle {
		return " (previous period was idle)", true
	}
	return "", false
}

func (e *Engine) dispatchResetGrouped(ctx context.Context, cfg *config.Config, now time.Time, dedupeKey, provider, bucketGroup, rule, severity, title, body string) {
	existing, _ := e.store.ListPendingAlerts("pending_reset_group")
	pendingKeys := map[string]bool{idleKey(provider, bucketGroup): true}
	earliestTS := now
	for _, a := range existing {
		pendingKeys[idleKey(a.Provider, a.BucketGroup)] = true
		if a.TS.Before(earliestTS) {
			earliestTS = a.TS
		}
	}

	groupWin := time.Duration(cfg.Alerts.ResetGroupWindowMinutes) * time.Minute
	latestExpected := e.nextExpectedResetWithin(cfg, now, idleKey(provider, bucketGroup), groupWin, pendingKeys)

	if latestExpected != nil {
		postDelay := time.Duration(cfg.Polling.PostResetDelayMaxMinutes+2) * time.Minute
		maxWait := groupWin + 10*time.Minute
		hold := latestExpected.Add(postDelay)
		capHold := earliestTS.Add(maxWait)
		if hold.After(capHold) {
			hold = capHold
		}
		status, _ := e.dispatchWithOptions(ctx, now, dedupeKey, provider, rule, severity, title, body, DispatchOptions{
			BucketGroup: bucketGroup,
			ResetGroup:  true,
			HoldUntil:   &hold,
		})
		if status == "pending_reset_group" {
			for _, a := range existing {
				if a.HoldUntil == nil || hold.After(*a.HoldUntil) {
					_ = e.store.UpdateAlertHoldUntil(a.ID, &hold)
				}
			}
		}
		return
	}

	if len(existing) > 0 {
		settle := time.Duration(cfg.Alerts.BatchWindowSeconds) * time.Second
		if settle > 60*time.Second {
			settle = 60 * time.Second
		}
		hold := now.Add(settle)
		_, _ = e.dispatchWithOptions(ctx, now, dedupeKey, provider, rule, severity, title, body, DispatchOptions{
			BucketGroup: bucketGroup,
			ResetGroup:  true,
			HoldUntil:   &hold,
		})
		return
	}

	_, _ = e.dispatchWithOptions(ctx, now, dedupeKey, provider, rule, severity, title, body, DispatchOptions{
		BucketGroup: bucketGroup,
	})
}

// NotifyMonthlyReset emits a monthly billing reset alert once per billing cycle.
func (e *Engine) NotifyMonthlyReset(ctx context.Context, now time.Time, provider string, billingDay int) {
	cfg := e.getConfig()
	if !cfg.Alerts.EnableWeeklyMonthlyReset {
		return
	}
	localNow := now.In(cfg.Location())
	if localNow.Day() != billingDay {
		return
	}
	display := e.displayName(cfg, provider)
	monthKey := localNow.Format("2006-01")
	idleNote, wasIdle := e.consumeIdleForPeriodReset(provider, "", now, false)
	style := cfg.Alerts.MorningBrief.Format
	lines := []string{FormatQuotaLine(style, "Mo", 0, "billing cycle reset")}
	if wasIdle {
		lines = append(lines, "Status: fresh cycle"+idleNote)
	}
	e.dispatchResetGrouped(ctx, cfg, now,
		fmt.Sprintf("%s:reset_monthly:%s", provider, monthKey),
		provider, "", "reset_monthly", "info",
		fmt.Sprintf("[%s] Monthly billing cycle reset", display),
		formatAlertBodyForStyle(style, lines))
}

// NotifyCLIUpdate sends a deduplicated alert when a newer CLI version is available on the hub host.
func (e *Engine) NotifyCLIUpdate(ctx context.Context, now time.Time, provider, installed, latest string) {
	cfg := e.getConfig()
	e.NotifyHostCLIUpdate(ctx, now, provider, cfg.EffectiveHubHostID(), "hub", installed, latest, "")
}

// NotifyHostCLIUpdate sends a machine-scoped alert identifying exactly which host/container needs upgrading.
func (e *Engine) NotifyHostCLIUpdate(ctx context.Context, now time.Time, provider, hostID, hostRole, installed, latest, updateHint string) {
	cfg := e.getConfig()
	if !cfg.Alerts.EnableCLIUpdateAlerts {
		return
	}
	host := strings.TrimSpace(hostID)
	if host == "" {
		host = cfg.EffectiveHubHostID()
	}
	role := strings.TrimSpace(hostRole)
	if role == "" {
		role = "hub"
	}
	display := e.displayName(cfg, provider)
	hint := strings.TrimSpace(updateHint)
	if hint == "" {
		if pc, ok := cfg.Providers[provider]; ok && pc.NPMPackage != "" {
			if role == "hub" {
				hint = fmt.Sprintf("rebuild hub container or run: npm i -g %s@latest", pc.NPMPackage)
			} else {
				hint = fmt.Sprintf("npm i -g %s@latest", pc.NPMPackage)
			}
		} else {
			hint = fmt.Sprintf("update %s CLI on %s", provider, host)
		}
	}
	body := fmt.Sprintf("Machine: %s (%s)\nVersion: %s → %s\nUpdate: %s", host, role, installed, latest, hint)
	_, _ = e.dispatchWithOptions(ctx, now,
		fmt.Sprintf("%s:%s:cli_update:%s", provider, host, latest),
		provider, "cli_update_available", "info",
		fmt.Sprintf("[%s] CLI update on %s (%s → %s)", display, host, installed, latest),
		body,
		DispatchOptions{})
}

func (e *Engine) dispatchSpecialResetAlert(ctx context.Context, now time.Time, display string, sr store.SpecialResetEvent) {
	style := e.getConfig().Alerts.MorningBrief.Format
	var rule, sev, title, body string
	win := sr.WindowType
	if win == "" {
		win = "weekly"
	}
	winLabel := "Wk"
	if win == "monthly" {
		winLabel = "Mo"
	}
	dropLine := FormatQuotaLine(style, winLabel, sr.NewUsedPct, fmt.Sprintf("dropped from %.0f%% (+%.0f%% freed)", sr.PrevUsedPct, sr.FreedPct))

	switch sr.ResetKind {
	case analytics.SpecialResetUserCredit:
		rule = "reset_consumed_credit"
		sev = "info"
		title = fmt.Sprintf("[%s] Reset credit consumed (%s)", display, win)
		creditDetail := fmt.Sprintf("%d → %d", sr.PrevCreditsCount, sr.NewCreditsCount)
		if sr.CreditSummary != "" {
			creditDetail += " (" + sr.CreditSummary + ")"
		}
		lines := []string{dropLine}
		if sr.EarlyByHours >= 1.0 {
			lines = append(lines, fmt.Sprintf("Timing: %.1fh before scheduled %s reset (%s)", sr.EarlyByHours, win, sr.BucketGroup))
		} else {
			lines = append(lines, fmt.Sprintf("Bucket: %s (%s window)", sr.BucketGroup, win))
		}
		lines = append(lines, "Credits: "+creditDetail)
		body = formatAlertBodyForStyle(style, lines)
	case analytics.SpecialResetGoodwill:
		rule = "reset_goodwill"
		sev = "warning"
		title = fmt.Sprintf("[%s] Sudden goodwill reset! (%s)", display, win)
		body = formatAlertBodyForStyle(style, []string{
			dropLine,
			fmt.Sprintf("Timing: %.1fh before scheduled %s reset (%s)", sr.EarlyByHours, win, sr.BucketGroup),
			"💡 Fresh bonus capacity is ready now.",
		})
	default:
		rule = "reset_early_unscheduled"
		sev = "warning"
		title = fmt.Sprintf("[%s] Early unscheduled %s reset", display, win)
		body = formatAlertBodyForStyle(style, []string{
			dropLine,
			fmt.Sprintf("Timing: %.1fh early (≥1h early, %s)", sr.EarlyByHours, sr.BucketGroup),
			"💡 Open History → Special Resets to tag as goodwill or consumed credit.",
		})
	}

	dedupeKey := fmt.Sprintf("%s:%s:special_reset:%s:%d", sr.Provider, sr.BucketGroup, win, sr.TS.UTC().Unix())
	_, _ = e.dispatchWithOptions(ctx, now, dedupeKey, sr.Provider, rule, sev, title, body, DispatchOptions{
		BucketGroup:  sr.BucketGroup,
		Immediate:    true,
		SkipCooldown: true,
	})
	_ = e.store.InsertActivityLog(store.ActivityLog{
		TS:       now,
		Level:    "info",
		Provider: sr.Provider,
		Source:   "poller",
		Summary:  title,
		Details:  sr.Reason,
	})
}
