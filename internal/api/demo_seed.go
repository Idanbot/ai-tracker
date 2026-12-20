package api

import (
	"math"
	"time"

	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/poller"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// SeedDemoData populates deterministic, realistic usage events, snapshots, learned weights,
// external drift, provider health, and alerts for local preview and Lighthouse auditing.
func SeedDemoData(s *store.Store, cfg *config.Config, now time.Time) error {
	now = now.UTC()
	nextMon := poller.NextMondayUTC(now)
	nextMonth := poller.NextMonthlyResetUTC(now, 1)
	r5Codex := now.Add(2*time.Hour + 38*time.Minute)
	r5Agy := now.Add(3*time.Hour + 12*time.Minute)
	r5OC := now.Add(4*time.Hour + 5*time.Minute)

	// Learned window ratios
	_ = s.UpsertProviderWindowRatio(store.ProviderWindowRatio{
		Provider: "codex", BucketGroup: "codex", WeeklyPctPer5h: 21.5, SamplesSeen: 7, Confidence: 0.88, UpdatedAt: now,
	})
	_ = s.UpsertProviderWindowRatio(store.ProviderWindowRatio{
		Provider: "antigravity", BucketGroup: "gemini-flash-pro", WeeklyPctPer5h: 19.0, SamplesSeen: 5, Confidence: 0.63, UpdatedAt: now,
	})
	_ = s.UpsertProviderWindowRatio(store.ProviderWindowRatio{
		Provider: "opencode", BucketGroup: "opencode-go", WeeklyPctPer5h: 20.0, SamplesSeen: 4, Confidence: 0.50, UpdatedAt: now,
	})

	// Multi-day historical snapshots for quota trajectory charts in demo/Lighthouse mode.
	for d := 6; d >= 1; d-- {
		ts := now.AddDate(0, 0, -d)
		_, _ = s.InsertQuotaSnapshot(store.QuotaSnapshot{
			TS: ts, Provider: "codex", BucketGroup: "codex", PlanType: "plus", Source: "official_poll",
			Has5hWindow: true, Used5hPct: float64(18 + d*6), Window5hMins: 300,
			HasWeeklyWindow: true, UsedWeeklyPct: float64(8 + (6-d)*5), WindowWeeklyMins: 10080,
		})
		_, _ = s.InsertQuotaSnapshot(store.QuotaSnapshot{
			TS: ts, Provider: "antigravity", BucketGroup: "gemini-flash-pro", PlanType: "pro", Source: "official_poll",
			Has5hWindow: true, Used5hPct: float64(14 + d*4), Window5hMins: 300,
			HasWeeklyWindow: true, UsedWeeklyPct: float64(12 + (6-d)*7), WindowWeeklyMins: 10080,
		})
	}

	// Quota snapshots (latest)
	snaps := []store.QuotaSnapshot{
		{
			TS: now.Add(-18 * time.Minute), Provider: "codex", BucketGroup: "codex", PlanType: "plus", Source: "official_poll",
			Has5hWindow: true, Used5hPct: 44.0, Reset5hAt: &r5Codex, Window5hMins: 300,
			HasWeeklyWindow: true, UsedWeeklyPct: 38.0, ResetWeeklyAt: &nextMon, WindowWeeklyMins: 10080,
		},
		{
			TS: now.Add(-12 * time.Minute), Provider: "antigravity", BucketGroup: "gemini-flash-pro", PlanType: "pro", Source: "official_poll",
			Has5hWindow: true, Used5hPct: 31.0, Reset5hAt: &r5Agy, Window5hMins: 300,
			HasWeeklyWindow: true, UsedWeeklyPct: 52.0, ResetWeeklyAt: &nextMon, WindowWeeklyMins: 10080,
		},
		{
			TS: now.Add(-12 * time.Minute), Provider: "antigravity", BucketGroup: "claude-gpt", PlanType: "pro", Source: "official_poll",
			Has5hWindow: true, Used5hPct: 12.0, Reset5hAt: &r5Agy, Window5hMins: 300,
			HasWeeklyWindow: true, UsedWeeklyPct: 24.0, ResetWeeklyAt: &nextMon, WindowWeeklyMins: 10080,
		},
		{
			TS: now.Add(-8 * time.Minute), Provider: "opencode", BucketGroup: "opencode-go", PlanType: "go", Source: "manual_calibration",
			Has5hWindow: true, Used5hPct: 22.0, Reset5hAt: &r5OC, Window5hMins: 300,
			HasWeeklyWindow: true, UsedWeeklyPct: 41.0, ResetWeeklyAt: &nextMon, WindowWeeklyMins: 10080,
			HasMonthlyWindow: true, UsedMonthlyPct: 58.0, ResetMonthlyAt: &nextMonth,
		},
	}
	for _, sn := range snaps {
		if _, err := s.InsertQuotaSnapshot(sn); err != nil {
			return err
		}
	}

	// External usage drift (simulating work PC + web chat + phone usage outside laptop agent)
	_ = s.InsertExternalUsage(store.ExternalUsageEvent{
		TS: now.Add(-6 * time.Hour), Provider: "codex", BucketGroup: "codex", WindowType: "weekly", DeltaPct: 9.5,
		Note: "external/untracked weekly usage (work PC, web, phone, or cloud)",
	})
	_ = s.InsertExternalUsage(store.ExternalUsageEvent{
		TS: now.Add(-4 * time.Hour), Provider: "codex", BucketGroup: "codex", WindowType: "5h", DeltaPct: 6.0,
		Note: "external/untracked 5h usage (work PC, web, phone, or cloud)",
	})
	_ = s.InsertExternalUsage(store.ExternalUsageEvent{
		TS: now.Add(-5 * time.Hour), Provider: "antigravity", BucketGroup: "gemini-flash-pro", WindowType: "weekly", DeltaPct: 4.0,
		Note: "external/untracked weekly usage (work PC or secondary IDE)",
	})

	// Realistic multi-day usage events across models and effort levels
	specs := []struct {
		provider, client, host, model, effort, project string
		inTok, cacheTok, outTok, reasonTok, durMS      int64
		count                                          int
		est5h, estW                                    float64
	}{
		{"codex", "codex-cli", "laptop", "gpt-6.3-astra", "high", "ai-tracker", 220_000, 180_000, 28_000, 18_000, 420_000, 14, 3.8, 0.85},
		{"codex", "codex-cli", "laptop", "gpt-6.2-sol", "high", "infra-ops", 190_000, 140_000, 24_000, 12_000, 390_000, 8, 3.0, 0.65},
		{"codex", "codex-cli", "laptop", "gpt-6.2-sol", "medium", "infra-ops", 160_000, 120_000, 19_000, 8_000, 360_000, 10, 2.4, 0.52},
		{"antigravity", "agy-cli", "laptop", "gemini-4-neon", "xhigh", "ai-tracker", 260_000, 200_000, 34_000, 26_000, 480_000, 12, 4.1, 0.78},
		{"antigravity", "agy-cli", "laptop", "gemini-4-neon", "medium", "ai-tracker", 190_000, 130_000, 22_000, 10_000, 360_000, 8, 2.6, 0.49},
		{"antigravity", "agy-app", "laptop", "gemini-4-carbon", "medium", "docs-site", 180_000, 90_000, 22_000, 10_000, 300_000, 9, 2.2, 0.45},
		{"antigravity", "agy-cli", "laptop", "gemini-4-hydrogen", "low", "scripts", 140_000, 60_000, 16_000, 2_000, 180_000, 11, 0.9, 0.18},
		{"opencode", "hermes-agent", "homelab", "deepseek-v3", "default", "hermes", 310_000, 240_000, 42_000, 9_000, 390_000, 16, 1.8, 0.36},
		{"opencode", "opencode-tui", "laptop", "kimi-k2.5", "medium", "homelab", 190_000, 110_000, 26_000, 12_000, 330_000, 10, 2.1, 0.42},
	}

	evNum := 0
	for _, sp := range specs {
		for i := 0; i < sp.count; i++ {
			evNum++
			// Spread across last 6 days with clusters of 6-8 min gaps so 1h work rates stay realistic.
			dayOffset := time.Duration(i%5) * 24 * time.Hour
			intraOffset := time.Duration(i/5) * 8 * time.Minute
			ts := now.Add(-dayOffset - intraOffset - 35*time.Minute)
			e := store.UsageEvent{
				Provider:           sp.provider,
				EventID:            "demo-" + sp.provider + "-" + string(rune('a'+(evNum%26))) + "-" + time.Unix(int64(evNum), 0).Format("05") + itoaSimple(evNum),
				TS:                 ts,
				ClientApp:          sp.client,
				HostID:             sp.host,
				SessionID:          sp.client + "-sess-" + itoaSimple(i%3+1),
				Project:            sp.project,
				Model:              sp.model,
				Effort:             sp.effort,
				InputTokens:        sp.inTok,
				CachedInputTokens:  sp.cacheTok,
				OutputTokens:       sp.outTok,
				ReasoningTokens:    sp.reasonTok,
				DurationMS:         sp.durMS,
				ToolCalls:          int64(3 + (i % 5)),
				Estimated5hPct:     sp.est5h,
				EstimatedWeeklyPct: sp.estW,
			}
			e.APIEquivUSD = math.Round(analytics.EventAPICost(cfg, e)*10000) / 10000
			if _, err := s.InsertUsageEvent(e); err != nil {
				return err
			}
		}
	}

	// Provider health & CLI versions
	lpCodex := now.Add(-18 * time.Minute)
	lpAgy := now.Add(-12 * time.Minute)
	lpOC := now.Add(-8 * time.Minute)
	vc := now.Add(-4 * time.Hour)
	for _, h := range []store.ProviderHealth{
		{
			Provider: "codex", AuthOK: true, LastPollAt: &lpCodex, LastSuccessAt: &lpCodex,
			InstalledCLIVersion: "0.42.0", LatestCLIVersion: "0.44.1", UpdateAvailable: true, LastVersionCheckAt: &vc,
		},
		{
			Provider: "antigravity", AuthOK: true, LastPollAt: &lpAgy, LastSuccessAt: &lpAgy,
			InstalledCLIVersion: "1.6.2", LatestCLIVersion: "1.6.2", UpdateAvailable: false, LastVersionCheckAt: &vc,
		},
		{
			Provider: "opencode", AuthOK: true, LastPollAt: &lpOC, LastSuccessAt: &lpOC,
			InstalledCLIVersion: "2.2.4", LatestCLIVersion: "2.2.4", UpdateAvailable: false, LastVersionCheckAt: &vc,
		},
	} {
		if err := s.UpsertProviderHealth(h); err != nil {
			return err
		}
	}

	// Seed a couple of alerts
	sentAt := now.Add(-3 * time.Hour)
	_, _, _ = s.InsertAlert(store.AlertRecord{
		DedupeKey: "demo-update-codex", TS: now.Add(-4 * time.Hour), Provider: "codex",
		Rule: "cli_update_available", Severity: "info",
		Title: "[Codex Plus] CLI update available (0.42.0 → 0.44.1)",
		Body:  "Consider updating the CLI binary inside the homelab container.", Status: "sent", SentAt: &sentAt,
	})
	_, _, _ = s.InsertAlert(store.AlertRecord{
		DedupeKey: "demo-underuse-codex", TS: now.Add(-3 * time.Hour), Provider: "codex",
		Rule: "weekly_48h_underuse", Severity: "warning",
		Title: "[Codex Plus] Unused weekly quota — 62% left",
		Body:  "Need ~3 full 5h resets (at 21.5%/5h) to bring weekly quota under 5%.", Status: "sent", SentAt: &sentAt,
	})

	// Seed structured activity logs (info, warn, error) for UI inspection & modal preview
	for _, lg := range []store.ActivityLog{
		{
			TS: now.Add(-18 * time.Minute), Level: "info", Provider: "codex", Source: "poller",
			Summary: "Polled 1 quota bucket(s) for codex",
			Details: "codex app-server account/rateLimits/read succeeded in 410ms (planType=plus, 5h=44.0%, weekly=38.0%).",
		},
		{
			TS: now.Add(-12 * time.Minute), Level: "info", Provider: "antigravity", Source: "poller",
			Summary: "Polled 2 quota bucket(s) for antigravity",
			Details: "agy usage --json returned gemini-flash-pro (5h=31.0%, weekly=52.0%) and claude-gpt (5h=12.0%, weekly=24.0%).",
		},
		{
			TS: now.Add(-25 * time.Minute), Level: "warn", Provider: "codex", Source: "poller",
			Summary: "External quota drift detected (+6.0% 5h)",
			Details: "Account usage jumped 6.0% above local tracked estimate while laptop agent was idle. Attributed to external_usage_events so local model weights remain unpolluted.",
		},
		{
			TS: now.Add(-2 * time.Hour), Level: "warn", Provider: "opencode", Source: "hermes",
			Summary: "Observed model deepseek-v3 using default pricing",
			Details: "No explicit list price entry found for opencode/deepseek-v3. Falling back to provider default ($0.50 in / $2.00 out per 1M). Customize in Settings for exact ROI.",
		},
		{
			TS: now.Add(-3 * time.Hour), Level: "error", Provider: "opencode", Source: "alerts",
			Summary: "Telegram delivery deferred (bot token unset)",
			Details: "Alert rule test_alert could not send because TELEGRAM_BOT_TOKEN is empty in environment. Queued safely until credentials are configured.",
		},
	} {
		_ = s.InsertActivityLog(lg)
	}

	// Seed account-wide historic coverage for Codex (separate from usage_events).
	_ = s.UpsertProviderAccountSummary(store.ProviderAccountSummary{
		Provider:          "codex",
		LifetimeTokens:    1_840_000_000,
		PeakDailyTokens:   92_000_000,
		LongestTurnSec:    5400,
		CurrentStreakDays: 4,
		LongestStreakDays: 21,
		UpdatedAt:         now,
	})
	_ = s.UpsertProviderDailyTotals("codex", []store.ProviderDailyTotal{
		{Date: now.AddDate(0, 0, -180).Format("2006-01-02"), Tokens: 8_500_000},
		{Date: now.AddDate(0, 0, -3).Format("2006-01-02"), Tokens: 24_000_000},
		{Date: now.AddDate(0, 0, -1).Format("2006-01-02"), Tokens: 19_000_000},
		{Date: now.Format("2006-01-02"), Tokens: 14_000_000},
	})

	// Seed sample subscription billing history (past + present forecast).
	_, _ = s.CreateSubscriptionPlan(store.SubscriptionPlan{
		Provider: "codex", PlanName: "Plus", MonthlyPriceUSD: 20, StartMonth: "2026-06", EndMonth: "2026-09", IsPresent: false, Note: "Historical tier",
	})
	_, _ = s.CreateSubscriptionPlan(store.SubscriptionPlan{
		Provider: "codex", PlanName: "Plus", MonthlyPriceUSD: 20, StartMonth: "2026-10", IsPresent: true, Note: "Active plan",
	})
	_, _ = s.CreateSubscriptionPlan(store.SubscriptionPlan{
		Provider: "antigravity", PlanName: "Google AI Pro", MonthlyPriceUSD: 20, StartMonth: "2026-05", IsPresent: true, Note: "Active plan",
	})
	_, _ = s.CreateSubscriptionPlan(store.SubscriptionPlan{
		Provider: "opencode", PlanName: "Go", MonthlyPriceUSD: 10, StartMonth: "2026-08", IsPresent: true, Note: "Active plan",
	})

	return nil
}

func itoaSimple(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
