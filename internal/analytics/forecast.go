package analytics

import (
	"math"
	"sort"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// ForecastPoint represents one projected timestamp along a bucket's low/mid/high forecast cone
// plus the ideal waking-hours pace line to reach target_pct at reset.
type ForecastPoint struct {
	TS    string   `json:"ts"`
	Low   float64  `json:"low"`
	Mid   float64  `json:"mid"`
	High  float64  `json:"high"`
	Ideal *float64 `json:"ideal,omitempty"`
}

// BucketWindowForecast holds the waking-hours-aware multi-scenario trajectory forecast
// for one (provider, bucket_group, window) extending to the actual window reset.
type BucketWindowForecast struct {
	Provider             string          `json:"provider"`
	DisplayName          string          `json:"display_name"`
	BucketGroup          string          `json:"bucket_group"`
	Window               string          `json:"window"` // "5h" | "weekly" | "monthly"
	CurrentPct           float64         `json:"current_pct"`
	OfficialPct          float64         `json:"official_pct"`
	TargetPct            float64         `json:"target_pct"`
	ResetAt              *time.Time      `json:"reset_at,omitempty"`
	HoursUntilReset      float64         `json:"hours_until_reset"`
	ActiveNow            bool            `json:"active_now"`
	SlopeLowPerHr        float64         `json:"slope_low_per_hr"`
	SlopeMidPerHr        float64         `json:"slope_mid_per_hr"`
	SlopeHighPerHr       float64         `json:"slope_high_per_hr"`
	ProjectedAtResetLow  float64         `json:"projected_at_reset_low"`
	ProjectedAtResetMid  float64         `json:"projected_at_reset_mid"`
	ProjectedAtResetHigh float64         `json:"projected_at_reset_high"`
	EstWasteAtResetPct   float64         `json:"est_waste_at_reset_pct"`
	RunwayHoursLow       float64         `json:"runway_hours_low,omitempty"`
	RunwayHoursMid       float64         `json:"runway_hours_mid,omitempty"`
	WillCapBeforeReset   bool            `json:"will_cap_before_reset"`
	RequiredPctPerDay    float64         `json:"required_pct_per_day,omitempty"`
	RequiredPctPerWakeHr float64         `json:"required_pct_per_wake_hr,omitempty"`
	PaceStatus           string          `json:"pace_status"` // ahead_cap_risk | on_pace | behind_underuse | limit_hit | idle
	Points               []ForecastPoint `json:"points"`
}

// PreviousCyclePoint holds a previous weekly cycle's snapshot shifted forward by +7d
// so the UI can overlay "last week at this exact cycle offset" on the current weekly chart.
type PreviousCyclePoint struct {
	TS       string  `json:"ts"`
	Provider string  `json:"provider"`
	Bucket   string  `json:"bucket_group"`
	Pct      float64 `json:"pct"`
}

// CadenceProfile encodes normalized hourly and weekday coding intensity in cfg.Timezone.
type CadenceProfile struct {
	HourWeight    [24]float64
	WeekdayWeight [7]float64
	ActiveHours   config.HoursWindow
	Loc           *time.Location
}

// BuildCadenceProfile builds a waking-hours-aware activity weight profile from 90d hourly & weekday cadence.
// Mean weight across active_hours is normalized to 1.0 so 1.0 effective waking hour equals 1 typical active hour.
func BuildCadenceProfile(hourly []store.HourlyCadencePoint, weekday []store.WeekdayCadencePoint, active config.HoursWindow, loc *time.Location) CadenceProfile {
	if loc == nil {
		loc = time.UTC
	}
	cp := CadenceProfile{ActiveHours: active, Loc: loc}

	var totalEv int
	var totalTok float64
	var rawH [24]float64
	for _, h := range hourly {
		if h.Hour >= 0 && h.Hour < 24 {
			rawH[h.Hour] += float64(h.Tokens)
			totalTok += float64(h.Tokens)
			totalEv += h.Events
		}
	}

	if totalTok > 0 && totalEv >= 20 {
		// Smooth empirical cadence and dampen quiet hours so overnight stays realistically flat.
		meanAll := totalTok / 24.0
		for h := 0; h < 24; h++ {
			t := time.Date(2026, 1, 1, h, 0, 0, 0, loc)
			inActive := active.StartHour == active.EndHour || active.Contains(t, loc)
			w := (rawH[h] + 0.15*meanAll) / (meanAll * 1.15)
			if !inActive {
				// Strongly dampen quiet hours unless user genuinely has heavy nocturnal usage.
				w *= 0.12
			}
			cp.HourWeight[h] = w
		}
	} else {
		for h := 0; h < 24; h++ {
			t := time.Date(2026, 1, 1, h, 0, 0, 0, loc)
			if active.StartHour == active.EndHour || active.Contains(t, loc) {
				cp.HourWeight[h] = 1.0
			} else {
				cp.HourWeight[h] = 0.0
			}
		}
	}

	// Normalize so mean weight over active hours == 1.0.
	var activeSum float64
	activeCnt := 0
	for h := 0; h < 24; h++ {
		t := time.Date(2026, 1, 1, h, 0, 0, 0, loc)
		if active.StartHour == active.EndHour || active.Contains(t, loc) {
			activeSum += cp.HourWeight[h]
			activeCnt++
		}
	}
	if activeCnt > 0 && activeSum > 0 {
		scale := float64(activeCnt) / activeSum
		for h := 0; h < 24; h++ {
			cp.HourWeight[h] *= scale
		}
	}

	// Weekday weights: softly shrunk toward 1.0 so small day-of-week samples don't over-skew.
	for d := 0; d < 7; d++ {
		cp.WeekdayWeight[d] = 1.0
	}
	var wdAvg [7]float64
	activeWD := 0
	var wdSum float64
	for _, wd := range weekday {
		if wd.Weekday >= 0 && wd.Weekday < 7 && wd.ActiveDays > 0 {
			avg := float64(wd.Tokens) / float64(wd.ActiveDays)
			wdAvg[wd.Weekday] = avg
			wdSum += avg
			activeWD++
		}
	}
	if activeWD >= 5 && wdSum > 0 {
		meanWD := wdSum / float64(activeWD)
		for d := 0; d < 7; d++ {
			if wdAvg[d] > 0 {
				cp.WeekdayWeight[d] = clamp(0.5+0.5*(wdAvg[d]/meanWD), 0.5, 1.5)
			} else {
				cp.WeekdayWeight[d] = 0.65
			}
		}
	}

	return cp
}

// EffectiveWakingHours integrates hourly*weekday cadence weight across [start, end).
func (cp CadenceProfile) EffectiveWakingHours(start, end time.Time) float64 {
	if !end.After(start) {
		return 0
	}
	cur := start.In(cp.Loc)
	endLoc := end.In(cp.Loc)
	var sum float64
	for cur.Before(endLoc) {
		nextHour := time.Date(cur.Year(), cur.Month(), cur.Day(), cur.Hour(), 0, 0, 0, cp.Loc).Add(time.Hour)
		segEnd := nextHour
		if segEnd.After(endLoc) {
			segEnd = endLoc
		}
		frac := segEnd.Sub(cur).Hours()
		sum += frac * cp.HourWeight[cur.Hour()] * cp.WeekdayWeight[int(cur.Weekday())]
		cur = segEnd
	}
	return sum
}

// ForecastInput bundles inputs to BuildBucketWindowForecasts.
type ForecastInput struct {
	Now          time.Time
	Config       *config.Config
	LatestSnaps  []store.QuotaSnapshot
	HistorySnaps []store.QuotaSnapshot // e.g. last 14d snapshots ordered ascending
	Evaluations  map[string]BucketEvaluation
	RecentActive map[string]store.ProviderRecentActivity
	Cadence      CadenceProfile
}

// BuildBucketWindowForecasts produces waking-hours-aware low/mid/high forecasts extending to the reset
// timestamp for every active window (5h, weekly, monthly) of every authoritative bucket.
func BuildBucketWindowForecasts(in ForecastInput) []BucketWindowForecast {
	byBucket := map[string][]store.QuotaSnapshot{}
	for _, sn := range in.HistorySnaps {
		k := sn.Provider + "|" + sn.BucketGroup
		byBucket[k] = append(byBucket[k], sn)
	}
	for k := range byBucket {
		sort.Slice(byBucket[k], func(i, j int) bool { return byBucket[k][i].TS.Before(byBucket[k][j].TS) })
	}

	targetPct := clamp(100.0-in.Config.Alerts.WeeklyTargetRemainingPct, 50.0, 100.0)
	var out []BucketWindowForecast

	for _, snap := range in.LatestSnaps {
		k := snap.Provider + "|" + snap.BucketGroup
		eval := in.Evaluations[k]
		hist := byBucket[k]
		pc := in.Config.Providers[snap.Provider]
		display := pc.DisplayName
		if display == "" {
			display = snap.Provider
		}
		activeNow := false
		if ra, ok := in.RecentActive[snap.Provider]; ok && ra.EventsCount > 0 {
			activeNow = true
		}

		if eval.Has5hWindow {
			out = append(out, buildSingleWindowForecast(
				in.Now, display, snap, "5h", eval.Estimated5hPct, snap.Used5hPct,
				100.0, snap.Reset5hAt, 5.0, activeNow, hist, eval, in.Cadence,
			))
		}
		if snap.HasWeeklyWindow {
			out = append(out, buildSingleWindowForecast(
				in.Now, display, snap, "weekly", eval.EstimatedWeeklyPct, snap.UsedWeeklyPct,
				targetPct, snap.ResetWeeklyAt, 168.0, activeNow, hist, eval, in.Cadence,
			))
		}
		if snap.HasMonthlyWindow {
			out = append(out, buildSingleWindowForecast(
				in.Now, display, snap, "monthly", eval.EstimatedMonthly, snap.UsedMonthlyPct,
				targetPct, snap.ResetMonthlyAt, 720.0, activeNow, hist, eval, in.Cadence,
			))
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		if out[i].BucketGroup != out[j].BucketGroup {
			return out[i].BucketGroup < out[j].BucketGroup
		}
		return out[i].Window < out[j].Window
	})
	return out
}

func buildSingleWindowForecast(
	now time.Time,
	display string,
	snap store.QuotaSnapshot,
	window string,
	currentPct, officialPct, targetPct float64,
	resetAt *time.Time,
	defaultHorizonHours float64,
	activeNow bool,
	hist []store.QuotaSnapshot,
	eval BucketEvaluation,
	cadence CadenceProfile,
) BucketWindowForecast {
	cur := clamp(currentPct, 0, 100)
	off := clamp(officialPct, 0, 100)

	var horizonEnd time.Time
	var validReset *time.Time
	if resetAt != nil && resetAt.Year() > 1971 && resetAt.After(now) {
		r := resetAt.UTC()
		validReset = &r
		horizonEnd = r
	} else {
		// Fallback horizon when window hasn't started yet.
		fb := defaultHorizonHours
		if fb > 72 && window == "monthly" {
			fb = 168
		}
		horizonEnd = now.Add(time.Duration(fb * float64(time.Hour)))
	}
	hoursLeft := horizonEnd.Sub(now).Hours()

	// Cap forecast horizon at 14d for monthly charts so curves stay legible while still exposing reset projection.
	plotEnd := horizonEnd
	if window == "monthly" && hoursLeft > 14*24 {
		plotEnd = now.Add(14 * 24 * time.Hour)
	}

	slopeLow, slopeMid, slopeHigh := estimateWindowSlopes(now, window, cur, hoursLeft, activeNow, hist, eval, cadence)

	useClockTime := window == "5h" && activeNow
	totalEffH := cadence.EffectiveWakingHours(now, horizonEnd)
	if useClockTime {
		totalEffH = hoursLeft
	}

	// Build time grid from now -> plotEnd (and evaluate final values at horizonEnd).
	stepDur := pickForecastStep(window, plotEnd.Sub(now).Hours())
	times := make([]time.Time, 0, 32)
	times = append(times, now)
	for t := now.Add(stepDur); t.Before(plotEnd); t = t.Add(stepDur) {
		times = append(times, t)
	}
	if !times[len(times)-1].Equal(plotEnd) {
		times = append(times, plotEnd)
	}

	points := make([]ForecastPoint, 0, len(times))
	valLow, valMid, valHigh := cur, cur, cur
	idealGap := math.Max(0, targetPct-cur)
	var cumEffH float64
	var runwayLow, runwayMid float64

	firstIdeal := round1(cur)
	points = append(points, ForecastPoint{
		TS:    now.UTC().Format(time.RFC3339),
		Low:   round1(valLow),
		Mid:   round1(valMid),
		High:  round1(valHigh),
		Ideal: &firstIdeal,
	})

	for i := 1; i < len(times); i++ {
		tPrev := times[i-1]
		tCur := times[i]
		segEff := cadence.EffectiveWakingHours(tPrev, tCur)
		if useClockTime {
			segEff = tCur.Sub(tPrev).Hours()
		}
		cumEffH += segEff

		prevMid, prevHigh := valMid, valHigh
		valLow = clamp(valLow+slopeLow*segEff, cur, 100)
		valMid = clamp(valMid+slopeMid*segEff, cur, 100)
		valHigh = clamp(valHigh+slopeHigh*segEff, cur, 100)

		if runwayLow == 0 && prevHigh < 100 && valHigh >= 100 && (valHigh-prevHigh) > 0 {
			frac := (100 - prevHigh) / (valHigh - prevHigh)
			hitAt := tPrev.Add(time.Duration(frac * float64(tCur.Sub(tPrev))))
			runwayLow = round1(hitAt.Sub(now).Hours())
		}
		if runwayMid == 0 && prevMid < 100 && valMid >= 100 && (valMid-prevMid) > 0 {
			frac := (100 - prevMid) / (valMid - prevMid)
			hitAt := tPrev.Add(time.Duration(frac * float64(tCur.Sub(tPrev))))
			runwayMid = round1(hitAt.Sub(now).Hours())
		}

		var idealPtr *float64
		if totalEffH > 0 {
			iv := round1(clamp(cur+idealGap*(cumEffH/totalEffH), cur, 100))
			idealPtr = &iv
		}
		points = append(points, ForecastPoint{
			TS:    tCur.UTC().Format(time.RFC3339),
			Low:   round1(valLow),
			Mid:   round1(valMid),
			High:  round1(valHigh),
			Ideal: idealPtr,
		})
	}

	// If monthly plot was truncated before actual monthly reset, integrate remainder to get true at-reset endpoints.
	projLow, projMid, projHigh := valLow, valMid, valHigh
	if horizonEnd.After(plotEnd) {
		remEff := cadence.EffectiveWakingHours(plotEnd, horizonEnd)
		prevMid, prevHigh := projMid, projHigh
		projLow = clamp(projLow+slopeLow*remEff, cur, 100)
		projMid = clamp(projMid+slopeMid*remEff, cur, 100)
		projHigh = clamp(projHigh+slopeHigh*remEff, cur, 100)
		if runwayLow == 0 && prevHigh < 100 && projHigh >= 100 && (projHigh-prevHigh) > 0 {
			frac := (100 - prevHigh) / (projHigh - prevHigh)
			runwayLow = round1(plotEnd.Sub(now).Hours() + frac*horizonEnd.Sub(plotEnd).Hours())
		}
		if runwayMid == 0 && prevMid < 100 && projMid >= 100 && (projMid-prevMid) > 0 {
			frac := (100 - prevMid) / (projMid - prevMid)
			runwayMid = round1(plotEnd.Sub(now).Hours() + frac*horizonEnd.Sub(plotEnd).Hours())
		}
	}

	// Required pace to reach targetPct by reset.
	var reqPerDay, reqPerWakeHr float64
	if idealGap > 0 && hoursLeft > 0 {
		reqPerDay = round1(idealGap / math.Max(hoursLeft/24.0, 1.0/24.0))
		if totalEffH > 0 {
			reqPerWakeHr = round2(idealGap / totalEffH)
		}
	}

	willCap := projMid >= 99.5 || (runwayMid > 0 && runwayMid <= hoursLeft)
	wasteEst := round1(math.Max(0, 100.0-projMid))

	paceStatus := "on_pace"
	switch {
	case cur >= 99.5:
		paceStatus = "limit_hit"
	case cur < 1 && projMid < 2:
		paceStatus = "idle"
	case willCap || (projHigh >= 99.5 && runwayLow > 0 && runwayLow < hoursLeft*0.75):
		paceStatus = "ahead_cap_risk"
	case window != "5h" && validReset != nil && projMid < targetPct-10.0 && cur < targetPct:
		paceStatus = "behind_underuse"
	}

	return BucketWindowForecast{
		Provider:             snap.Provider,
		DisplayName:          display,
		BucketGroup:          snap.BucketGroup,
		Window:               window,
		CurrentPct:           round1(cur),
		OfficialPct:          round1(off),
		TargetPct:            round1(targetPct),
		ResetAt:              validReset,
		HoursUntilReset:      round1(hoursLeft),
		ActiveNow:            activeNow,
		SlopeLowPerHr:        round2(slopeLow),
		SlopeMidPerHr:        round2(slopeMid),
		SlopeHighPerHr:       round2(slopeHigh),
		ProjectedAtResetLow:  round1(projLow),
		ProjectedAtResetMid:  round1(projMid),
		ProjectedAtResetHigh: round1(projHigh),
		EstWasteAtResetPct:   wasteEst,
		RunwayHoursLow:       runwayLow,
		RunwayHoursMid:       runwayMid,
		WillCapBeforeReset:   willCap,
		RequiredPctPerDay:    reqPerDay,
		RequiredPctPerWakeHr: reqPerWakeHr,
		PaceStatus:           paceStatus,
		Points:               points,
	}
}

func estimateWindowSlopes(
	now time.Time,
	window string,
	currentPct, hoursLeft float64,
	activeNow bool,
	hist []store.QuotaSnapshot,
	eval BucketEvaluation,
	cadence CadenceProfile,
) (low, mid, high float64) {
	if currentPct >= 99.5 {
		return 0, 0, 0
	}

	valOf := func(sn store.QuotaSnapshot) (float64, bool) {
		switch window {
		case "5h":
			return sn.Used5hPct, sn.Has5hWindow
		case "monthly":
			return sn.UsedMonthlyPct, sn.HasMonthlyWindow
		default:
			return sn.UsedWeeklyPct, sn.HasWeeklyWindow
		}
	}

	// Compute positive quota delta per effective waking hour over a recent window and a 7d baseline.
	rateOver := func(since time.Time, stopOnReset bool) (rate float64, ok bool) {
		var pts []struct {
			ts  time.Time
			val float64
		}
		for _, sn := range hist {
			if sn.TS.Before(since) {
				continue
			}
			v, has := valOf(sn)
			if !has {
				continue
			}
			pts = append(pts, struct {
				ts  time.Time
				val float64
			}{sn.TS, v})
		}
		if len(pts) < 2 {
			return 0, false
		}
		startIdx := 0
		if stopOnReset {
			for i := len(pts) - 1; i >= 1; i-- {
				if pts[i].val+5.0 < pts[i-1].val {
					startIdx = i
					break
				}
			}
		}
		var posDelta, effHrs float64
		for i := startIdx + 1; i < len(pts); i++ {
			dt := pts[i].ts.Sub(pts[i-1].ts)
			if dt <= 0 {
				continue
			}
			d := pts[i].val - pts[i-1].val
			if d < -5.0 {
				// Window reset between snapshots; skip this segment.
				continue
			}
			segEff := cadence.EffectiveWakingHours(pts[i-1].ts, pts[i].ts)
			if window == "5h" {
				segEff = dt.Hours()
			}
			if segEff <= 0.01 {
				continue
			}
			if d > 0 {
				posDelta += d
			}
			effHrs += segEff
		}
		minEff := 0.25
		if stopOnReset {
			switch window {
			case "weekly":
				// Require at least 6 effective waking hours post-reset so a sudden goodwill/credit
				// reset 1h ago doesn't crush the forecast slope before post-reset burn resumes.
				minEff = 6.0
			case "monthly":
				minEff = 24.0
			}
		}
		if effHrs < minEff {
			return 0, false
		}
		return posDelta / effHrs, true
	}

	switch window {
	case "5h":
		recentRate, hasRecent := rateOver(now.Add(-5*time.Hour), true)
		coding5h := eval.BurnRate.Pct5hPerHour
		elapsed := clamp(5.0-hoursLeft, 0.25, 5.0)
		blockAvg := 0.0
		if currentPct > 0 && hoursLeft > 0 && hoursLeft < 5.0 {
			blockAvg = currentPct / elapsed
		}

		activeRef := coding5h
		if activeRef <= 0 && hasRecent && recentRate > 0 {
			activeRef = recentRate
		}
		if activeRef <= 0 && blockAvg > 0 {
			activeRef = blockAvg * 1.25
		}
		if activeRef <= 0 {
			activeRef = 10.0
		}

		if activeNow {
			mid = math.Max(blockAvg, activeRef*0.85)
			if hasRecent && recentRate > 0 {
				mid = 0.5*mid + 0.5*recentRate
			}
			low = mid * 0.45
			high = math.Max(mid*1.35, activeRef*1.15)
		} else {
			low = 0
			if blockAvg > 0 {
				mid = blockAvg * 0.55
			} else if hasRecent && recentRate > 0 {
				mid = recentRate * 0.4
			}
			high = math.Max(mid*1.5, activeRef)
		}
		return clamp(low, 0, 50), clamp(mid, low, 65), clamp(high, mid, 85)

	case "monthly":
		recentRate, hasRecent := rateOver(now.Add(-7*24*time.Hour), true)
		avgRate, hasAvg := rateOver(now.Add(-14*24*time.Hour), false)
		wShare := 25.0
		wHigh := 35.0
		if eval.Ratios.WeeklyToMonthly != nil {
			wShare = eval.Ratios.WeeklyToMonthly.MidPct
			wHigh = eval.Ratios.WeeklyToMonthly.HighPct
		}
		// Derive from weekly burn if monthly history is sparse.
		base := 0.0
		switch {
		case hasRecent && hasAvg:
			base = 0.6*recentRate + 0.4*avgRate
		case hasRecent:
			base = recentRate
		case hasAvg:
			base = avgRate
		default:
			_, wMid, _ := estimateWindowSlopes(now, "weekly", eval.EstimatedWeeklyPct, 84, activeNow, hist, eval, cadence)
			base = wMid * (wShare / 100.0)
		}
		// Physical cap: cannot exceed 100% weekly cap rate converted to monthly.
		wakingPerWeek := math.Max(28.0, cadence.EffectiveWakingHours(now, now.Add(7*24*time.Hour)))
		physCap := (wHigh / wakingPerWeek) * 1.15
		if eval.Has5hWindow && eval.Ratios.FiveHToMonthly != nil {
			phys5h := (eval.Ratios.FiveHToMonthly.HighPct / 5.0) * 1.1
			if phys5h < physCap {
				physCap = phys5h
			}
		}
		codingMo := eval.BurnRate.PctWeeklyPerHour * (wShare / 100.0)
		low = clamp(base*0.55, 0, physCap)
		mid = clamp(base, low, physCap)
		high = clamp(math.Max(base*1.45, codingMo*0.6), mid, physCap)
		return low, mid, high

	default: // weekly
		recentRate, hasRecent := rateOver(now.Add(-48*time.Hour), true)
		weekAvg, hasWeekAvg := rateOver(now.Add(-7*24*time.Hour), false)
		codingW := eval.BurnRate.PctWeeklyPerHour

		base := 0.0
		switch {
		case hasRecent && hasWeekAvg:
			base = 0.6*recentRate + 0.4*weekAvg
		case hasRecent:
			base = recentRate
		case hasWeekAvg:
			base = weekAvg
		case codingW > 0:
			base = codingW * 0.45
		case eval.Ratios.FiveHToWeekly != nil:
			base = (eval.Ratios.FiveHToWeekly.MidPct / 5.0) * 0.35
		default:
			base = 1.2
		}

		// Physical ceiling: when a 5h cap exists, sustained weekly burn per waking hour cannot exceed high_ratio / 5h.
		physCap := 12.0
		if eval.Has5hWindow && eval.Ratios.FiveHToWeekly != nil && eval.Ratios.FiveHToWeekly.HighPct > 0 {
			physCap = (eval.Ratios.FiveHToWeekly.HighPct / 5.0) * 1.15
		}
		low = clamp(base*0.55, 0, physCap)
		mid = clamp(base, low, physCap)
		sprintCand := math.Max(base*1.45, recentRate*1.15)
		if codingW > 0 {
			sprintCand = math.Max(sprintCand, codingW*0.75)
		}
		high = clamp(sprintCand, mid, physCap)
		return low, mid, high
	}
}

func pickForecastStep(window string, hours float64) time.Duration {
	switch window {
	case "5h":
		if hours <= 2 {
			return 15 * time.Minute
		}
		return 20 * time.Minute
	case "monthly":
		if hours <= 120 {
			return 6 * time.Hour
		}
		return 12 * time.Hour
	default: // weekly
		if hours <= 36 {
			return 2 * time.Hour
		}
		if hours <= 96 {
			return 3 * time.Hour
		}
		return 4 * time.Hour
	}
}

// BuildPreviousCycleWeeklySeries extracts the previous 7-day weekly quota cycle per bucket and shifts
// timestamps forward by +7 days so the UI can overlay last week's pace onto the current week.
func BuildPreviousCycleWeeklySeries(latest []store.QuotaSnapshot, history14d []store.QuotaSnapshot, now time.Time) []PreviousCyclePoint {
	resetByKey := map[string]time.Time{}
	for _, sn := range latest {
		if sn.HasWeeklyWindow && sn.ResetWeeklyAt != nil && sn.ResetWeeklyAt.Year() > 1971 && sn.ResetWeeklyAt.After(now) {
			resetByKey[sn.Provider+"|"+sn.BucketGroup] = sn.ResetWeeklyAt.UTC()
		}
	}
	var out []PreviousCyclePoint
	for _, sn := range history14d {
		if !sn.HasWeeklyWindow {
			continue
		}
		k := sn.Provider + "|" + sn.BucketGroup
		winEnd := now.Add(-7 * 24 * time.Hour)
		winStart := now.Add(-14 * 24 * time.Hour)
		if resetAt, ok := resetByKey[k]; ok {
			// Exact previous weekly cycle [resetAt - 14d, resetAt - 7d].
			winEnd = resetAt.Add(-7 * 24 * time.Hour)
			winStart = resetAt.Add(-14 * 24 * time.Hour)
		}
		if sn.TS.Before(winStart) || sn.TS.After(winEnd) {
			continue
		}
		out = append(out, PreviousCyclePoint{
			TS:       sn.TS.Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339),
			Provider: sn.Provider,
			Bucket:   sn.BucketGroup,
			Pct:      round1(clamp(sn.UsedWeeklyPct, 0, 100)),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TS != out[j].TS {
			return out[i].TS < out[j].TS
		}
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].Bucket < out[j].Bucket
	})
	return out
}
