package analytics

import (
	"fmt"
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
	RatioBand               *RatioBand // optional low/mid/high 5h->weekly band
	TargetRemainingPct      float64    // default 5.0
	UnderuseLeadHours       int        // default 48
	UnderuseMinRemainingPct float64    // default 25.0
	PctWeeklyPerCodingHour  float64    // optional observed active-coding weekly burn rate
	ActiveHours             config.HoursWindow
	Location                *time.Location
}

// WeeklyPlan summarizes how many full 5h resets are needed (with low/mid/high ratio bands)
// vs. how many fit in active hours before weekly reset.
type WeeklyPlan struct {
	Has5hPlanner            bool       `json:"has_5h_planner"`
	RemainingWeeklyPct      float64    `json:"remaining_weekly_pct"`
	TargetRemainingPct      float64    `json:"target_remaining_pct"`
	PctToBurn               float64    `json:"pct_to_burn"`
	LearnedWeeklyPctPer5h   float64    `json:"learned_weekly_pct_per_5h"`
	Confidence              float64    `json:"confidence"`
	ConfidenceLabel         string     `json:"confidence_label"`
	Ratio5hToWeekly         *RatioBand `json:"ratio_5h_to_weekly,omitempty"`
	Exact5hBlocksNeeded     float64    `json:"exact_5h_blocks_needed"`
	Exact5hBlocksLow        float64    `json:"exact_5h_blocks_low"`
	Exact5hBlocksHigh       float64    `json:"exact_5h_blocks_high"`
	Full5hResetsNeeded      int        `json:"full_5h_resets_needed"`
	Full5hResetsLow         int        `json:"full_5h_resets_low"`
	Full5hResetsHigh        int        `json:"full_5h_resets_high"`
	FullDeplete5hBlocksLow  float64    `json:"full_deplete_5h_blocks_low"`
	FullDeplete5hBlocksMid  float64    `json:"full_deplete_5h_blocks_mid"`
	FullDeplete5hBlocksHigh float64    `json:"full_deplete_5h_blocks_high"`
	Current5hRemainingFrac  float64    `json:"current_5h_remaining_frac"`
	Fresh5hBlocksLow        int        `json:"fresh_5h_blocks_low"`
	Fresh5hBlocksMid        int        `json:"fresh_5h_blocks_mid"`
	Fresh5hBlocksHigh       int        `json:"fresh_5h_blocks_high"`
	SpanHoursNeeded         float64    `json:"span_hours_needed"`
	FullBlockSpanHours      float64    `json:"full_block_span_hours"`
	EstCodingHoursNeeded    float64    `json:"est_coding_hours_needed,omitempty"`
	Realistic5hBlocksFit    int        `json:"realistic_5h_blocks_fit"`
	TotalCapacity5hBlocks   float64    `json:"total_capacity_5h_blocks"`
	HoursUntilWeeklyReset   float64    `json:"hours_until_weekly_reset"`
	Feasibility             string     `json:"feasibility"` // on_target | can_deplete | tight | impossible | no_5h_cap | no_weekly
	MinWasteAtResetPct      float64    `json:"min_waste_at_reset_pct"`
	ExpectedWasteAtResetPct float64    `json:"expected_waste_at_reset_pct"`
	RequiredWeeklyPctPerDay float64    `json:"required_weekly_pct_per_day,omitempty"`
	Required5hBlocksPerDay  float64    `json:"required_5h_blocks_per_day,omitempty"`
	UnderutilizationRisk    bool       `json:"underutilization_risk"`
	StartClockNudge         bool       `json:"start_clock_nudge"`
	StatusMessage           string     `json:"status_message"`
}

