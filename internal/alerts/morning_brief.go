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
	weights := analytics.LoadModelWeightMap(e.store)

	type renderedItem struct {
		display string
		snap    store.QuotaSnapshot
		est5    float64
		estW    float64
		estM    float64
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
		eval := analytics.EvaluateBucket(e.store, cfg, snap, allEvents, weights, now)
		if mb.HideInactiveBuckets && isInactiveBucket(snap, eval.Estimated5hPct, eval.EstimatedWeeklyPct) {
			continue
		}
		snapEff := snap
		snapEff.Has5hWindow = eval.Has5hWindow

		items = append(items, renderedItem{
			display: e.displayName(cfg, snap.Provider),
			snap:    snapEff,
			est5:    eval.Estimated5hPct,
			estW:    eval.EstimatedWeeklyPct,
			estM:    eval.EstimatedMonthly,
			plan:    eval.WeeklyPlan,
			monthly: eval.MonthlyPlan,
		})
		provCount[snap.Provider]++
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].display != items[j].display {
			return items[i].display < items[j].display
		}
		return items[i].snap.BucketGroup < items[j].snap.BucketGroup
	})

	itemMaxPct := func(it renderedItem) float64 {
		m := 0.0
		if mb.Include5h && it.snap.Has5hWindow && it.est5 > m {
			m = it.est5
		}
		if it.snap.HasWeeklyWindow && it.estW > m {
			m = it.estW
		}
		if it.monthly != nil && it.snap.HasMonthlyWindow && it.estM > m {
			m = it.estM
		}
		return m
	}

	itemLabel := func(it renderedItem, sep string) string {
		label := it.display
		if provCount[it.snap.Provider] > 1 && it.snap.BucketGroup != "" {
			if sep == "()" {
				label += " (" + it.snap.BucketGroup + ")"
			} else {
				label += sep + it.snap.BucketGroup
			}
		}
		return label
	}

	var sections []string
	switch mb.Format {
	case "executive":
		// Style 3: Executive summary pill strip + compact 5-block color meters + collapsible deep dive.
		var nCapped, nHigh, nMod, nReady int
		for _, it := range items {
			mp := itemMaxPct(it)
			switch {
			case mp >= 95:
				nCapped++
			case mp >= 80:
				nHigh++
			case mp >= 60:
				nMod++
			default:
				nReady++
			}
		}
		var pills []string
		if nCapped > 0 {
			pills = append(pills, fmt.Sprintf("🔴 %d capped", nCapped))
		}
		if nHigh > 0 {
			pills = append(pills, fmt.Sprintf("🟠 %d high", nHigh))
		}
		if nMod > 0 {
			pills = append(pills, fmt.Sprintf("🟡 %d moderate", nMod))
		}
		if nReady > 0 {
			pills = append(pills, fmt.Sprintf("🟢 %d ready", nReady))
		}
		if len(pills) > 0 {
			sections = append(sections, "📊 "+strings.Join(pills, " · "))
		}

		var planBullets []string
		for _, it := range items {
			label := itemLabel(it, " · ")
			dot := providerStatusDot(itemMaxPct(it), isInactiveBucket(it.snap, it.est5, it.estW))
			header := dot + " " + label
			if mb.Include5h && it.snap.Has5hWindow {
				if it.est5 >= 1 {
					h5 := fmt.Sprintf("5h %.0f%%", it.est5)
					if it.snap.Reset5hAt != nil && it.snap.Reset5hAt.After(now) {
						h5 += " (" + formatCountdown(it.snap.Reset5hAt.Sub(now)) + ")"
					}
					header += " · " + h5
				} else {
					header += " · 5h ready"
				}
			}
			lines := []string{header}
			if it.snap.HasWeeklyWindow {
				meta := fmt.Sprintf("%.0f%% left", it.plan.RemainingWeeklyPct)
				if it.snap.ResetWeeklyAt != nil && it.snap.ResetWeeklyAt.After(now) {
					meta += " · " + formatCountdown(it.snap.ResetWeeklyAt.Sub(now))
				}
				lines = append(lines, formatExecutiveBarLine("Wk", it.estW, meta))
			}
			if it.monthly != nil && it.snap.HasMonthlyWindow {
				meta := fmt.Sprintf("%.0f%% left", it.monthly.RemainingMonthlyPct)
				if it.snap.ResetMonthlyAt != nil && it.snap.ResetMonthlyAt.After(now) {
					meta += " · " + formatCountdown(it.snap.ResetMonthlyAt.Sub(now))
				}
				lines = append(lines, formatExecutiveBarLine("Mo", it.estM, meta))
			}
			sections = append(sections, strings.Join(lines, "\n"))

			var plans []string
			if mb.IncludeWeeklyPlan && it.snap.HasWeeklyWindow {
				plans = append(plans, formatWeeklyPlanLine(it.plan, mb.IncludeWorkHours, false))
			}
			if mb.IncludeMonthlyPlan && it.monthly != nil && it.snap.HasMonthlyWindow {
				plans = append(plans, formatMonthlyPlanLine(*it.monthly, mb.IncludeWorkHours, false))
			}
			if len(plans) > 0 {
				planBullets = append(planBullets, "▸ • "+label+": "+strings.Join(plans, " | "))
			}
		}
		if len(planBullets) > 0 {
			planBlock := append([]string{"▸ 📊 Burn Plans & Coding Hours"}, planBullets...)
			sections = append(sections, strings.Join(planBlock, "\n"))
		}

	case "color_blocks":
		// Style 1: 8-block colored emoji meters + collapsible per-provider plans.
		for _, it := range items {
			label := itemLabel(it, " · ")
			dot := providerStatusDot(itemMaxPct(it), isInactiveBucket(it.snap, it.est5, it.estW))
			lines := []string{dot + " " + label}
			if mb.Include5h && it.snap.Has5hWindow {
				suffix := "ready"
				if it.est5 >= 1 {
					suffix = ""
					if it.snap.Reset5hAt != nil && it.snap.Reset5hAt.After(now) {
						suffix = "⏳ " + formatCountdown(it.snap.Reset5hAt.Sub(now))
					}
				}
				lines = append(lines, formatColorBlocksLine("5h", it.est5, suffix))
			}
			if it.snap.HasWeeklyWindow {
				meta := fmt.Sprintf("%.0f%% left", it.plan.RemainingWeeklyPct)
				if it.snap.ResetWeeklyAt != nil && it.snap.ResetWeeklyAt.After(now) {
					meta += " · " + formatCountdown(it.snap.ResetWeeklyAt.Sub(now))
				}
				lines = append(lines, formatColorBlocksLine("Wk", it.estW, meta))
				if mb.IncludeWeeklyPlan {
					lines = append(lines, "▸ "+formatWeeklyPlanLine(it.plan, mb.IncludeWorkHours, true))
				}
			}
			if it.monthly != nil && it.snap.HasMonthlyWindow {
				meta := fmt.Sprintf("%.0f%% left", it.monthly.RemainingMonthlyPct)
				if it.snap.ResetMonthlyAt != nil && it.snap.ResetMonthlyAt.After(now) {
					meta += " · " + formatCountdown(it.snap.ResetMonthlyAt.Sub(now))
				}
				lines = append(lines, formatColorBlocksLine("Mo", it.estM, meta))
				if mb.IncludeMonthlyPlan {
					lines = append(lines, "▸ "+formatMonthlyPlanLine(*it.monthly, mb.IncludeWorkHours, true))
				}
			}
			sections = append(sections, strings.Join(lines, "\n"))
		}

	case "cards":
		// Style 2: Telegram <blockquote> cards per provider with traffic-light dots and aligned pill bars.
		for _, it := range items {
			label := itemLabel(it, " · ")
			dot := providerStatusDot(itemMaxPct(it), isInactiveBucket(it.snap, it.est5, it.estW))
			lines := []string{"┃ " + dot + " " + label}
			if mb.Include5h && it.snap.Has5hWindow {
				suffix := "ready"
				if it.est5 >= 1 {
					suffix = ""
					if it.snap.Reset5hAt != nil && it.snap.Reset5hAt.After(now) {
						suffix = formatCountdown(it.snap.Reset5hAt.Sub(now))
					}
				}
				lines = append(lines, "┃ "+formatPillBarLine("5h", it.est5, suffix))
			}
			if it.snap.HasWeeklyWindow {
				meta := fmt.Sprintf("%.0f%% left", it.plan.RemainingWeeklyPct)
				if it.snap.ResetWeeklyAt != nil && it.snap.ResetWeeklyAt.After(now) {
					meta += " · " + formatCountdown(it.snap.ResetWeeklyAt.Sub(now))
				}
				lines = append(lines, "┃ "+formatPillBarLine("Wk", it.estW, meta))
				if mb.IncludeWeeklyPlan {
					lines = append(lines, "┃ ↳ "+formatWeeklyPlanLine(it.plan, mb.IncludeWorkHours, false))
				}
			}
			if it.monthly != nil && it.snap.HasMonthlyWindow {
				meta := fmt.Sprintf("%.0f%% left", it.monthly.RemainingMonthlyPct)
				if it.snap.ResetMonthlyAt != nil && it.snap.ResetMonthlyAt.After(now) {
					meta += " · " + formatCountdown(it.snap.ResetMonthlyAt.Sub(now))
				}
				lines = append(lines, "┃ "+formatPillBarLine("Mo", it.estM, meta))
				if mb.IncludeMonthlyPlan {
					lines = append(lines, "┃ ↳ "+formatMonthlyPlanLine(*it.monthly, mb.IncludeWorkHours, false))
				}
			}
			sections = append(sections, strings.Join(lines, "\n"))
		}

	case "detailed":
		for _, it := range items {
			label := itemLabel(it, " · ")
			lines := []string{"🔷 " + label}
			if mb.Include5h && it.snap.Has5hWindow {
				suffix := "ready"
				if it.est5 >= 1 {
					suffix = ""
					if it.snap.Reset5hAt != nil && it.snap.Reset5hAt.After(now) {
						suffix = "resets in " + formatCountdown(it.snap.Reset5hAt.Sub(now))
					}
				}
				lines = append(lines, formatBarLine("5h", it.est5, suffix))
			}
			if it.snap.HasWeeklyWindow {
				meta := fmt.Sprintf("%.0f%% left", it.plan.RemainingWeeklyPct)
				if it.snap.ResetWeeklyAt != nil && it.snap.ResetWeeklyAt.After(now) {
					meta += " · " + formatCountdown(it.snap.ResetWeeklyAt.Sub(now))
				}
				lines = append(lines, formatBarLine("Wk", it.estW, meta))
				if mb.IncludeWeeklyPlan {
					lines = append(lines, "↳ "+formatWeeklyPlanLine(it.plan, mb.IncludeWorkHours, true))
				}
			}
			if it.monthly != nil && it.snap.HasMonthlyWindow {
				meta := fmt.Sprintf("%.0f%% left", it.monthly.RemainingMonthlyPct)
				if it.snap.ResetMonthlyAt != nil && it.snap.ResetMonthlyAt.After(now) {
					meta += " · " + formatCountdown(it.snap.ResetMonthlyAt.Sub(now))
				}
				lines = append(lines, formatBarLine("Mo", it.estM, meta))
				if mb.IncludeMonthlyPlan {
					lines = append(lines, "↳ "+formatMonthlyPlanLine(*it.monthly, mb.IncludeWorkHours, true))
				}
			}
			sections = append(sections, strings.Join(lines, "\n"))
		}

	default: // compact
		for _, it := range items {
			label := itemLabel(it, "()")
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
				p := fmt.Sprintf("Mo %.0f%% (%.0f%% left", it.estM, it.monthly.RemainingMonthlyPct)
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
		switch mb.Format {
		case "executive", "color_blocks":
			ovLines := make([]string, 0, len(display)+1)
			ovLines = append(ovLines, fmt.Sprintf("▸ 🌙 Overnight alerts (%d)", len(display)))
			for _, a := range display {
				for _, bl := range strings.Split(formatBullet(a), "\n") {
					ovLines = append(ovLines, "▸ "+bl)
				}
			}
			sections = append(sections, strings.Join(ovLines, "\n"))
		case "cards":
			ovLines := make([]string, 0, len(display)+1)
			ovLines = append(ovLines, fmt.Sprintf("┃ 🌙 Overnight alerts (%d)", len(display)))
			for _, a := range display {
				for _, bl := range strings.Split(formatBullet(a), "\n") {
					ovLines = append(ovLines, "┃ "+bl)
				}
			}
			sections = append(sections, strings.Join(ovLines, "\n"))
		default:
			ovLines := make([]string, 0, len(display)+1)
			ovLines = append(ovLines, fmt.Sprintf("🌙 Overnight alerts (%d)", len(display)))
			for _, a := range display {
				ovLines = append(ovLines, formatBullet(a))
			}
			sections = append(sections, strings.Join(ovLines, "\n"))
		}
	}

	if len(sections) == 0 {
		return "", "", false
	}
	title = fmt.Sprintf("Morning status · %s", now.In(cfg.Location()).Format("Mon Jan 2"))
	sep := "\n\n"
	if mb.Format == "compact" {
		sep = "\n"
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
	rangeText := ""
	if wp.Full5hResetsLow > 0 && wp.Full5hResetsHigh > wp.Full5hResetsLow {
		rangeText = fmt.Sprintf(" (%d–%d)", wp.Full5hResetsLow, wp.Full5hResetsHigh)
	}
	ratioText := ""
	if detailed && wp.Ratio5hToWeekly != nil {
		ratioText = fmt.Sprintf(" · 1:5h=%.0f%% wk (%.0f–%.0f%%)", wp.Ratio5hToWeekly.MidPct, wp.Ratio5hToWeekly.LowPct, wp.Ratio5hToWeekly.HighPct)
	}
	return fmt.Sprintf("%s ~%d×5h %s%s · %s%s%s%s", prefix, wp.Full5hResetsNeeded, blockWord, rangeText, spanText, workText, fitText, ratioText)
}

func formatMonthlyPlanLine(mp analytics.MonthlyPlan, includeWorkHours, detailed bool) string {
	if mp.PctToBurn <= 0 {
		return fmt.Sprintf("Mo: On target (<%.0f%% left)", mp.TargetRemainingPct)
	}
	span := formatWeekDaySpan(mp.SpanFullWeeks, mp.SpanRemainderDays, mp.SpanDaysNeeded)
	extra := ""
	if mp.Full5hBlocksMid > 0 {
		if mp.Full5hBlocksHigh > mp.Full5hBlocksLow && mp.Full5hBlocksLow > 0 {
			extra += fmt.Sprintf(" · ~%d×5h (%d–%d)", mp.Full5hBlocksMid, mp.Full5hBlocksLow, mp.Full5hBlocksHigh)
		} else {
			extra += fmt.Sprintf(" · ~%d×5h", mp.Full5hBlocksMid)
		}
	}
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
	if mp.WeeklyCapConstrains {
		extra += " · wk-capped"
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

func clampMeterPct(pct float64) float64 {
	return math.Max(0, math.Min(100, pct))
}

func statusDot(pct float64) string {
	p := clampMeterPct(pct)
	switch {
	case p >= 95:
		return "🔴"
	case p >= 80:
		return "🟠"
	case p >= 60:
		return "🟡"
	default:
		return "🟢"
	}
}

func providerStatusDot(maxPct float64, inactive bool) string {
	if inactive {
		return "⚪"
	}
	return statusDot(maxPct)
}

func colorSquare(pct float64) string {
	p := clampMeterPct(pct)
	switch {
	case p >= 95:
		return "🟥"
	case p >= 80:
		return "🟧"
	case p >= 60:
		return "🟨"
	default:
		return "🟩"
	}
}

func colorSquareBar(pct float64, width int) string {
	p := clampMeterPct(pct)
	filled := int(math.Round(p / 100.0 * float64(width)))
	if p >= 1 && filled == 0 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	return strings.Repeat(colorSquare(p), filled) + strings.Repeat("⬜", width-filled)
}

func pillBar(pct float64) string {
	filled := int(math.Round(clampMeterPct(pct) / 10.0))
	return strings.Repeat("▰", filled) + strings.Repeat("▱", 10-filled)
}

func progressBar(pct float64) string {
	filled := int(math.Round(clampMeterPct(pct) / 10.0))
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", 10-filled) + "]"
}

func formatBarLine(label string, pct float64, suffix string) string {
	clamped := clampMeterPct(pct)
	base := fmt.Sprintf("%-2s %s %3.0f%%", label, progressBar(clamped), clamped)
	if strings.TrimSpace(suffix) == "" {
		return base
	}
	return base + " · " + strings.TrimSpace(suffix)
}

func formatPillBarLine(label string, pct float64, suffix string) string {
	clamped := clampMeterPct(pct)
	base := fmt.Sprintf("%-2s %s %3.0f%%", label, pillBar(clamped), clamped)
	if strings.TrimSpace(suffix) == "" {
		return base
	}
	return base + " · " + strings.TrimSpace(suffix)
}

func formatColorBlocksLine(label string, pct float64, suffix string) string {
	clamped := clampMeterPct(pct)
	base := fmt.Sprintf("%-2s %s %3.0f%%", label, colorSquareBar(clamped, 8), clamped)
	if strings.TrimSpace(suffix) == "" {
		return base
	}
	return base + " · " + strings.TrimSpace(suffix)
}

func formatExecutiveBarLine(label string, pct float64, suffix string) string {
	clamped := clampMeterPct(pct)
	base := fmt.Sprintf("%s %-2s %3.0f%%", colorSquareBar(clamped, 5), label, clamped)
	if strings.TrimSpace(suffix) == "" {
		return base
	}
	return base + " · " + strings.TrimSpace(suffix)
}

// FormatQuotaLine renders a single quota meter line matching the configured Telegram notification style.
func FormatQuotaLine(style, label string, pct float64, suffix string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "color_blocks":
		return formatColorBlocksLine(label, pct, suffix)
	case "cards":
		clamped := clampMeterPct(pct)
		base := fmt.Sprintf("%s %-2s %s %3.0f%%", statusDot(clamped), label, pillBar(clamped), clamped)
		if strings.TrimSpace(suffix) == "" {
			return base
		}
		return base + " · " + strings.TrimSpace(suffix)
	case "detailed":
		return formatBarLine(label, pct, suffix)
	case "compact":
		clamped := clampMeterPct(pct)
		base := fmt.Sprintf("%s %-2s %.0f%%", statusDot(clamped), label, clamped)
		if strings.TrimSpace(suffix) == "" {
			return base
		}
		return base + " · " + strings.TrimSpace(suffix)
	default: // executive
		return formatExecutiveBarLine(label, pct, suffix)
	}
}

func formatAlertBodyForStyle(style string, lines []string) string {
	if strings.ToLower(strings.TrimSpace(style)) != "cards" {
		return strings.Join(lines, "\n")
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "💡 ") || strings.HasPrefix(t, "┃ ") || strings.HasPrefix(t, "▸ ") {
			out = append(out, l)
		} else {
			out = append(out, "┃ "+l)
		}
	}
	return strings.Join(out, "\n")
}
