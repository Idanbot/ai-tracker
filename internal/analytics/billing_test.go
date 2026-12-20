package analytics

import (
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func TestInclusiveMonthsElapsedAndBillingSummary(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	if got := InclusiveMonthsElapsed("2026-01", "2026-03", false, now); got != 3 {
		t.Fatalf("expected 3 months, got %d", got)
	}
	if got := InclusiveMonthsElapsed("2026-10", "", true, now); got != 3 {
		t.Fatalf("expected 3 present months (Oct..Dec), got %d", got)
	}
	// Future end month capped at current month.
	if got := InclusiveMonthsElapsed("2026-11", "2027-06", false, now); got != 2 {
		t.Fatalf("expected 2 capped months (Nov..Dec), got %d", got)
	}
	// Future start month yields 0 elapsed months.
	if got := InclusiveMonthsElapsed("2027-01", "", true, now); got != 0 {
		t.Fatalf("expected 0 future months, got %d", got)
	}
	if _, _, err := ParseYearMonth("2026-13"); err == nil {
		t.Fatal("expected error for invalid month 2026-13")
	}

	cfg := config.DefaultConfig()
	plans := []store.SubscriptionPlan{
		{ID: 1, Provider: "codex", PlanName: "Plus", MonthlyPriceUSD: 20, StartMonth: "2026-01", EndMonth: "2026-09", IsPresent: false},
		{ID: 2, Provider: "codex", PlanName: "Pro", MonthlyPriceUSD: 100, StartMonth: "2026-10", IsPresent: true},
		{ID: 3, Provider: "opencode", PlanName: "Go", MonthlyPriceUSD: 10, StartMonth: "2026-07", IsPresent: true},
	}
	sum := ComputeBillingSummary(cfg, plans, now)

	// codex: 9*20 + 3*100 = 480 (12m, run rate $100)
	// opencode: 6*10 = 60 (6m, run rate $10)
	// antigravity (no manual history -> 1m default $20)
	if sum.TotalSpentUSD != 560 {
		t.Fatalf("expected TotalSpentUSD=560, got %.2f", sum.TotalSpentUSD)
	}
	if sum.CurrentMonthlyUSD != 130 || sum.ProjectedAnnualUSD != 1560 {
		t.Fatalf("unexpected forecast: monthly=%.2f annual=%.2f", sum.CurrentMonthlyUSD, sum.ProjectedAnnualUSD)
	}
	if sum.TotalMonthsPaid != 19 {
		t.Fatalf("expected 19 total months paid, got %d", sum.TotalMonthsPaid)
	}

	// PlanCostForPeriod: isAll returns exact billing history total ($12 for 2 months at $6/mo)
	studentPlans := []store.SubscriptionPlan{
		{ID: 1, Provider: "antigravity", PlanName: "Pro Student", MonthlyPriceUSD: 6, StartMonth: "2026-11", IsPresent: true},
	}
	costAll, usedManual, months := PlanCostForPeriod(cfg, studentPlans, "antigravity", time.Unix(0, 0).UTC(), now, true, 300)
	if !usedManual || months != 2 || costAll != 12 {
		t.Fatalf("expected manual all-time cost=12 (2m), got cost=%.2f used=%v months=%d", costAll, usedManual, months)
	}

	// Bounded 30d window (Nov 20..Dec 20): 10/30 of Nov + 20/31 of Dec (approx 0.978 * $6 ≈ $5.87)
	cost30, used30, m30 := PlanCostForPeriod(cfg, studentPlans, "antigravity", now.AddDate(0, 0, -30), now, false, 30)
	if !used30 || m30 != 2 || cost30 < 5.5 || cost30 > 6.5 {
		t.Fatalf("expected prorated 30d student cost ~$5.87, got %.2f (months=%d used=%v)", cost30, m30, used30)
	}

	// Fallback when provider has no manual history
	costFB, usedFB, _ := PlanCostForPeriod(cfg, studentPlans, "codex", now.AddDate(0, 0, -30), now, false, 30)
	if usedFB || costFB != 20 {
		t.Fatalf("expected fallback cost=20, got %.2f used=%v", costFB, usedFB)
	}
}
