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
