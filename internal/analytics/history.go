package analytics

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// QuotaPeriodEntry represents a single historical or currently active weekly or monthly usage cycle
// for one (provider, bucket_group).
type QuotaPeriodEntry struct {
	Provider              string                    `json:"provider"`
	BucketGroup           string                    `json:"bucket_group"`
	PeriodType            string                    `json:"period_type"` // "weekly" | "monthly"
	PeriodKey             string                    `json:"period_key"`
	PeriodLabel           string                    `json:"period_label"`
	StartAt               time.Time                 `json:"start_at"`
	EndAt                 time.Time                 `json:"end_at"`
	IsCurrent             bool                      `json:"is_current"`
	IsDerived             bool                      `json:"is_derived"` // true for monthly rollups of weekly-only plans
	PeakUsedPct           float64                   `json:"peak_used_pct"`
	EffectiveUsedPct      float64                   `json:"effective_used_pct,omitempty"`
	BonusFreedPct         float64                   `json:"bonus_freed_pct,omitempty"`
	UnusedPct             float64                   `json:"unused_pct"`
	SnapshotCount         int                       `json:"snapshot_count"`
	WeeklyCyclesCount     int                       `json:"weekly_cycles_count,omitempty"`
	FiveHourCyclesActive  int                       `json:"five_hour_cycles_active,omitempty"`
	MonthlyMaxedOut       bool                      `json:"monthly_maxed_out,omitempty"`
	SpecialResetsCount    int                       `json:"special_resets_count,omitempty"`
	GoodwillResetsCount   int                       `json:"goodwill_resets_count,omitempty"`
	CreditResetsCount     int                       `json:"credit_resets_count,omitempty"`
	EarlyResetsCount      int                       `json:"early_resets_count,omitempty"`
	InterruptedEarly      bool                      `json:"interrupted_early,omitempty"`
	ElapsedBeforeResetPct float64                   `json:"elapsed_before_reset_pct,omitempty"`
	PaceNormalizedPct     float64                   `json:"pace_normalized_pct,omitempty"`
	SpecialResets         []store.SpecialResetEvent `json:"special_resets,omitempty"`
	TrackedTokens         int64                     `json:"tracked_tokens"`
	APIEquivUSD           float64                   `json:"api_equiv_usd"`
	ActiveDays            int                       `json:"active_days"`
	ActiveHours           float64                   `json:"active_hours"`
}

// BucketPeriodHistory bundles historical weekly and monthly cycles for one bucket.
type BucketPeriodHistory struct {
	Provider         string             `json:"provider"`
	DisplayName      string             `json:"display_name"`
	BucketGroup      string             `json:"bucket_group"`
	HasWeeklyWindow  bool               `json:"has_weekly_window"`
	HasMonthlyWindow bool               `json:"has_monthly_window"`
	WeeklyCycles     []QuotaPeriodEntry `json:"weekly_cycles"`
	MonthlyCycles    []QuotaPeriodEntry `json:"monthly_cycles"`
}

func quantizeTime(t time.Time, step time.Duration) time.Time {
	sec := int64(step.Seconds())
	if sec <= 0 {
		return t.UTC()
	}
	u := t.UTC().Unix()
	rounded := ((u + sec/2) / sec) * sec
	return time.Unix(rounded, 0).UTC()
}

func billingMonthRange(t time.Time, billingDay int, loc *time.Location) (key string, start, end time.Time) {
	if loc == nil {
		loc = time.UTC
	}
	if billingDay < 1 || billingDay > 28 {
		billingDay = 1
	}
	lt := t.In(loc)
	start = time.Date(lt.Year(), lt.Month(), billingDay, 0, 0, 0, 0, loc)
	if lt.Before(start) {
		start = start.AddDate(0, -1, 0)
	}
	end = start.AddDate(0, 1, 0)
	key = start.Format("2006-01")
	return key, start.UTC(), end.UTC()
}

func calendarWeekRange(t time.Time, loc *time.Location) (key string, start, end time.Time) {
	if loc == nil {
		loc = time.UTC
	}
	lt := t.In(loc)
	offset := (int(lt.Weekday()) + 6) % 7 // Monday = 0
	startLocal := time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -offset)
	endLocal := startLocal.AddDate(0, 0, 7)
	return startLocal.Format("2006-01-02"), startLocal.UTC(), endLocal.UTC()
}

