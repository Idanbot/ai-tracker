package alerts

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// Engine evaluates alert rules, enforces deduplication, queues non-urgent notifications
// during quiet hours, and delivers via an outbound Notifier (Telegram).
type Engine struct {
	store     *store.Store
	getConfig func() *config.Config
	notifier  Notifier
}

// NewEngine creates an alert Engine.
func NewEngine(s *store.Store, getConfig func() *config.Config, notifier Notifier) *Engine {
	return &Engine{store: s, getConfig: getConfig, notifier: notifier}
}

type styledNotifier interface {
	SendStyled(ctx context.Context, severity, rule, title, body string) error
}

func (e *Engine) sendFormatted(ctx context.Context, severity, rule, title, body string) error {
	if sn, ok := e.notifier.(styledNotifier); ok {
		return sn.SendStyled(ctx, severity, rule, title, body)
	}
	return e.notifier.Send(ctx, title, body)
}

// Dispatch persists an alert idempotently via dedupeKey and either sends it immediately
// or queues it for quiet-hours flush. Urgent alerts bypass quiet hours.
func (e *Engine) Dispatch(ctx context.Context, now time.Time, dedupeKey, provider, rule, severity, title, body string, urgent bool) (string, error) {
	cfg := e.getConfig()
	loc := cfg.Location()
	inQuiet := !urgent && cfg.QuietHours.Contains(now, loc)

	initialStatus := "queued_quiet"
	if !inQuiet {
		if cfg.Telegram.Enabled && e.notifier != nil {
			initialStatus = "sent"
		} else {
			initialStatus = "suppressed"
		}
	}

	inserted, id, err := e.store.InsertAlert(store.AlertRecord{
		DedupeKey: dedupeKey,
		TS:        now,
		Provider:  provider,
		Rule:      rule,
		Severity:  severity,
		Title:     title,
		Body:      body,
		Status:    initialStatus,
	})
	if err != nil || !inserted {
		return "duplicate", err
	}

	if inQuiet || initialStatus == "suppressed" {
		return initialStatus, nil
	}

	if err := e.sendFormatted(ctx, severity, rule, title, body); err != nil {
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

// FlushQuietQueue sends any alerts queued during quiet hours once active hours resume.
func (e *Engine) FlushQuietQueue(ctx context.Context, now time.Time) (int, error) {
	cfg := e.getConfig()
	if cfg.QuietHours.Contains(now, cfg.Location()) {
		return 0, nil
	}
	if !cfg.Telegram.Enabled || e.notifier == nil {
		return 0, nil
	}
	queued, err := e.store.ListQueuedQuietAlerts()
	if err != nil || len(queued) == 0 {
		return 0, err
	}
	lines := make([]string, 0, len(queued))
	for _, a := range queued {
		lines = append(lines, fmt.Sprintf("• %s: %s", a.Title, a.Body))
	}
	title := fmt.Sprintf("%d overnight alert(s)", len(queued))
	if err := e.sendFormatted(ctx, "info", "overnight_digest", title, strings.Join(lines, "\n")); err != nil {
		return 0, err
	}
	t := now.UTC()
	for _, a := range queued {
		_ = e.store.UpdateAlertStatus(a.ID, "sent", &t)
	}
	return len(queued), nil
}

// EvaluateSnapshot checks thresholds, 48h "<5% weekly" underutilization risk, and start-the-clock nudges.
func (e *Engine) EvaluateSnapshot(ctx context.Context, now time.Time, snap store.QuotaSnapshot, est5h, estWeekly float64, plan analytics.WeeklyPlan) {
	cfg := e.getConfig()
	ac := cfg.Alerts
	display := snap.Provider
	if pc, ok := cfg.Providers[snap.Provider]; ok && pc.DisplayName != "" {
		display = pc.DisplayName
	}

	window5Key := "none"
	if snap.Reset5hAt != nil {
		window5Key = fmt.Sprintf("%d", snap.Reset5hAt.Unix())
	}
	windowWKey := "none"
	if snap.ResetWeeklyAt != nil {
		windowWKey = fmt.Sprintf("%d", snap.ResetWeeklyAt.Unix())
	}

	// 5h thresholds
	if snap.Has5hWindow {
		if est5h >= ac.Crit5hPct {
			_, _ = e.Dispatch(ctx, now,
				fmt.Sprintf("%s:%s:crit_5h:%s", snap.Provider, snap.BucketGroup, window5Key),
				snap.Provider, "threshold_5h_crit", "critical",
				fmt.Sprintf("[%s] 5h quota critical (%.0f%%)", display, est5h),
				fmt.Sprintf("Bucket %s reached %.1f%% used in the current 5h window.", snap.BucketGroup, est5h),
				true)
		} else if est5h >= ac.Warn5hPct {
			_, _ = e.Dispatch(ctx, now,
				fmt.Sprintf("%s:%s:warn_5h:%s", snap.Provider, snap.BucketGroup, window5Key),
				snap.Provider, "threshold_5h_warn", "warning",
				fmt.Sprintf("[%s] 5h quota warning (%.0f%%)", display, est5h),
				fmt.Sprintf("Bucket %s reached %.1f%% used in the current 5h window.", snap.BucketGroup, est5h),
				false)
		}
	}

	// Weekly warn
	if snap.HasWeeklyWindow && estWeekly >= ac.WarnWeeklyPct {
		_, _ = e.Dispatch(ctx, now,
			fmt.Sprintf("%s:%s:warn_w:%s", snap.Provider, snap.BucketGroup, windowWKey),
			snap.Provider, "threshold_weekly_warn", "warning",
			fmt.Sprintf("[%s] Weekly quota at %.0f%%", display, estWeekly),
			fmt.Sprintf("Bucket %s has %.1f%% weekly allowance remaining.", snap.BucketGroup, 100-estWeekly),
			false)
	}

	// 48h underutilization planner alert
	if plan.UnderutilizationRisk && snap.HasWeeklyWindow {
		var body string
		if plan.Has5hPlanner {
			body = fmt.Sprintf(
				"%.1f%% weekly left (resets in %.0fh). Need ~%d full 5h reset(s) (%.1f blocks at %.1f%%/5h, %s) to reach <%.0f%%. %d waking 5h blocks fit before reset.",
				plan.RemainingWeeklyPct, plan.HoursUntilWeeklyReset,
				plan.Full5hResetsNeeded, plan.Exact5hBlocksNeeded,
				plan.LearnedWeeklyPctPer5h, plan.ConfidenceLabel,
				plan.TargetRemainingPct, plan.Realistic5hBlocksFit,
			)
		} else {
			body = fmt.Sprintf("%.1f%% weekly left with %.0fh until reset (no 5h cap on this plan).", plan.RemainingWeeklyPct, plan.HoursUntilWeeklyReset)
		}
		_, _ = e.Dispatch(ctx, now,
			fmt.Sprintf("%s:%s:underuse_%dh:%s", snap.Provider, snap.BucketGroup, ac.WeeklyUnderuseLeadHours, windowWKey),
			snap.Provider, "weekly_48h_underuse", "warning",
			fmt.Sprintf("[%s] Unused weekly quota — %.0f%% left", display, plan.RemainingWeeklyPct),
			body, false)
	}

	// Start-the-clock nudge
	if ac.EnableStartClockNudge && plan.StartClockNudge {
		dayKey := now.In(cfg.Location()).Format("2006-01-02")
		_, _ = e.Dispatch(ctx, now,
			fmt.Sprintf("%s:%s:start_clock:%s", snap.Provider, snap.BucketGroup, dayKey),
			snap.Provider, "start_clock_nudge", "info",
			fmt.Sprintf("[%s] 5h window idle & full", display),
			fmt.Sprintf("Send a quick prompt now to start the 5h clock and fit an extra cycle today (%.0f%% weekly remaining).", plan.RemainingWeeklyPct),
			false)
	}
}

// HandlePollEvent emits reset, auth-expired, and schema-drift notifications.
func (e *Engine) HandlePollEvent(ctx context.Context, now time.Time, provider string, rec analytics.ReconciliationResult, health store.ProviderHealth) {
	cfg := e.getConfig()
	ac := cfg.Alerts
	display := provider
	if pc, ok := cfg.Providers[provider]; ok && pc.DisplayName != "" {
		display = pc.DisplayName
	}

	if health.CircuitOpen && !health.AuthOK {
		dayKey := now.UTC().Format("2006-01-02")
		_, _ = e.Dispatch(ctx, now,
			fmt.Sprintf("%s:auth_expired:%s", provider, dayKey),
			provider, "auth_expired", "critical",
			fmt.Sprintf("[%s] Auth refresh required", display),
			"Official CLI polling paused to protect your account. Re-login via SSH and click Retry Auth in the Web UI.",
			true)
	}
	if health.SchemaDriftDetected {
		dayKey := now.UTC().Format("2006-01-02")
		_, _ = e.Dispatch(ctx, now,
			fmt.Sprintf("%s:schema_drift:%s", provider, dayKey),
			provider, "schema_drift", "warning",
			fmt.Sprintf("[%s] CLI output schema drift", display),
			health.LastError,
			false)
	}
	if rec.WeeklyResetDetected && ac.EnableWeeklyMonthlyReset {
		key := now.UTC().Format("2006-01-02")
		_, _ = e.Dispatch(ctx, now,
			fmt.Sprintf("%s:reset_weekly:%s", provider, key),
			provider, "reset_weekly", "info",
			fmt.Sprintf("[%s] Weekly quota reset", display),
			"A fresh weekly allowance is now available.",
			false)
	}
	if rec.FiveHourResetDetected && ac.Enable5hReset {
		slot := now.UTC().Truncate(time.Hour).Format("2006-01-02T15")
		_, _ = e.Dispatch(ctx, now,
			fmt.Sprintf("%s:reset_5h:%s", provider, slot),
			provider, "reset_5h", "info",
			fmt.Sprintf("[%s] 5-hour window reset", display),
			"Full 5-hour capacity is available again.",
			false)
	}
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
	display := provider
	if pc, ok := cfg.Providers[provider]; ok && pc.DisplayName != "" {
		display = pc.DisplayName
	}
	monthKey := localNow.Format("2006-01")
	_, _ = e.Dispatch(ctx, now,
		fmt.Sprintf("%s:reset_monthly:%s", provider, monthKey),
		provider, "reset_monthly", "info",
		fmt.Sprintf("[%s] Monthly billing cycle reset", display),
		"Your monthly allowance has reset.",
		false)
}

// NotifyCLIUpdate sends a deduplicated alert when a newer CLI version is available.
func (e *Engine) NotifyCLIUpdate(ctx context.Context, now time.Time, provider, installed, latest string) {
	cfg := e.getConfig()
	if !cfg.Alerts.EnableCLIUpdateAlerts {
		return
	}
	display := provider
	if pc, ok := cfg.Providers[provider]; ok && pc.DisplayName != "" {
		display = pc.DisplayName
	}
	_, _ = e.Dispatch(ctx, now,
		fmt.Sprintf("%s:cli_update:%s", provider, latest),
		provider, "cli_update_available", "info",
		fmt.Sprintf("[%s] CLI update available (%s → %s)", display, installed, latest),
		"Consider updating the CLI binary inside the homelab container / dev machine.",
		false)
}
