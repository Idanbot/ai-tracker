package analytics

import (
	"math"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
)

// PlanInput contains the inputs required to evaluate the "<5% weekly remaining" 5-hour reset planner.
type PlanInput struct {
	Now                     time.Time
	Has5hWindow             bool
	Current5hUsedPct        float64
	Current5hResetAt        *time.Time
	Current5hIdle           bool
	HasWeeklyWindow         bool
	CurrentWeeklyUsedPct    float64
	WeeklyResetAt           *time.Time
	LearnedWeeklyPctPer5h   float64
	LearnedConfidence       float64
	LearnedSamples          int
	TargetRemainingPct      float64 // default 5.0
	UnderuseLeadHours       int     // default 48
	UnderuseMinRemainingPct float64 // default 25.0
	PctWeeklyPerCodingHour  float64 // optional observed active-coding weekly burn rate
	ActiveHours             config.HoursWindow
	Location                *time.Location
}

// WeeklyPlan summarizes how many full 5h resets are needed vs. how many fit in active hours before weekly reset.
type WeeklyPlan struct {
	Has5hPlanner          bool    `json:"has_5h_planner"`
	RemainingWeeklyPct    float64 `json:"remaining_weekly_pct"`
	TargetRemainingPct    float64 `json:"target_remaining_pct"`
	PctToBurn             float64 `json:"pct_to_burn"`
	LearnedWeeklyPctPer5h float64 `json:"learned_weekly_pct_per_5h"`
	Confidence            float64 `json:"confidence"`
	ConfidenceLabel       string  `json:"confidence_label"`
	Exact5hBlocksNeeded   float64 `json:"exact_5h_blocks_needed"`
	Full5hResetsNeeded    int     `json:"full_5h_resets_needed"`
	SpanHoursNeeded       float64 `json:"span_hours_needed"`
	FullBlockSpanHours    float64 `json:"full_block_span_hours"`
	EstCodingHoursNeeded  float64 `json:"est_coding_hours_needed,omitempty"`
	Realistic5hBlocksFit  int     `json:"realistic_5h_blocks_fit"`
	HoursUntilWeeklyReset float64 `json:"hours_until_weekly_reset"`
	UnderutilizationRisk  bool    `json:"underutilization_risk"`
	StartClockNudge       bool    `json:"start_clock_nudge"`
	StatusMessage         string  `json:"status_message"`
}

// MonthlyPlanInput contains inputs for estimating weekly chunks needed to exhaust a monthly allowance.
type MonthlyPlanInput struct {
	Now                     time.Time
	CurrentMonthlyUsedPct   float64
	MonthlyResetAt          *time.Time
	WeeklyResetAt           *time.Time
	WeeklyShareOfMonthlyPct float64 // e.g., 50 for OpenCode Go; falls back to 25 if <= 0
	TargetRemainingPct      float64 // default 5.0
	PctMonthlyPerCodingHour float64 // optional active-coding monthly burn rate
}

// MonthlyPlan summarizes weekly chunks, week/day span, and coding hours needed to empty a monthly quota.
type MonthlyPlan struct {
	RemainingMonthlyPct     float64 `json:"remaining_monthly_pct"`
	TargetRemainingPct      float64 `json:"target_remaining_pct"`
	PctToBurn               float64 `json:"pct_to_burn"`
	MonthlyPctPerWeekly     float64 `json:"monthly_pct_per_weekly"`
	ExactWeeklyChunksNeeded float64 `json:"exact_weekly_chunks_needed"`
	FullWeeklyChunksNeeded  int     `json:"full_weekly_chunks_needed"`
	SpanDaysNeeded          float64 `json:"span_days_needed"`
	SpanFullWeeks           int     `json:"span_full_weeks"`
	SpanRemainderDays       int     `json:"span_remainder_days"`
	EstCodingHoursNeeded    float64 `json:"est_coding_hours_needed,omitempty"`
	WeeklyCyclesFit         int     `json:"weekly_cycles_fit"`
	HoursUntilMonthlyReset  float64 `json:"hours_until_monthly_reset"`
}

