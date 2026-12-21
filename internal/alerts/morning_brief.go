package alerts

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// MorningBriefScheduledTime returns today's scheduled delivery time for the morning brief in cfg.Location().
func MorningBriefScheduledTime(cfg *config.Config, now time.Time) time.Time {
	loc := cfg.Location()
	lt := now.In(loc)
	mb := cfg.Alerts.MorningBrief

	hour, min := 9, 0
	if mb.ScheduleMode == "custom_time" {
		parts := strings.Split(strings.TrimSpace(mb.CustomTime), ":")
		if len(parts) == 2 {
			if h, err := strconv.Atoi(parts[0]); err == nil && h >= 0 && h <= 23 {
				hour = h
			}
			if m, err := strconv.Atoi(parts[1]); err == nil && m >= 0 && m <= 59 {
				min = m
			}
		}
	} else {
		endHour := cfg.QuietHours.EndHour
		if cfg.QuietHours.StartHour == cfg.QuietHours.EndHour {
			endHour = cfg.ActiveHours.StartHour
		}
		if endHour == 24 {
			endHour = 0
		}
		hour = endHour
		min = 0
	}

	base := time.Date(lt.Year(), lt.Month(), lt.Day(), hour, min, 0, 0, loc)
	return base.Add(time.Duration(mb.DelayMinutes) * time.Minute)
}

func (e *Engine) morningBriefDedupeKey(cfg *config.Config, now time.Time) string {
	return fmt.Sprintf("system:morning_brief:%s", now.In(cfg.Location()).Format("2006-01-02"))
}

// ShouldDeferQuietFlushForMorningBrief reports whether FlushQuietQueue should wait
// so overnight alerts can merge into the upcoming scheduled morning brief.
func (e *Engine) ShouldDeferQuietFlushForMorningBrief(now time.Time) bool {
	cfg := e.getConfig()
	mb := cfg.Alerts.MorningBrief
	if !mb.Enabled || !mb.MergeOvernight {
		return false
	}
	sched := MorningBriefScheduledTime(cfg, now)
	if !sched.After(now) || sched.Sub(now) > 3*time.Hour {
		return false
	}
	has, err := e.store.HasAlertDedupeKey(e.morningBriefDedupeKey(cfg, now))
	return err == nil && !has
}