func formatPeriodLabel(periodType string, start, end time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	s := start.In(loc)
	e := end.In(loc)
	if periodType == "monthly" {
		if s.Day() == 1 {
			return s.Format("Jan 2006")
		}
		return fmt.Sprintf("%s – %s", s.Format("Jan 2"), e.Add(-time.Second).Format("Jan 2, 2006"))
	}
	if s.Year() != e.Year() {
		return fmt.Sprintf("%s – %s", s.Format("Jan 2, 2006"), e.Format("Jan 2, 2006"))
	}
	return fmt.Sprintf("%s – %s", s.Format("Jan 2"), e.Format("Jan 2"))
}

// BuildQuotaPeriodHistory reconstructs historical and current weekly & monthly cycles per bucket
// from both archived quota_period_history records and raw quota_snapshots, enriched with local usage stats.
func BuildQuotaPeriodHistory(
	s *store.Store,
	cfg *config.Config,
	latestSnaps []store.QuotaSnapshot,
	evals map[string]BucketEvaluation,
	now time.Time,
	limitPerPeriod int,
) []BucketPeriodHistory {
	if limitPerPeriod <= 0 {
		limitPerPeriod = 24
	}
	loc := time.UTC
	if cfg != nil {
		loc = cfg.Location()
	}

	since365 := now.AddDate(-1, 0, 0)
	allSnaps, _ := s.ListQuotaSnapshotsSince(since365)
	archived, _ := s.ListQuotaPeriodRecords("", "", "")
	allEvents, _ := s.ListUsageEventsSince("", since365)
	specialResets, _ := s.ListSpecialResets("", "", since365, 500)
	if len(specialResets) == 0 && len(allSnaps) > 1 {
		if n, berr := BackfillSpecialResetsFromSnapshots(s, since365); berr == nil && n > 0 {
			specialResets, _ = s.ListSpecialResets("", "", since365, 500)
		}
	}
	specialByBucket := map[string][]store.SpecialResetEvent{}
	for _, sr := range specialResets {
		k := sr.Provider + "|" + sr.BucketGroup
		specialByBucket[k] = append(specialByBucket[k], sr)
	}

	// Index authoritative buckets from latestSnaps + any buckets seen in archived history.
	type bucketMeta struct {
		provider, bucket string
		hasW, hasM       bool
	}
	bucketMap := map[string]*bucketMeta{}
	for _, sn := range latestSnaps {
		k := sn.Provider + "|" + sn.BucketGroup
		bucketMap[k] = &bucketMeta{
			provider: sn.Provider,
			bucket:   sn.BucketGroup,
			hasW:     sn.HasWeeklyWindow,
			hasM:     sn.HasMonthlyWindow,
		}
	}
	for _, ar := range archived {
		k := ar.Provider + "|" + ar.BucketGroup
		bm, ok := bucketMap[k]
		if !ok {
			bm = &bucketMeta{provider: ar.Provider, bucket: ar.BucketGroup}
			bucketMap[k] = bm
		}
		switch ar.PeriodType {
		case "weekly":
			bm.hasW = true
		case "monthly":
			bm.hasM = true
		}
	}

	snapsByBucket := map[string][]store.QuotaSnapshot{}
	for _, sn := range allSnaps {
		k := sn.Provider + "|" + sn.BucketGroup
		if _, ok := bucketMap[k]; !ok {
			continue
		}
		snapsByBucket[k] = append(snapsByBucket[k], sn)
	}
	archivedByBucket := map[string][]store.QuotaPeriodRecord{}
	for _, ar := range archived {
		k := ar.Provider + "|" + ar.BucketGroup
		archivedByBucket[k] = append(archivedByBucket[k], ar)
	}
	eventsByProvider := map[string][]store.UsageEvent{}
	for _, ev := range allEvents {
		eventsByProvider[ev.Provider] = append(eventsByProvider[ev.Provider], ev)
	}

	keys := make([]string, 0, len(bucketMap))
	for k := range bucketMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]BucketPeriodHistory, 0, len(keys))
	for _, k := range keys {
		bm := bucketMap[k]
		pc := config.ProviderConf{}
		if cfg != nil {
			pc = cfg.Providers[bm.provider]
		}
		display := pc.DisplayName
		if display == "" {
			display = bm.provider
		}
		billingDay := pc.BillingResetDay
		if billingDay < 1 || billingDay > 28 {
			billingDay = 1
		}

		snaps := snapsByBucket[k]
		sort.Slice(snaps, func(i, j int) bool { return snaps[i].TS.Before(snaps[j].TS) })

		eval := evals[k]
		weekly := buildWeeklyCyclesForBucket(bm.provider, bm.bucket, snaps, archivedByBucket[k], eval, loc, now)
		monthly := buildMonthlyCyclesForBucket(bm.provider, bm.bucket, bm.hasM, billingDay, snaps, archivedByBucket[k], weekly, eval, loc, now)

		// Attach special resets (goodwill, user_credit, early_unscheduled) to cycles so analytics
		// reflect bonus freed quota and fairly score cycles interrupted early by resets.
		attachSpecialResetsToCycles(weekly, specialByBucket[k], snaps, "weekly", loc)
		attachSpecialResetsToCycles(monthly, specialByBucket[k], snaps, "monthly", loc)

		// Enrich cycles with bucket-matched usage_events (tokens, API USD, active days & hours).
		provEvents := eventsByProvider[bm.provider]
		var bucketEvents []store.UsageEvent
		for _, ev := range provEvents {
			if EventMatchesBucket(bm.provider, bm.bucket, ev.Model) {
				bucketEvents = append(bucketEvents, ev)
			}
		}
		enrichPeriodUsage(weekly, bucketEvents, loc)
		enrichPeriodUsage(monthly, bucketEvents, loc)

		if len(weekly) > limitPerPeriod {
			weekly = weekly[:limitPerPeriod]
		}
		if len(monthly) > limitPerPeriod {
			monthly = monthly[:limitPerPeriod]
		}

		out = append(out, BucketPeriodHistory{
			Provider:         bm.provider,
			DisplayName:      display,
			BucketGroup:      bm.bucket,
			HasWeeklyWindow:  bm.hasW,
			HasMonthlyWindow: bm.hasM,
			WeeklyCycles:     weekly,
			MonthlyCycles:    monthly,
		})
	}
	return out
}