// EstimateMonthlyPlan estimates how many weekly chunks (and week+day span) are needed to drive
// remaining monthly quota under TargetRemainingPct.
func EstimateMonthlyPlan(in MonthlyPlanInput) MonthlyPlan {
	target := in.TargetRemainingPct
	if target < 0 {
		target = 5
	}
	perWeekly := in.WeeklyShareOfMonthlyPct
	if perWeekly <= 0 {
		perWeekly = 25.0
	}
	rem := clamp(100.0-in.CurrentMonthlyUsedPct, 0, 100)
	pctToBurn := math.Max(0, rem-target)

	var hoursLeft float64
	if in.MonthlyResetAt != nil && in.MonthlyResetAt.Year() > 1971 && in.MonthlyResetAt.After(in.Now) {
		hoursLeft = in.MonthlyResetAt.Sub(in.Now).Hours()
	}

	plan := MonthlyPlan{
		RemainingMonthlyPct:    rem,
		TargetRemainingPct:     target,
		PctToBurn:              pctToBurn,
		MonthlyPctPerWeekly:    perWeekly,
		HoursUntilMonthlyReset: hoursLeft,
	}
	if pctToBurn > 0 {
		plan.ExactWeeklyChunksNeeded = pctToBurn / perWeekly
		plan.FullWeeklyChunksNeeded = int(math.Ceil(plan.ExactWeeklyChunksNeeded))
		plan.SpanDaysNeeded = plan.ExactWeeklyChunksNeeded * 7.0
		plan.SpanFullWeeks = int(math.Floor(plan.SpanDaysNeeded / 7.0))
		plan.SpanRemainderDays = int(math.Round(plan.SpanDaysNeeded - float64(plan.SpanFullWeeks)*7.0))
		if plan.SpanRemainderDays >= 7 {
			plan.SpanFullWeeks++
			plan.SpanRemainderDays = 0
		}
		if in.PctMonthlyPerCodingHour > 0 {
			plan.EstCodingHoursNeeded = pctToBurn / in.PctMonthlyPerCodingHour
		}
	}
	if hoursLeft > 0 {
		if in.WeeklyResetAt != nil && in.WeeklyResetAt.Year() > 1971 && in.WeeklyResetAt.After(in.Now) && in.WeeklyResetAt.Before(*in.MonthlyResetAt) {
			plan.WeeklyCyclesFit = 1 + int(math.Ceil(in.MonthlyResetAt.Sub(*in.WeeklyResetAt).Hours()/168.0))
		} else {
			plan.WeeklyCyclesFit = int(math.Ceil(hoursLeft / 168.0))
		}
	}
	return plan
}