// BuildMorningBrief constructs the formatted title and body for the start-of-active-hours status summary.
func (e *Engine) BuildMorningBrief(now time.Time, override *config.MorningBriefConfig, overnight []store.AlertRecord) (title, body string, hasContent bool) {
	cfg := e.getConfig()
	mb := cfg.Alerts.MorningBrief
	if override != nil {
		mb = *override
		_ = mb.Validate()
	}

	allow := map[string]bool{}
	for _, p := range mb.Providers {
		allow[strings.ToLower(strings.TrimSpace(p))] = true
	}

	snaps, err := e.store.LatestQuotaSnapshots()
	if err != nil {
		return "", "", false
	}
	snaps = store.FilterAuthoritativeSnapshots(snaps)

	// Load 30d events per enabled allowed provider to compute active-coding burn rates.
	var allEvents []store.UsageEvent
	since30d := now.AddDate(0, 0, -30)
	for name, pc := range cfg.Providers {
		if !pc.Enabled {
			continue
		}
		if len(allow) > 0 && !allow[strings.ToLower(name)] {
			continue
		}
		if evs, eerr := e.store.ListUsageEventsSince(name, since30d); eerr == nil {
			allEvents = append(allEvents, evs...)
		}
	}
	burnRates := analytics.ComputeProviderCodingBurnRates(allEvents)

	type renderedItem struct {
		display string
		snap    store.QuotaSnapshot
		est5    float64
		estW    float64
		plan    analytics.WeeklyPlan
		monthly *analytics.MonthlyPlan
	}

	var items []renderedItem
	provCount := map[string]int{}
	for _, snap := range snaps {
		pc, ok := cfg.Providers[snap.Provider]
		if !ok || !pc.Enabled {
			continue
		}
		if len(allow) > 0 && !allow[strings.ToLower(snap.Provider)] {
			continue
		}
		est5, estW, _ := analytics.ForwardEstimate(e.store, snap, now)
		if mb.HideInactiveBuckets && isInactiveBucket(snap, est5, estW) {
			continue
		}

		has5h := snap.Has5hWindow
		switch pc.Has5hLimitOverride {
		case "true":
			has5h = true
		case "false":
			has5h = false
		}
		ratio, _ := e.store.GetProviderWindowRatio(snap.Provider, snap.BucketGroup)
		_, _, defRatio := analytics.DefaultPriors(snap.Provider)
		rVal, rConf, rSamples := defRatio, 0.0, 0
		if ratio != nil {
			rVal, rConf, rSamples = ratio.WeeklyPctPer5h, ratio.Confidence, ratio.SamplesSeen
		}
		burn := burnRates[snap.Provider]
		idle5 := has5h && (snap.Reset5hAt == nil || snap.Reset5hAt.Year() <= 1971)
		wp := analytics.EstimateWeeklyPlan(analytics.PlanInput{
			Now:                     now,
			Has5hWindow:             has5h,
			Current5hUsedPct:        est5,
			Current5hResetAt:        snap.Reset5hAt,
			Current5hIdle:           idle5,
			HasWeeklyWindow:         snap.HasWeeklyWindow,
			CurrentWeeklyUsedPct:    estW,
			WeeklyResetAt:           snap.ResetWeeklyAt,
			LearnedWeeklyPctPer5h:   rVal,
			LearnedConfidence:       rConf,
			LearnedSamples:          rSamples,
			TargetRemainingPct:      cfg.Alerts.WeeklyTargetRemainingPct,
			UnderuseLeadHours:       cfg.Alerts.WeeklyUnderuseLeadHours,
			UnderuseMinRemainingPct: cfg.Alerts.WeeklyUnderuseMinRemainingPct,
			PctWeeklyPerCodingHour:  burn.PctWeeklyPerHour,
			ActiveHours:             cfg.ActiveHours,
			Location:                cfg.Location(),
		})

		var mp *analytics.MonthlyPlan
		if snap.HasMonthlyWindow {
			wShare := pc.WeeklySharePct
			if wShare <= 0 {
				wShare = 25.0
			}
			pctMonthPerHr := 0.0
			if burn.PctWeeklyPerHour > 0 {
				pctMonthPerHr = burn.PctWeeklyPerHour * (wShare / 100.0)
			}
			mPlan := analytics.EstimateMonthlyPlan(analytics.MonthlyPlanInput{
				Now:                     now,
				CurrentMonthlyUsedPct:   snap.UsedMonthlyPct,
				MonthlyResetAt:          snap.ResetMonthlyAt,
				WeeklyResetAt:           snap.ResetWeeklyAt,
				WeeklyShareOfMonthlyPct: wShare,
				TargetRemainingPct:      cfg.Alerts.WeeklyTargetRemainingPct,
				PctMonthlyPerCodingHour: pctMonthPerHr,
			})
			mp = &mPlan
		}

		items = append(items, renderedItem{
			display: e.displayName(cfg, snap.Provider),
			snap:    snap,
			est5:    est5,
			estW:    estW,
			plan:    wp,
			monthly: mp,
		})
		provCount[snap.Provider]++
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].display != items[j].display {
			return items[i].display < items[j].display
		}
		return items[i].snap.BucketGroup < items[j].snap.BucketGroup
	})

	var sections []string
	if mb.Format == "detailed" {
		for _, it := range items {
			label := it.display
			if provCount[it.snap.Provider] > 1 && it.snap.BucketGroup != "" {
				label += " · " + it.snap.BucketGroup
			}
			lines := []string{"🔷 " + label}
			if mb.Include5h && it.snap.Has5hWindow {
				line := fmt.Sprintf("  5h  %s %.0f%%", progressBar(it.est5), it.est5)
				if it.est5 >= 1 && it.snap.Reset5hAt != nil && it.snap.Reset5hAt.After(now) {
					line += " · resets in " + formatCountdown(it.snap.Reset5hAt.Sub(now))
				}
				lines = append(lines, line)
			}
			if it.snap.HasWeeklyWindow {
				line := fmt.Sprintf("  Wk  %s %.0f%% (%.0f%% left)", progressBar(it.estW), it.estW, it.plan.RemainingWeeklyPct)
				if it.snap.ResetWeeklyAt != nil && it.snap.ResetWeeklyAt.After(now) {
					line += " · " + formatCountdown(it.snap.ResetWeeklyAt.Sub(now))
				}
				lines = append(lines, line)
				if mb.IncludeWeeklyPlan {
					lines = append(lines, "  "+formatWeeklyPlanLine(it.plan, mb.IncludeWorkHours, true))
				}
			}
			if it.monthly != nil && it.snap.HasMonthlyWindow {
				line := fmt.Sprintf("  Mo  %s %.0f%% (%.0f%% left)", progressBar(it.snap.UsedMonthlyPct), it.snap.UsedMonthlyPct, it.monthly.RemainingMonthlyPct)
				if it.snap.ResetMonthlyAt != nil && it.snap.ResetMonthlyAt.After(now) {
					line += " · " + formatCountdown(it.snap.ResetMonthlyAt.Sub(now))
				}
				lines = append(lines, line)
				if mb.IncludeMonthlyPlan {
					lines = append(lines, "  "+formatMonthlyPlanLine(*it.monthly, mb.IncludeWorkHours, true))
				}
			}
			sections = append(sections, strings.Join(lines, "\n"))
		}
	} else {
		for _, it := range items {
			label := it.display
			if provCount[it.snap.Provider] > 1 && it.snap.BucketGroup != "" {
				label += " (" + it.snap.BucketGroup + ")"
			}
			parts := make([]string, 0, 3)
			if mb.Include5h && it.snap.Has5hWindow {
				p := fmt.Sprintf("5h %.0f%%", it.est5)
				if it.est5 >= 1 && it.snap.Reset5hAt != nil && it.snap.Reset5hAt.After(now) {
					p += " (" + formatCountdown(it.snap.Reset5hAt.Sub(now)) + ")"
				}
				parts = append(parts, p)
			}
			if it.snap.HasWeeklyWindow {
				p := fmt.Sprintf("Wk %.0f%% (%.0f%% left", it.estW, it.plan.RemainingWeeklyPct)
				if it.snap.ResetWeeklyAt != nil && it.snap.ResetWeeklyAt.After(now) {
					p += ", " + formatCountdown(it.snap.ResetWeeklyAt.Sub(now))
				}
				p += ")"
				parts = append(parts, p)
			}
			if it.monthly != nil && it.snap.HasMonthlyWindow {
				p := fmt.Sprintf("Mo %.0f%% (%.0f%% left", it.snap.UsedMonthlyPct, it.monthly.RemainingMonthlyPct)
				if it.snap.ResetMonthlyAt != nil && it.snap.ResetMonthlyAt.After(now) {
					p += ", " + formatCountdown(it.snap.ResetMonthlyAt.Sub(now))
				}
				p += ")"
				parts = append(parts, p)
			}
			lines := []string{"• " + label + ": " + strings.Join(parts, " | ")}
			if mb.IncludeWeeklyPlan && it.snap.HasWeeklyWindow {
				lines = append(lines, "  ↳ "+formatWeeklyPlanLine(it.plan, mb.IncludeWorkHours, false))
			}
			if mb.IncludeMonthlyPlan && it.monthly != nil && it.snap.HasMonthlyWindow {
				lines = append(lines, "  ↳ "+formatMonthlyPlanLine(*it.monthly, mb.IncludeWorkHours, false))
			}
			sections = append(sections, strings.Join(lines, "\n"))
		}
	}

	if len(overnight) > 0 {
		display := collapseSupersededWarnings(overnight)
		ovLines := make([]string, 0, len(display)+1)
		ovLines = append(ovLines, fmt.Sprintf("🌙 Overnight alerts (%d)", len(display)))
		for _, a := range display {
			ovLines = append(ovLines, formatBullet(a))
		}
		sections = append(sections, strings.Join(ovLines, "\n"))
	}

	if len(sections) == 0 {
		return "", "", false
	}
	title = fmt.Sprintf("Morning status · %s", now.In(cfg.Location()).Format("Mon Jan 2"))
	sep := "\n"
	if mb.Format == "detailed" {
		sep = "\n\n"
	}
	return title, strings.Join(sections, sep), true
}