func buildWeeklyCyclesForBucket(
	provider, bucket string,
	snaps []store.QuotaSnapshot,
	archived []store.QuotaPeriodRecord,
	eval BucketEvaluation,
	loc *time.Location,
	now time.Time,
) []QuotaPeriodEntry {
	type cycleAcc struct {
		entry   QuotaPeriodEntry
		slots5h map[string]bool
	}
	cycles := map[string]*cycleAcc{}

	mergeRecord := func(key string, start, end time.Time, peak float64, snapCnt, c5h int, maxedMo bool) {
		c, ok := cycles[key]
		if !ok {
			c = &cycleAcc{
				entry: QuotaPeriodEntry{
					Provider:    provider,
					BucketGroup: bucket,
					PeriodType:  "weekly",
					PeriodKey:   key,
					StartAt:     start,
					EndAt:       end,
				},
				slots5h: map[string]bool{},
			}
			cycles[key] = c
		}
		if start.Before(c.entry.StartAt) {
			c.entry.StartAt = start
		}
		if end.After(c.entry.EndAt) {
			c.entry.EndAt = end
		}
		if peak > c.entry.PeakUsedPct {
			c.entry.PeakUsedPct = peak
		}
		if snapCnt > c.entry.SnapshotCount {
			c.entry.SnapshotCount = snapCnt
		}
		if c5h > c.entry.FiveHourCyclesActive {
			c.entry.FiveHourCyclesActive = c5h
		}
		if maxedMo {
			c.entry.MonthlyMaxedOut = true
		}
	}

	for _, ar := range archived {
		if ar.PeriodType != "weekly" {
			continue
		}
		mergeRecord(ar.PeriodKey, ar.StartAt, ar.EndAt, clamp(ar.PeakUsedPct, 0, 100), ar.SnapshotCount, ar.FiveHourCyclesActive, ar.MonthlyMaxedOut)
	}

	for _, sn := range snaps {
		if !sn.HasWeeklyWindow {
			continue
		}
		var key string
		var startAt, endAt time.Time
		if sn.ResetWeeklyAt != nil && sn.ResetWeeklyAt.Year() > 1971 {
			endAt = quantizeTime(*sn.ResetWeeklyAt, 6*time.Hour)
			startAt = endAt.Add(-7 * 24 * time.Hour)
			key = endAt.In(loc).Format("2006-01-02")
		} else {
			key, startAt, endAt = calendarWeekRange(sn.TS, loc)
		}
		c, ok := cycles[key]
		if !ok {
			c = &cycleAcc{
				entry: QuotaPeriodEntry{
					Provider:    provider,
					BucketGroup: bucket,
					PeriodType:  "weekly",
					PeriodKey:   key,
					StartAt:     startAt,
					EndAt:       endAt,
				},
				slots5h: map[string]bool{},
			}
			cycles[key] = c
		}
		c.entry.SnapshotCount++
		if u := clamp(sn.UsedWeeklyPct, 0, 100); u > c.entry.PeakUsedPct {
			c.entry.PeakUsedPct = u
		}
		if sn.HasMonthlyWindow && sn.UsedMonthlyPct >= 95.0 {
			c.entry.MonthlyMaxedOut = true
		}
		if sn.Has5hWindow && sn.Used5hPct >= 5.0 {
			var slotKey string
			if sn.Reset5hAt != nil && sn.Reset5hAt.Year() > 1971 {
				slotKey = quantizeTime(*sn.Reset5hAt, 30*time.Minute).Format(time.RFC3339)
			} else {
				slotKey = sn.TS.UTC().Truncate(5 * time.Hour).Format(time.RFC3339)
			}
			c.slots5h[slotKey] = true
			if len(c.slots5h) > c.entry.FiveHourCyclesActive {
				c.entry.FiveHourCyclesActive = len(c.slots5h)
			}
		}
	}

	out := make([]QuotaPeriodEntry, 0, len(cycles))
	for _, c := range cycles {
		e := c.entry
		e.IsCurrent = now.Before(e.EndAt) && !now.Before(e.StartAt)
		if e.IsCurrent && eval.EstimatedWeeklyPct > e.PeakUsedPct {
			e.PeakUsedPct = clamp(eval.EstimatedWeeklyPct, 0, 100)
		}
		e.PeakUsedPct = round1(clamp(e.PeakUsedPct, 0, 100))
		e.UnusedPct = round1(math.Max(0, 100.0-e.PeakUsedPct))
		e.PeriodLabel = formatPeriodLabel("weekly", e.StartAt, e.EndAt, loc)
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].EndAt.Equal(out[j].EndAt) {
			return out[i].EndAt.After(out[j].EndAt)
		}
		return out[i].PeriodKey > out[j].PeriodKey
	})
	return out
}