// MonthlyPlanInput contains inputs for estimating weekly chunks and chained 5h blocks needed to exhaust a monthly allowance.
type MonthlyPlanInput struct {
	Now                     time.Time
	CurrentMonthlyUsedPct   float64
	CurrentWeeklyUsedPct    float64
	HasWeeklyWindow         bool
	Has5hWindow             bool
	MonthlyResetAt          *time.Time
	WeeklyResetAt           *time.Time
	WeeklyShareOfMonthlyPct float64    // e.g., 50 for OpenCode Go; falls back to 25 if <= 0
	RatioWeeklyToMonthly    *RatioBand // optional learned weekly->monthly ratio band
	Ratio5hToMonthly        *RatioBand // optional learned/derived 5h->monthly ratio band
	TargetRemainingPct      float64    // default 5.0
	PctMonthlyPerCodingHour float64    // optional active-coding monthly burn rate
}

// MonthlyPlan summarizes weekly chunks, chained 5h blocks, week/day span, weekly cap constraints, and coding hours.
type MonthlyPlan struct {
	RemainingMonthlyPct       float64    `json:"remaining_monthly_pct"`
	TargetRemainingPct        float64    `json:"target_remaining_pct"`
	PctToBurn                 float64    `json:"pct_to_burn"`
	MonthlyPctPerWeekly       float64    `json:"monthly_pct_per_weekly"`
	RatioWeeklyToMonthly      *RatioBand `json:"ratio_weekly_to_monthly,omitempty"`
	Ratio5hToMonthly          *RatioBand `json:"ratio_5h_to_monthly,omitempty"`
	ExactWeeklyChunksNeeded   float64    `json:"exact_weekly_chunks_needed"`
	ExactWeeklyChunksLow      float64    `json:"exact_weekly_chunks_low"`
	ExactWeeklyChunksHigh     float64    `json:"exact_weekly_chunks_high"`
	FullWeeklyChunksNeeded    int        `json:"full_weekly_chunks_needed"`
	FullWeeklyChunksLow       int        `json:"full_weekly_chunks_low"`
	FullWeeklyChunksHigh      int        `json:"full_weekly_chunks_high"`
	Exact5hBlocksLow          float64    `json:"exact_5h_blocks_low,omitempty"`
	Exact5hBlocksMid          float64    `json:"exact_5h_blocks_mid,omitempty"`
	Exact5hBlocksHigh         float64    `json:"exact_5h_blocks_high,omitempty"`
	Full5hBlocksLow           int        `json:"full_5h_blocks_low,omitempty"`
	Full5hBlocksMid           int        `json:"full_5h_blocks_mid,omitempty"`
	Full5hBlocksHigh          int        `json:"full_5h_blocks_high,omitempty"`
	SpanDaysNeeded            float64    `json:"span_days_needed"`
	SpanFullWeeks             int        `json:"span_full_weeks"`
	SpanRemainderDays         int        `json:"span_remainder_days"`
	EstCodingHoursNeeded      float64    `json:"est_coding_hours_needed,omitempty"`
	WeeklyCyclesFit           int        `json:"weekly_cycles_fit"`
	MaxBurnableBeforeResetPct float64    `json:"max_burnable_before_reset_pct,omitempty"`
	WeeklyCapConstrains       bool       `json:"weekly_cap_constrains"`
	MinWasteAtResetPct        float64    `json:"min_waste_at_reset_pct"`
	Feasibility               string     `json:"feasibility"` // on_target | can_deplete | tight | impossible
	HoursUntilMonthlyReset    float64    `json:"hours_until_monthly_reset"`
}