// SendMorningBriefIfDue sends the scheduled morning status brief once per day inside a 2-hour window
// after MorningBriefScheduledTime, merging overnight queued alerts when enabled.
func (e *Engine) SendMorningBriefIfDue(ctx context.Context, now time.Time) (string, error) {
	cfg := e.getConfig()
	mb := cfg.Alerts.MorningBrief
	if !mb.Enabled || !cfg.Telegram.Enabled || e.notifier == nil {
		return "disabled", nil
	}
	sched := MorningBriefScheduledTime(cfg, now)
	if now.Before(sched) || now.Sub(sched) > 2*time.Hour {
		return "not_due", nil
	}
	dedupeKey := e.morningBriefDedupeKey(cfg, now)
	if exists, err := e.store.HasAlertDedupeKey(dedupeKey); err != nil || exists {
		return "duplicate", err
	}

	var overnight []store.AlertRecord
	if mb.MergeOvernight {
		queued, _ := e.store.ListQueuedQuietAlerts()
		if len(queued) > 0 {
			extra, _ := e.store.ListPendingAlerts("pending_batch", "pending_reset_group")
			overnight = append(append([]store.AlertRecord(nil), queued...), extra...)
		}
	}

	title, body, hasContent := e.BuildMorningBrief(now, &mb, overnight)
	if !hasContent {
		return "empty", nil
	}

	silent := mb.Silent
	for _, a := range overnight {
		if a.Severity == "critical" || a.Rule == "reset_5h_fast" {
			silent = false
			break
		}
	}

	inserted, id, err := e.store.InsertAlert(store.AlertRecord{
		DedupeKey: dedupeKey,
		TS:        now,
		Provider:  "system",
		Rule:      "morning_brief",
		Severity:  "info",
		Title:     title,
		Body:      body,
		Status:    "sent",
	})
	if err != nil || !inserted {
		return "duplicate", err
	}

	if err := e.sendFormatted(ctx, "info", "morning_brief", title, body, silent); err != nil {
		_ = e.store.UpdateAlertStatus(id, "queued_quiet", nil)
		_ = e.store.InsertActivityLog(store.ActivityLog{
			TS:       now,
			Level:    "error",
			Provider: "system",
			Source:   "alerts",
			Summary:  "Morning brief delivery failed",
			Details:  err.Error(),
		})
		return "queued_quiet", err
	}

	t := now.UTC()
	_ = e.store.UpdateAlertStatus(id, "sent", &t)
	for _, a := range overnight {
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
	return "sent", nil
}

// SendMorningBriefNow sends a manual preview/test morning brief without consuming today's scheduled slot.
func (e *Engine) SendMorningBriefNow(ctx context.Context, now time.Time, override *config.MorningBriefConfig) (string, error) {
	cfg := e.getConfig()
	if !cfg.Telegram.Enabled || e.notifier == nil {
		return "suppressed", nil
	}
	mb := cfg.Alerts.MorningBrief
	if override != nil {
		mb = *override
		_ = mb.Validate()
	}
	title, body, hasContent := e.BuildMorningBrief(now, &mb, nil)
	if !hasContent {
		return "empty", nil
	}
	dedupeKey := fmt.Sprintf("manual-morning-brief-%d", now.UnixNano())
	inserted, id, err := e.store.InsertAlert(store.AlertRecord{
		DedupeKey: dedupeKey,
		TS:        now,
		Provider:  "system",
		Rule:      "morning_brief",
		Severity:  "info",
		Title:     title,
		Body:      body,
		Status:    "sent",
	})
	if err != nil || !inserted {
		return "duplicate", err
	}
	if err := e.sendFormatted(ctx, "info", "morning_brief", title, body, mb.Silent); err != nil {
		_ = e.store.UpdateAlertStatus(id, "suppressed", nil)
		return "error", err
	}
	t := now.UTC()
	_ = e.store.UpdateAlertStatus(id, "sent", &t)
	return "sent", nil
}

func isInactiveBucket(snap store.QuotaSnapshot, est5, estW float64) bool {
	if est5 >= 1 || estW >= 1 || snap.Used5hPct >= 1 || snap.UsedWeeklyPct >= 1 || snap.UsedMonthlyPct >= 1 {
		return false
	}
	if snap.Reset5hAt != nil && snap.Reset5hAt.Year() > 1971 {
		return false
	}
	if snap.ResetWeeklyAt != nil && snap.ResetWeeklyAt.Year() > 1971 {
		return false
	}
	if snap.ResetMonthlyAt != nil && snap.ResetMonthlyAt.Year() > 1971 {
		return false
	}
	return true
}

func formatWeeklyPlanLine(wp analytics.WeeklyPlan, includeWorkHours, detailed bool) string {
	if wp.PctToBurn <= 0 {
		return fmt.Sprintf("Wk: On target (<%.0f%% left)", wp.TargetRemainingPct)
	}
	if !wp.Has5hPlanner {
		if includeWorkHours && wp.EstCodingHoursNeeded > 0 {
			return fmt.Sprintf("Wk: ~%s coding to hit <%.0f%% (no 5h cap)", formatHours(wp.EstCodingHoursNeeded), wp.TargetRemainingPct)
		}
		return fmt.Sprintf("Wk: %.0f%% to burn (no 5h cap)", wp.PctToBurn)
	}
	blockWord := "blocks"
	if wp.Full5hResetsNeeded == 1 {
		blockWord = "block"
	}
	spanText := formatHours(wp.SpanHoursNeeded) + " span"
	if detailed {
		spanText = fmt.Sprintf("%s span (%.0fh full)", formatHours(wp.SpanHoursNeeded), wp.FullBlockSpanHours)
	}
	workText := ""
	if includeWorkHours && wp.EstCodingHoursNeeded > 0 {
		workText = fmt.Sprintf(" (~%s coding)", formatHours(wp.EstCodingHoursNeeded))
	}
	prefix := "Wk:"
	if detailed {
		prefix = fmt.Sprintf("Wk plan (<%.0f%%):", wp.TargetRemainingPct)
	}
	fitText := ""
	if wp.Realistic5hBlocksFit > 0 {
		fitText = fmt.Sprintf(" · %d fit", wp.Realistic5hBlocksFit)
		if detailed {
			fitText = fmt.Sprintf(" · %d waking fit", wp.Realistic5hBlocksFit)
		}
	}
	return fmt.Sprintf("%s ~%d×5h %s · %s%s%s", prefix, wp.Full5hResetsNeeded, blockWord, spanText, workText, fitText)
}

func formatMonthlyPlanLine(mp analytics.MonthlyPlan, includeWorkHours, detailed bool) string {
	if mp.PctToBurn <= 0 {
		return fmt.Sprintf("Mo: On target (<%.0f%% left)", mp.TargetRemainingPct)
	}
	span := formatWeekDaySpan(mp.SpanFullWeeks, mp.SpanRemainderDays, mp.SpanDaysNeeded)
	extra := ""
	if includeWorkHours && mp.EstCodingHoursNeeded > 0 {
		extra += fmt.Sprintf(" · ~%s coding", formatHours(mp.EstCodingHoursNeeded))
	}
	if mp.WeeklyCyclesFit > 0 {
		if detailed {
			extra += fmt.Sprintf(" · %d weekly cycles fit", mp.WeeklyCyclesFit)
		} else {
			extra += fmt.Sprintf(" · %d fit", mp.WeeklyCyclesFit)
		}
	}
	prefix := "Mo:"
	if detailed {
		prefix = fmt.Sprintf("Mo plan (<%.0f%%):", mp.TargetRemainingPct)
	}
	return fmt.Sprintf("%s ~%.1f wks · %s%s", prefix, mp.ExactWeeklyChunksNeeded, span, extra)
}

func formatWeekDaySpan(fullWeeks, remDays int, totalDays float64) string {
	dRound := math.Max(1, math.Round(totalDays))
	if fullWeeks > 0 && remDays > 0 {
		return fmt.Sprintf("%dw+%dd (%.0fd)", fullWeeks, remDays, dRound)
	}
	if fullWeeks > 0 {
		return fmt.Sprintf("%dw (%.0fd)", fullWeeks, dRound)
	}
	return fmt.Sprintf("%.0fd", dRound)
}

func formatCountdown(d time.Duration) string {
	if d <= 0 {
		return "soon"
	}
	if d >= 48*time.Hour {
		days := int(d.Hours()) / 24
		remH := int(d.Hours()) % 24
		if remH == 0 {
			return fmt.Sprintf("%dd", days)
		}
		return fmt.Sprintf("%dd%dh", days, remH)
	}
	if d >= time.Hour {
		h := int(d.Hours())
		m := int(d.Minutes()) % 60
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh%dm", h, m)
	}
	return fmt.Sprintf("%dm", int(math.Max(1, math.Round(d.Minutes()))))
}

func formatHours(h float64) string {
	if h < 10 {
		return fmt.Sprintf("%.1fh", h)
	}
	return fmt.Sprintf("%.0fh", math.Round(h))
}

func progressBar(pct float64) string {
	filled := int(math.Round(math.Max(0, math.Min(100, pct)) / 10.0))
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", 10-filled) + "]"
}