func buildMonthlyCyclesForBucket(
	provider, bucket string,
	hasNativeMonthly bool,
	billingDay int,
	snaps []store.QuotaSnapshot,
	archived []store.QuotaPeriodRecord,
	weeklyCycles []QuotaPeriodEntry,
	eval BucketEvaluation,
	loc *time.Location,
	now time.Time,
) []QuotaPeriodEntry {
	if hasNativeMonthly {
		cycles := map[string]*QuotaPeriodEntry{}
		for _, ar := range archived {
			if ar.PeriodType != "monthly" {
				continue
			}
			e := QuotaPeriodEntry{
				Provider:             provider,
				BucketGroup:          bucket,
				PeriodType:           "monthly",
				PeriodKey:            ar.PeriodKey,
				StartAt:              ar.StartAt,
				EndAt:                ar.EndAt,
				PeakUsedPct:          clamp(ar.PeakUsedPct, 0, 100),
				SnapshotCount:        ar.SnapshotCount,
				FiveHourCyclesActive: ar.FiveHourCyclesActive,
			}
			cycles[ar.PeriodKey] = &e
		}
		for _, sn := range snaps {
			if !sn.HasMonthlyWindow {
				continue
			}
			var key string
			var startAt, endAt time.Time
			if sn.ResetMonthlyAt != nil && sn.ResetMonthlyAt.Year() > 1971 {
				endAt = quantizeTime(*sn.ResetMonthlyAt, 24*time.Hour)
				startAt = endAt.In(loc).AddDate(0, -1, 0).UTC()
				key = startAt.In(loc).Format("2006-01")
			} else {
				key, startAt, endAt = billingMonthRange(sn.TS, billingDay, loc)
			}
			c, ok := cycles[key]
			if !ok {
				c = &QuotaPeriodEntry{
					Provider:    provider,
					BucketGroup: bucket,
					PeriodType:  "monthly",
					PeriodKey:   key,
					StartAt:     startAt,
					EndAt:       endAt,
				}
				cycles[key] = c
			}
			c.SnapshotCount++
			if u := clamp(sn.UsedMonthlyPct, 0, 100); u > c.PeakUsedPct {
				c.PeakUsedPct = u
			}
		}
		out := make([]QuotaPeriodEntry, 0, len(cycles))
		for _, c := range cycles {
			e := *c
			e.IsCurrent = now.Before(e.EndAt) && !now.Before(e.StartAt)
			if e.IsCurrent && eval.EstimatedMonthly > e.PeakUsedPct {
				e.PeakUsedPct = clamp(eval.EstimatedMonthly, 0, 100)
			}
			// Count weekly cycles overlapping this monthly billing window.
			for _, wc := range weeklyCycles {
				mid := wc.StartAt.Add(wc.EndAt.Sub(wc.StartAt) / 2)
				if !mid.Before(e.StartAt) && mid.Before(e.EndAt) {
					e.WeeklyCyclesCount++
					e.FiveHourCyclesActive += wc.FiveHourCyclesActive
				}
			}
			e.PeakUsedPct = round1(clamp(e.PeakUsedPct, 0, 100))
			e.UnusedPct = round1(math.Max(0, 100.0-e.PeakUsedPct))
			e.PeriodLabel = formatPeriodLabel("monthly", e.StartAt, e.EndAt, loc)
			out = append(out, e)
		}
		sort.Slice(out, func(i, j int) bool {
			if !out[i].EndAt.Equal(out[j].EndAt) {
				return out[i].EndAt.After(out[j].EndAt)
			}
			return out[i].PeriodKey > out[j].PeriodKey
		})
		return out
	}

	// Derived monthly rollup for weekly-only plans (average weekly peak % across weeks in each billing month).
	type monthRollup struct {
		entry   QuotaPeriodEntry
		sumPeak float64
		cnt     int
	}
	rollups := map[string]*monthRollup{}
	for _, wc := range weeklyCycles {
		mid := wc.StartAt.Add(wc.EndAt.Sub(wc.StartAt) / 2)
		key, startAt, endAt := billingMonthRange(mid, billingDay, loc)
		mr, ok := rollups[key]
		if !ok {
			mr = &monthRollup{
				entry: QuotaPeriodEntry{
					Provider:    provider,
					BucketGroup: bucket,
					PeriodType:  "monthly",
					PeriodKey:   key,
					StartAt:     startAt,
					EndAt:       endAt,
					IsDerived:   true,
				},
			}
			rollups[key] = mr
		}
		mr.sumPeak += wc.PeakUsedPct
		mr.cnt++
		mr.entry.WeeklyCyclesCount++
		mr.entry.SnapshotCount += wc.SnapshotCount
		mr.entry.FiveHourCyclesActive += wc.FiveHourCyclesActive
		if wc.IsCurrent {
			mr.entry.IsCurrent = true
		}
	}
	out := make([]QuotaPeriodEntry, 0, len(rollups))
	for _, mr := range rollups {
		e := mr.entry
		if mr.cnt > 0 {
			e.PeakUsedPct = round1(clamp(mr.sumPeak/float64(mr.cnt), 0, 100))
		}
		e.UnusedPct = round1(math.Max(0, 100.0-e.PeakUsedPct))
		e.PeriodLabel = formatPeriodLabel("monthly", e.StartAt, e.EndAt, loc)
		if now.Before(e.EndAt) && !now.Before(e.StartAt) {
			e.IsCurrent = true
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].EndAt.Equal(out[j].EndAt) {
			return out[i].EndAt.After(out[j].EndAt)
		}
		return out[i].PeriodKey > out[j].PeriodKey
	})
	return out
}