// EstimateMonthlyPlan estimates how many weekly chunks, chained 5h blocks, and week+day span are needed
// to drive remaining monthly quota under TargetRemainingPct, respecting weekly cap boundaries.
func EstimateMonthlyPlan(in MonthlyPlanInput) MonthlyPlan {
	target := in.TargetRemainingPct
	if target < 0 {
		target = 5
	}
	perWeekly := in.WeeklyShareOfMonthlyPct
	if in.RatioWeeklyToMonthly != nil && in.RatioWeeklyToMonthly.MidPct > 0 {
		perWeekly = in.RatioWeeklyToMonthly.MidPct
	}
	if perWeekly <= 0 {
		perWeekly = 25.0
	}
	wBand := RatioBandFromScalar(RatioPairWeeklyToMonthly, perWeekly, 0, 0, in.WeeklyShareOfMonthlyPct > 0)
	if in.RatioWeeklyToMonthly != nil && in.RatioWeeklyToMonthly.MidPct > 0 {
		wBand = *in.RatioWeeklyToMonthly
	}

	rem := clamp(100.0-in.CurrentMonthlyUsedPct, 0, 100)
	pctToBurn := math.Max(0, rem-target)

	var hoursLeft float64
	if in.MonthlyResetAt != nil && in.MonthlyResetAt.Year() > 1971 && in.MonthlyResetAt.After(in.Now) {
		hoursLeft = in.MonthlyResetAt.Sub(in.Now).Hours()
	}

	plan := MonthlyPlan{
		RemainingMonthlyPct:    round1(rem),
		TargetRemainingPct:     target,
		PctToBurn:              round1(pctToBurn),
		MonthlyPctPerWeekly:    wBand.MidPct,
		RatioWeeklyToMonthly:   &wBand,
		Ratio5hToMonthly:       in.Ratio5hToMonthly,
		HoursUntilMonthlyReset: hoursLeft,
		Feasibility:            "on_target",
	}

	if hoursLeft > 0 {
		if in.WeeklyResetAt != nil && in.WeeklyResetAt.Year() > 1971 && in.WeeklyResetAt.After(in.Now) && in.WeeklyResetAt.Before(*in.MonthlyResetAt) {
			plan.WeeklyCyclesFit = 1 + int(math.Ceil(in.MonthlyResetAt.Sub(*in.WeeklyResetAt).Hours()/168.0))
		} else {
			plan.WeeklyCyclesFit = int(math.Ceil(hoursLeft / 168.0))
		}
	}

	if pctToBurn > 0 {
		plan.ExactWeeklyChunksNeeded = pctToBurn / wBand.MidPct
		plan.ExactWeeklyChunksLow = round2(pctToBurn / wBand.HighPct)
		plan.ExactWeeklyChunksHigh = round2(pctToBurn / wBand.LowPct)
		plan.FullWeeklyChunksNeeded = int(math.Ceil(plan.ExactWeeklyChunksNeeded))
		plan.FullWeeklyChunksLow = int(math.Ceil(plan.ExactWeeklyChunksLow))
		plan.FullWeeklyChunksHigh = int(math.Ceil(plan.ExactWeeklyChunksHigh))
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
		if in.Has5hWindow && in.Ratio5hToMonthly != nil && in.Ratio5hToMonthly.MidPct > 0 {
			plan.Exact5hBlocksLow = round2(pctToBurn / in.Ratio5hToMonthly.HighPct)
			plan.Exact5hBlocksMid = round2(pctToBurn / in.Ratio5hToMonthly.MidPct)
			plan.Exact5hBlocksHigh = round2(pctToBurn / in.Ratio5hToMonthly.LowPct)
			plan.Full5hBlocksLow = int(math.Ceil(plan.Exact5hBlocksLow))
			plan.Full5hBlocksMid = int(math.Ceil(plan.Exact5hBlocksMid))
			plan.Full5hBlocksHigh = int(math.Ceil(plan.Exact5hBlocksHigh))
		}

		// Evaluate weekly-cap constraint on maximum burnable monthly quota before monthly reset.
		if plan.WeeklyCyclesFit > 0 {
			curWeekFrac := 1.0
			if in.HasWeeklyWindow {
				curWeekFrac = clamp(100.0-in.CurrentWeeklyUsedPct, 0, 100) / 100.0
			}
			extraWeeks := math.Max(0, float64(plan.WeeklyCyclesFit-1))
			maxBurnHigh := clamp((curWeekFrac+extraWeeks)*wBand.HighPct, 0, 100)
			maxBurnLow := clamp((curWeekFrac+extraWeeks)*wBand.LowPct, 0, 100)
			plan.MaxBurnableBeforeResetPct = round1(maxBurnHigh)

			if in.HasWeeklyWindow && maxBurnHigh < pctToBurn {
				plan.WeeklyCapConstrains = true
				plan.Feasibility = "impossible"
				plan.MinWasteAtResetPct = round1(math.Max(0, rem-maxBurnHigh))
			} else if maxBurnLow >= pctToBurn {
				plan.Feasibility = "can_deplete"
			} else {
				plan.Feasibility = "tight"
			}
		} else {
			plan.Feasibility = "can_deplete"
		}
	}
	return plan
}

