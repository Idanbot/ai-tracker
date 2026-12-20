package analytics

import (
	"testing"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

func TestComputeInsightsAndBadges(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	hourly := make([]store.HourlyCadencePoint, 24)
	hourly[23] = store.HourlyCadencePoint{Hour: 23, Tokens: 500_000, Events: 5}
	weekday := make([]store.WeekdayCadencePoint, 7)
	weekday[2] = store.WeekdayCadencePoint{Weekday: 2, Tokens: 900_000, ActiveDays: 3}

	out := ComputeInsights(InsightsInput{
		Now: now,
		Summaries: []store.ProviderAccountSummary{
			{
				Provider:          "codex",
				LifetimeTokens:    10_500_000_000,
				PeakDailyTokens:   260_000_000,
				LongestTurnSec:    30_000,
				CurrentStreakDays: 4,
				LongestStreakDays: 43,
				ActiveDays:        240,
			},
		},
		AllTimeByProv: map[string]store.ProviderAllTimeTotals{
			"codex":       {Provider: "codex", TotalTokens: 9_800_000_000, TotalEvents: 100, InputTokens: 200, CachedToks: 800, APIUSD: 10000},
			"antigravity": {Provider: "antigravity", TotalTokens: 100_000_000, TotalEvents: 20, InputTokens: 100, CachedToks: 400, APIUSD: 320},
			"opencode":    {Provider: "opencode", TotalTokens: 50_000_000, TotalEvents: 10, InputTokens: 50, CachedToks: 50, APIUSD: 400},
		},
		DailyHeatmap: []struct {
			Date   string
			Tokens int64
		}{
			{Date: "2026-12-19", Tokens: 200_000_000},
			{Date: "2026-12-10", Tokens: 100_000_000},
		},
		HourlyCadence:  hourly,
		WeekdayCadence: weekday,
		TotalSessions:  420,
		Billing:        BillingSummary{TotalSpentUSD: 362},
		AllTimeROIs: map[string]ProviderROISummary{
			"codex":       {CacheSavedUSD: 2500},
			"antigravity": {CacheSavedUSD: 120},
		},
		FavoriteModel: "gpt-6.3-astra",
	})

	// Deduped lifetime: 10.5B (codex official > 9.8B local) + 100M + 50M = 10.65B
	if out.LifetimeTokens != 10_650_000_000 {
		t.Fatalf("expected 10.65B deduped lifetime tokens, got %d", out.LifetimeTokens)
	}
	if out.TotalActiveDays != 240 || out.LongestStreakDays != 43 || out.BusiestWeekday != "Tuesday" || out.PeakHour != 23 {
		t.Fatalf("unexpected insight metrics: %+v", out)
	}
	if out.CacheSavedUSD != 2620 {
		t.Fatalf("expected cache saved 2620, got %.2f", out.CacheSavedUSD)
	}
	if out.Momentum7dPct != 100 {
		t.Fatalf("expected 100%% momentum, got %.2f", out.Momentum7dPct)
	}
	byID := map[string]AchievementBadge{}
	for _, b := range out.Achievements {
		byID[b.ID] = b
	}
	if byID["token-club"].Tier != "gold" || byID["roi-titan"].Tier != "gold" || byID["coding-rhythm"].Title != "Night Owl" || byID["multi-provider"].Tier != "gold" {
		t.Fatalf("unexpected badges: %+v", byID)
	}
}