func enrichPeriodUsage(entries []QuotaPeriodEntry, events []store.UsageEvent, loc *time.Location) {
	if len(entries) == 0 || len(events) == 0 {
		return
	}
	for i := range entries {
		e := &entries[i]
		days := map[string]bool{}
		var activeSec float64
		var lastTS time.Time
		for _, ev := range events {
			if ev.TS.Before(e.StartAt) || !ev.TS.Before(e.EndAt) {
				continue
			}
			e.TrackedTokens += ev.InputTokens + ev.CachedInputTokens + ev.OutputTokens + ev.ReasoningTokens
			e.APIEquivUSD += ev.APIEquivUSD
			days[ev.TS.In(loc).Format("2006-01-02")] = true

			dur := time.Duration(ev.DurationMS) * time.Millisecond
			if dur < MinTurnDuration {
				dur = MinTurnDuration
			}
			sec := dur.Seconds()
			if !lastTS.IsZero() {
				gap := ev.TS.Sub(lastTS)
				if gap > 0 && gap <= MaxActiveGap && gap.Seconds() > sec {
					sec = gap.Seconds()
				}
			}
			activeSec += sec
			lastTS = ev.TS
		}
		e.ActiveDays = len(days)
		e.ActiveHours = round1(activeSec / 3600.0)
		e.APIEquivUSD = round2(e.APIEquivUSD)
	}
}