// EstimateWeeklyPlan computes the 5-hour reset plan (with low/mid/high bounds, active partial-block credit,
// and feasibility verdict) to drive remaining weekly quota under TargetRemainingPct.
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

	var band RatioBand
	if in.RatioBand != nil && in.RatioBand.MidPct > 0 {
		band = *in.RatioBand
	} else {
		per5h := in.LearnedWeeklyPctPer5h
		if per5h <= 0 {
			per5h = 20.0
		}
		band = RatioBandFromScalar(RatioPair5hToWeekly, per5h, in.LearnedConfidence, in.LearnedSamples, false)
	}

	plan := WeeklyPlan{
		Has5hPlanner:          in.Has5hWindow && in.HasWeeklyWindow,
		RemainingWeeklyPct:    remainingWeekly,
		TargetRemainingPct:    target,
		PctToBurn:             pctToBurn,
		LearnedWeeklyPctPer5h: band.MidPct,
		Confidence:            band.Confidence,
		ConfidenceLabel:       band.ConfidenceLabel,
		HoursUntilWeeklyReset: hoursUntilReset,
	}

	if !in.Has5hWindow {
		plan.Has5hPlanner = false
		plan.Feasibility = "no_5h_cap"
		if pctToBurn > 0 && in.PctWeeklyPerCodingHour > 0 {
			plan.EstCodingHoursNeeded = pctToBurn / in.PctWeeklyPerCodingHour
		}
		if pctToBurn > 0 && hoursUntilReset > 0 {
			plan.RequiredWeeklyPctPerDay = round1(pctToBurn / math.Max(hoursUntilReset/24.0, 1.0/24.0))
		}
		plan.StatusMessage = "No 5-hour cap on this plan — weekly limit only."
		if in.HasWeeklyWindow && hoursUntilReset > 0 && hoursUntilReset <= float64(leadHours) && remainingWeekly >= minRem {
			plan.UnderutilizationRisk = true
			plan.StatusMessage = "Weekly quota underutilization risk (no 5h cap)."
		}
		return plan
	}

	if !in.HasWeeklyWindow {
		plan.Feasibility = "no_weekly"
		plan.StatusMessage = "5-hour rolling window only."
		return plan
	}

	plan.Ratio5hToWeekly = &band
	plan.Exact5hBlocksNeeded = pctToBurn / band.MidPct
	plan.Exact5hBlocksLow = round2(pctToBurn / band.HighPct)
	plan.Exact5hBlocksHigh = round2(pctToBurn / band.LowPct)
	plan.FullDeplete5hBlocksLow = round2(remainingWeekly / band.HighPct)
	plan.FullDeplete5hBlocksMid = round2(remainingWeekly / band.MidPct)
	plan.FullDeplete5hBlocksHigh = round2(remainingWeekly / band.LowPct)
	plan.SpanHoursNeeded = plan.Exact5hBlocksNeeded * 5.0

	if !in.Current5hIdle && in.Current5hResetAt != nil && in.Current5hResetAt.Year() > 1971 && in.Current5hResetAt.After(in.Now) {
		plan.Current5hRemainingFrac = round2(clamp(100.0-in.Current5hUsedPct, 0, 100) / 100.0)
	}

	if pctToBurn > 0 {
		plan.Full5hResetsNeeded = int(math.Ceil(plan.Exact5hBlocksNeeded))
		plan.Full5hResetsLow = int(math.Ceil(plan.Exact5hBlocksLow))
		plan.Full5hResetsHigh = int(math.Ceil(plan.Exact5hBlocksHigh))
		plan.FullBlockSpanHours = float64(plan.Full5hResetsNeeded) * 5.0

		plan.Fresh5hBlocksLow = int(math.Ceil(math.Max(0, plan.Exact5hBlocksLow-plan.Current5hRemainingFrac)))
		plan.Fresh5hBlocksMid = int(math.Ceil(math.Max(0, plan.Exact5hBlocksNeeded-plan.Current5hRemainingFrac)))
		plan.Fresh5hBlocksHigh = int(math.Ceil(math.Max(0, plan.Exact5hBlocksHigh-plan.Current5hRemainingFrac)))

		if in.PctWeeklyPerCodingHour > 0 {
			plan.EstCodingHoursNeeded = pctToBurn / in.PctWeeklyPerCodingHour
		}
		if hoursUntilReset > 0 {
			daysLeft := math.Max(hoursUntilReset/24.0, 5.0/24.0)
			plan.RequiredWeeklyPctPerDay = round1(pctToBurn / daysLeft)
			plan.Required5hBlocksPerDay = round2(plan.Exact5hBlocksNeeded / daysLeft)
		}
	}

	if in.WeeklyResetAt != nil && in.WeeklyResetAt.Year() > 1971 && in.WeeklyResetAt.After(in.Now) {
		plan.Realistic5hBlocksFit = CountFitting5hBlocks(in.Now, in.Current5hResetAt, *in.WeeklyResetAt, in.ActiveHours, loc)
	}
	plan.TotalCapacity5hBlocks = round2(plan.Current5hRemainingFrac + float64(plan.Realistic5hBlocksFit))

	// Feasibility & waste estimation when reset timestamp is known.
	if pctToBurn == 0 {
		plan.Feasibility = "on_target"
	} else if hoursUntilReset > 0 {
		capBlocks := plan.TotalCapacity5hBlocks
		plan.MinWasteAtResetPct = round1(math.Max(0, remainingWeekly-capBlocks*band.HighPct))
		plan.ExpectedWasteAtResetPct = round1(math.Max(0, remainingWeekly-capBlocks*band.MidPct))
		switch {
		case plan.Exact5hBlocksHigh <= capBlocks:
			plan.Feasibility = "can_deplete"
		case plan.Exact5hBlocksLow <= capBlocks:
			plan.Feasibility = "tight"
		default:
			plan.Feasibility = "impossible"
		}
	} else {
		plan.Feasibility = "can_deplete"
	}

	nearReset := hoursUntilReset > 0 && hoursUntilReset <= float64(leadHours)
	if pctToBurn > 0 && ((nearReset && remainingWeekly >= minRem) || plan.Feasibility == "impossible" || (plan.Realistic5hBlocksFit > 0 && plan.Fresh5hBlocksMid >= plan.Realistic5hBlocksFit && plan.Feasibility == "tight")) {
		plan.UnderutilizationRisk = true
		if plan.Feasibility == "impossible" && plan.MinWasteAtResetPct > 0 {
			plan.StatusMessage = fmt.Sprintf("Cannot fully deplete before reset (~%.0f%%+ likely unused).", plan.MinWasteAtResetPct)
		} else {
			plan.StatusMessage = "Prioritize this provider to burn remaining weekly quota before reset."
		}
	} else if pctToBurn == 0 {
		plan.StatusMessage = "On target — remaining weekly quota is already under goal."
	} else if plan.Feasibility == "tight" {
		plan.StatusMessage = "Tight window — start waking 5h cycles promptly to avoid waste."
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
