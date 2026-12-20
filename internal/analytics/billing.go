package analytics

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// ProviderBillingSummary aggregates historical subscription spend and active forecast for one provider.
type ProviderBillingSummary struct {
	Provider           string  `json:"provider"`
	DisplayName        string  `json:"display_name"`
	TotalSpentUSD      float64 `json:"total_spent_usd"`
	TotalMonthsPaid    int     `json:"total_months_paid"`
	CurrentMonthlyUSD  float64 `json:"current_monthly_usd"`
	ProjectedAnnualUSD float64 `json:"projected_annual_usd"`
	HasManualHistory   bool    `json:"has_manual_history"`
	ActivePlansCount   int     `json:"active_plans_count"`
}

// BillingSummary aggregates total historical subscription spend and active run-rate across all providers.
type BillingSummary struct {
	TotalSpentUSD      float64                  `json:"total_spent_usd"`
	CurrentMonthlyUSD  float64                  `json:"current_monthly_usd"`
	ProjectedAnnualUSD float64                  `json:"projected_annual_usd"`
	TotalMonthsPaid    int                      `json:"total_months_paid"`
	ByProvider         []ProviderBillingSummary `json:"by_provider"`
}

// ParseYearMonth validates and parses a YYYY-MM string into (year, month).
func ParseYearMonth(raw string) (int, int, error) {
	s := strings.TrimSpace(raw)
	parts := strings.Split(s, "-")
	if len(parts) != 2 || len(parts[0]) != 4 || len(parts[1]) != 2 {
		return 0, 0, fmt.Errorf("invalid month %q (expected YYYY-MM)", raw)
	}
	y, err := strconv.Atoi(parts[0])
	if err != nil || y < 2000 || y > 2100 {
		return 0, 0, fmt.Errorf("invalid year in %q", raw)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 1 || m > 12 {
		return 0, 0, fmt.Errorf("invalid month number in %q", raw)
	}
	return y, m, nil
}

// InclusiveMonthsElapsed counts inclusive months from startYM to min(endYM, nowYM).
func InclusiveMonthsElapsed(startYM, endYM string, isPresent bool, now time.Time) int {
	sy, sm, err := ParseYearMonth(startYM)
	if err != nil {
		return 0
	}
	nowY, nowM := now.UTC().Year(), int(now.UTC().Month())
	ey, em := nowY, nowM
	if !isPresent && strings.TrimSpace(endYM) != "" {
		py, pm, perr := ParseYearMonth(endYM)
		if perr != nil {
			return 0
		}
		if py < ey || (py == ey && pm < em) {
			ey, em = py, pm
		}
	}
	startIdx := sy*12 + (sm - 1)
	endIdx := ey*12 + (em - 1)
	if endIdx < startIdx {
		return 0
	}
	return endIdx - startIdx + 1
}

// ComputeBillingSummary calculates Total Spent (all elapsed months of saved plans) and active monthly/annual forecasts.
// Enabled providers with zero saved plans fall back to 1 current month at their configured monthly_price_usd.
func ComputeBillingSummary(cfg *config.Config, plans []store.SubscriptionPlan, now time.Time) BillingSummary {
	byProv := map[string]*ProviderBillingSummary{}
	ensure := func(prov string) *ProviderBillingSummary {
		p := strings.ToLower(strings.TrimSpace(prov))
		if s, ok := byProv[p]; ok {
			return s
		}
		display := p
		if pc, ok := cfg.Providers[p]; ok && pc.DisplayName != "" {
			display = pc.DisplayName
		}
		s := &ProviderBillingSummary{Provider: p, DisplayName: display}
		byProv[p] = s
		return s
	}

	for _, pl := range plans {
		if pl.MonthlyPriceUSD < 0 {
			continue
		}
		s := ensure(pl.Provider)
		s.HasManualHistory = true
		months := InclusiveMonthsElapsed(pl.StartMonth, pl.EndMonth, pl.IsPresent, now)
		s.TotalMonthsPaid += months
		s.TotalSpentUSD += float64(months) * pl.MonthlyPriceUSD
		if pl.IsPresent {
			s.CurrentMonthlyUSD += pl.MonthlyPriceUSD
			s.ActivePlansCount++
		}
	}

	for name, pc := range cfg.Providers {
		if !pc.Enabled {
			continue
		}
		s := ensure(name)
		if !s.HasManualHistory {
			s.TotalMonthsPaid = 1
			s.TotalSpentUSD = pc.MonthlyPriceUSD
			s.CurrentMonthlyUSD = pc.MonthlyPriceUSD
			s.ActivePlansCount = 1
		}
		s.ProjectedAnnualUSD = s.CurrentMonthlyUSD * 12
	}

	var out BillingSummary
	for _, s := range byProv {
		s.ProjectedAnnualUSD = s.CurrentMonthlyUSD * 12
		out.TotalSpentUSD += s.TotalSpentUSD
		out.CurrentMonthlyUSD += s.CurrentMonthlyUSD
		out.ProjectedAnnualUSD += s.ProjectedAnnualUSD
		out.TotalMonthsPaid += s.TotalMonthsPaid
		out.ByProvider = append(out.ByProvider, *s)
	}
	sort.Slice(out.ByProvider, func(i, j int) bool {
		return out.ByProvider[i].Provider < out.ByProvider[j].Provider
	})
	return out
}

// PlanCostForPeriod returns the actual subscription cost for provider over [since, now].
// If manual subscription_plans exist for the provider:
//   - when isAll is true, returns the exact cumulative spend across all elapsed months (matching Total Spent).
//   - when bounded, prorates overlapping calendar months using the active plan rate(s) in each month.
//
// If no manual history exists, it falls back to configured monthly_price_usd scaled by fallbackDays / 30.
func PlanCostForPeriod(
	cfg *config.Config,
	plans []store.SubscriptionPlan,
	provider string,
	since, now time.Time,
	isAll bool,
	fallbackDays float64,
) (cost float64, usedManual bool, monthsPaid int) {
	prov := strings.ToLower(strings.TrimSpace(provider))
	var matched []store.SubscriptionPlan
	for _, pl := range plans {
		if pl.MonthlyPriceUSD < 0 {
			continue
		}
		if strings.ToLower(strings.TrimSpace(pl.Provider)) == prov {
			matched = append(matched, pl)
		}
	}
	if len(matched) == 0 {
		if fallbackDays <= 0 {
			fallbackDays = 30.0
		}
		var monthly float64
		if pc, ok := cfg.Providers[prov]; ok {
			monthly = pc.MonthlyPriceUSD
		}
		months := int(fallbackDays / 30.0)
		if months < 1 {
			months = 1
		}
		return monthly * (fallbackDays / 30.0), false, months
	}

	usedManual = true
	if isAll {
		for _, pl := range matched {
			m := InclusiveMonthsElapsed(pl.StartMonth, pl.EndMonth, pl.IsPresent, now)
			monthsPaid += m
			cost += float64(m) * pl.MonthlyPriceUSD
		}
		return cost, usedManual, monthsPaid
	}

	sinceUTC := since.UTC()
	nowUTC := now.UTC()
	if !nowUTC.After(sinceUTC) {
		return 0, usedManual, 0
	}
	nowIdx := nowUTC.Year()*12 + int(nowUTC.Month()) - 1
	startCur := time.Date(sinceUTC.Year(), sinceUTC.Month(), 1, 0, 0, 0, 0, time.UTC)
	endCur := time.Date(nowUTC.Year(), nowUTC.Month(), 1, 0, 0, 0, 0, time.UTC)
	for cur := startCur; !cur.After(endCur); cur = cur.AddDate(0, 1, 0) {
		mEnd := cur.AddDate(0, 1, 0)
		daysInMonth := mEnd.Sub(cur).Hours() / 24.0
		oStart := sinceUTC
		if cur.After(oStart) {
			oStart = cur
		}
		oEnd := nowUTC
		if mEnd.Before(oEnd) {
			oEnd = mEnd
		}
		overlapDays := oEnd.Sub(oStart).Hours() / 24.0
		if overlapDays <= 0 || daysInMonth <= 0 {
			continue
		}
		ymIdx := cur.Year()*12 + int(cur.Month()) - 1
		var rate float64
		for _, pl := range matched {
			sy, sm, serr := ParseYearMonth(pl.StartMonth)
			if serr != nil {
				continue
			}
			sIdx := sy*12 + (sm - 1)
			eIdx := nowIdx
			if !pl.IsPresent && strings.TrimSpace(pl.EndMonth) != "" {
				py, pm, perr := ParseYearMonth(pl.EndMonth)
				if perr != nil {
					continue
				}
				cand := py*12 + (pm - 1)
				if cand < eIdx {
					eIdx = cand
				}
			}
			if ymIdx >= sIdx && ymIdx <= eIdx {
				rate += pl.MonthlyPriceUSD
			}
		}
		if rate > 0 {
			monthsPaid++
			cost += (overlapDays / daysInMonth) * rate
		}
	}
	return cost, usedManual, monthsPaid
}