// attachSpecialResetsToCycles links tracked largest-window special resets onto their corresponding
// weekly or monthly period entries, computing BonusFreedPct, EffectiveUsedPct (pre-reset + post-reset),
// and PaceNormalizedPct for cycles cut short early by a goodwill or consumed-credit reset.
func attachSpecialResetsToCycles(
	entries []QuotaPeriodEntry,
	resets []store.SpecialResetEvent,
	snaps []store.QuotaSnapshot,
	periodType string,
	loc *time.Location,
) {
	if len(entries) == 0 {
		return
	}
	for i := range entries {
		entries[i].EffectiveUsedPct = entries[i].PeakUsedPct
		entries[i].PaceNormalizedPct = entries[i].PeakUsedPct
	}
	if len(resets) == 0 {
		return
	}

	for i := range entries {
		e := &entries[i]
		// Determine actual observed span of snapshots inside this cycle for accurate early-interruption pacing.
		var firstSnapTS, lastSnapTS time.Time
		for _, sn := range snaps {
			if sn.Source == "local_jsonl" {
				continue
			}
			var match bool
			if periodType == "weekly" && sn.HasWeeklyWindow {
				if sn.ResetWeeklyAt != nil && sn.ResetWeeklyAt.Year() > 1971 {
					endQ := quantizeTime(*sn.ResetWeeklyAt, 6*time.Hour)
					match = endQ.In(loc).Format("2006-01-02") == e.PeriodKey
				} else {
					match = !sn.TS.Before(e.StartAt) && sn.TS.Before(e.EndAt)
				}
			} else if periodType == "monthly" && sn.HasMonthlyWindow {
				match = !sn.TS.Before(e.StartAt) && sn.TS.Before(e.EndAt)
			}
			if !match {
				continue
			}
			if firstSnapTS.IsZero() || sn.TS.Before(firstSnapTS) {
				firstSnapTS = sn.TS
			}
			if sn.TS.After(lastSnapTS) {
				lastSnapTS = sn.TS
			}
		}

		var sameAnchorPostPeak float64
		for _, sr := range resets {
			// For derived monthly rollups on weekly-only buckets, aggregate weekly special resets falling in the month.
			derivedMonthlyWeekly := periodType == "monthly" && e.IsDerived && sr.WindowType == "weekly"
			if sr.WindowType != periodType && !derivedMonthlyWeekly {
				continue
			}
			belongs := false
			shiftedAnchor := false
			if sr.WindowType == "weekly" && periodType == "weekly" && sr.PrevResetAt != nil && sr.PrevResetAt.Year() > 1971 {
				prevKey := quantizeTime(*sr.PrevResetAt, 6*time.Hour).In(loc).Format("2006-01-02")
				if prevKey == e.PeriodKey {
					belongs = true
					if sr.NewResetAt != nil && sr.NewResetAt.Year() > 1971 {
						newKey := quantizeTime(*sr.NewResetAt, 6*time.Hour).In(loc).Format("2006-01-02")
						shiftedAnchor = newKey != prevKey
					}
				}
			} else if !sr.TS.Before(e.StartAt) && sr.TS.Before(e.EndAt) {
				belongs = true
				if sr.PrevResetAt != nil && sr.NewResetAt != nil && sr.NewResetAt.Sub(*sr.PrevResetAt) >= time.Hour {
					shiftedAnchor = true
				}
			}
			if !belongs {
				continue
			}

			e.SpecialResets = append(e.SpecialResets, sr)
			e.SpecialResetsCount++
			e.BonusFreedPct += sr.FreedPct
			switch sr.ResetKind {
			case SpecialResetGoodwill:
				e.GoodwillResetsCount++
			case SpecialResetUserCredit:
				e.CreditResetsCount++
			default:
				e.EarlyResetsCount++
			}

			if sr.EarlyByHours >= 1.0 && shiftedAnchor {
				e.InterruptedEarly = true
				fullDurHrs := e.EndAt.Sub(e.StartAt).Hours()
				if fullDurHrs <= 0 {
					fullDurHrs = 168.0
				}
				// Use observed cycle elapsed duration before interruption (from cycle start or first snapshot to sr.TS).
				activeHrs := sr.TS.Sub(e.StartAt).Hours()
				if !firstSnapTS.IsZero() && firstSnapTS.After(e.StartAt) {
					obsHrs := sr.TS.Sub(firstSnapTS).Hours() + 12.0 // +12h buffer for pre-first-poll burn
					if obsHrs < activeHrs {
						activeHrs = obsHrs
					}
				}
				elapsedFrac := clamp(activeHrs/fullDurHrs, 0.14, 1.0)
				e.ElapsedBeforeResetPct = round1(elapsedFrac * 100.0)
				if elapsedFrac < 0.75 && e.PeakUsedPct > 0 {
					norm := clamp(e.PeakUsedPct/elapsedFrac, e.PeakUsedPct, 100.0)
					if norm > e.PaceNormalizedPct {
						e.PaceNormalizedPct = round1(norm)
					}
				}
			} else if !shiftedAnchor {
				// Same reset-anchored cycle got wiped mid-cycle (e.g. Antigravity goodwill reset while reset date stayed fixed):
				// find post-reset peak inside this same cycle so EffectiveUsedPct = freed + post-reset usage!
				for _, sn := range snaps {
					if sn.Source == "local_jsonl" || !sn.TS.After(sr.TS) || !sn.TS.Before(e.EndAt) {
						continue
					}
					var v float64
					if periodType == "monthly" && sn.HasMonthlyWindow {
						v = sn.UsedMonthlyPct
					} else if sn.HasWeeklyWindow {
						v = sn.UsedWeeklyPct
					}
					if v > sameAnchorPostPeak {
						sameAnchorPostPeak = v
					}
				}
			}
		}

		e.BonusFreedPct = round1(e.BonusFreedPct)
		if sameAnchorPostPeak > 0 {
			eff := e.BonusFreedPct + sameAnchorPostPeak
			if eff > e.EffectiveUsedPct {
				e.EffectiveUsedPct = round1(eff)
			}
		} else if e.BonusFreedPct > e.EffectiveUsedPct {
			e.EffectiveUsedPct = round1(e.BonusFreedPct)
		}
		if e.EffectiveUsedPct > e.PeakUsedPct {
			e.UnusedPct = round1(math.Max(0, 100.0-math.Min(100.0, e.EffectiveUsedPct)))
		}
		if e.InterruptedEarly && e.PaceNormalizedPct > e.PeakUsedPct {
			e.UnusedPct = round1(math.Max(0, 100.0-e.PaceNormalizedPct))
		}
	}
}