// EstimateWeeklyPlan computes the 5-hour reset plan to drive remaining weekly quota under TargetRemainingPct.
// Plans without a 5-hour limit (e.g., Codex $100+ tiers) cleanly bypass 5h math.
func EstimateWeeklyPlan(in PlanInput) WeeklyPlan {
	loc := in.Location
	if loc == nil {
		loc = time.UTC
	}
	target := in.TargetRemainingPct
	if target < 0 {
		target = 5
	}
	leadHours := in.UnderuseLeadHours
	if leadHours <= 0 {
		leadHours = 48
	}
	minRem := in.UnderuseMinRemainingPct
	if minRem <= 0 {
		minRem = 25
	}

	remainingWeekly := clamp(100.0-in.CurrentWeeklyUsedPct, 0, 100)
	pctToBurn := math.Max(0, remainingWeekly-target)

	var hoursUntilReset float64
	if in.WeeklyResetAt != nil && in.WeeklyResetAt.Year() > 1971 && in.WeeklyResetAt.After(in.Now) {
		hoursUntilReset = in.WeeklyResetAt.Sub(in.Now).Hours()
	}

	plan := WeeklyPlan{
		Has5hPlanner:          in.Has5hWindow && in.HasWeeklyWindow,
		RemainingWeeklyPct:    remainingWeekly,
		TargetRemainingPct:    target,
		PctToBurn:             pctToBurn,
		LearnedWeeklyPctPer5h: in.LearnedWeeklyPctPer5h,
		Confidence:            in.LearnedConfidence,
		ConfidenceLabel:       ConfidenceLabel(in.LearnedConfidence, in.LearnedSamples),
		HoursUntilWeeklyReset: hoursUntilReset,
	}

	if !in.Has5hWindow {
		plan.Has5hPlanner = false
		plan.StatusMessage = "No 5-hour cap on this plan — weekly limit only."
		if in.HasWeeklyWindow && hoursUntilReset > 0 && hoursUntilReset <= float64(leadHours) && remainingWeekly >= minRem {
			plan.UnderutilizationRisk = true
			plan.StatusMessage = "Weekly quota underutilization risk (no 5h cap)."
		}
		return plan
	}

	if !in.HasWeeklyWindow {
		plan.StatusMessage = "5-hour rolling window only."
		return plan
	}

	per5h := in.LearnedWeeklyPctPer5h
	if per5h <= 0 {
		per5h = 20.0
	}
	plan.LearnedWeeklyPctPer5h = per5h
	plan.Exact5hBlocksNeeded = pctToBurn / per5h
	plan.SpanHoursNeeded = plan.Exact5hBlocksNeeded * 5.0
	if pctToBurn > 0 {
		plan.Full5hResetsNeeded = int(math.Ceil(plan.Exact5hBlocksNeeded))
		plan.FullBlockSpanHours = float64(plan.Full5hResetsNeeded) * 5.0
		if in.PctWeeklyPerCodingHour > 0 {
			plan.EstCodingHoursNeeded = pctToBurn / in.PctWeeklyPerCodingHour
		}
	}

	if in.WeeklyResetAt != nil && in.WeeklyResetAt.Year() > 1971 && in.WeeklyResetAt.After(in.Now) {
		plan.Realistic5hBlocksFit = CountFitting5hBlocks(in.Now, in.Current5hResetAt, *in.WeeklyResetAt, in.ActiveHours, loc)
	}

	nearReset := hoursUntilReset > 0 && hoursUntilReset <= float64(leadHours)
	if pctToBurn > 0 && ((nearReset && remainingWeekly >= minRem) || (plan.Realistic5hBlocksFit > 0 && plan.Full5hResetsNeeded >= plan.Realistic5hBlocksFit)) {
		plan.UnderutilizationRisk = true
		plan.StatusMessage = "Prioritize this provider to burn remaining weekly quota before reset."
	} else if pctToBurn == 0 {
		plan.StatusMessage = "On target — remaining weekly quota is already under goal."
	} else {
		plan.StatusMessage = "Healthy pace — plenty of waking 5h blocks remain."
	}

	// Start-the-clock nudge: only when an active weekly window exists and either underutilization
	// risk is flagged or weekly reset is within 72h, so fresh idle weeks aren't spammed every morning.
	hasActiveWeekly := in.WeeklyResetAt != nil && in.WeeklyResetAt.Year() > 1971 && in.WeeklyResetAt.After(in.Now)
	if hasActiveWeekly && in.Current5hIdle && in.ActiveHours.Contains(in.Now, loc) && remainingWeekly >= minRem && (plan.UnderutilizationRisk || hoursUntilReset <= 72) {
		localNow := in.Now.In(loc)
		endHour := in.ActiveHours.EndHour
		if endHour == 0 {
			endHour = 24
		}
		endToday := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc).Add(time.Duration(endHour) * time.Hour)
		if endToday.Sub(localNow) >= 5*time.Hour {
			plan.StartClockNudge = true
		}
	}

	return plan
}

// CountFitting5hBlocks simulates starting 5-hour rolling windows strictly within activeHours
// between now (or current5hResetAt if later) and weeklyResetAt.
func CountFitting5hBlocks(now time.Time, current5hResetAt *time.Time, weeklyResetAt time.Time, activeHours config.HoursWindow, loc *time.Location) int {
	if loc == nil {
		loc = time.UTC
	}
	if !weeklyResetAt.After(now) {
		return 0
	}
	cursor := now.In(loc)
	if current5hResetAt != nil && current5hResetAt.Year() > 1971 && current5hResetAt.After(now) {
		cursor = current5hResetAt.In(loc)
	}
	end := weeklyResetAt.In(loc)
	blocks := 0
	// Safety cap to avoid infinite loops on absurd inputs.
	for i := 0; i < 200; i++ {
		cursor = snapIntoActiveWindow(cursor, activeHours, loc)
		if !cursor.Before(end) {
			break
		}
		// Count the block as fitting as long as it starts inside active hours before the weekly reset.
		blocks++
		cursor = cursor.Add(5 * time.Hour)
	}
	return blocks
}

func snapIntoActiveWindow(t time.Time, w config.HoursWindow, loc *time.Location) time.Time {
	lt := t.In(loc)
	if w.StartHour == w.EndHour {
		return lt
	}
	if w.Contains(lt, loc) {
		return lt
	}
	// Move forward to the next StartHour in loc.
	candidate := time.Date(lt.Year(), lt.Month(), lt.Day(), w.StartHour, 0, 0, 0, loc)
	if !candidate.After(lt) {
		candidate = candidate.AddDate(0, 0, 1)
	}
	return candidate
}
