package api

import (
	"encoding/json"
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

	// Learned window ratios (legacy summary + empirical cycle_boundary & intra_poll samples)
	_ = s.UpsertProviderWindowRatio(store.ProviderWindowRatio{
		Provider: "codex", BucketGroup: "codex", WeeklyPctPer5h: 21.5, SamplesSeen: 7, Confidence: 0.88, UpdatedAt: now,
	})
	_ = s.UpsertProviderWindowRatio(store.ProviderWindowRatio{
		Provider: "antigravity", BucketGroup: "gemini-flash-pro", WeeklyPctPer5h: 19.0, SamplesSeen: 5, Confidence: 0.63, UpdatedAt: now,
	})
	_ = s.UpsertProviderWindowRatio(store.ProviderWindowRatio{
		Provider: "opencode", BucketGroup: "opencode-go", WeeklyPctPer5h: 20.0, SamplesSeen: 4, Confidence: 0.50, UpdatedAt: now,
	})

	demoRatioSamples := []store.WindowRatioSample{
		{TS: now.AddDate(0, 0, -9), Provider: "codex", BucketGroup: "codex", PairType: analytics.RatioPair5hToWeekly, DeltaNum: 19, DeltaDen: 100, RatioPer100: 19.0, StepPrecision: 1.0, Source: "cycle_boundary"},
		{TS: now.AddDate(0, 0, -6), Provider: "codex", BucketGroup: "codex", PairType: analytics.RatioPair5hToWeekly, DeltaNum: 22, DeltaDen: 100, RatioPer100: 22.0, StepPrecision: 1.0, Source: "cycle_boundary"},
		{TS: now.AddDate(0, 0, -3), Provider: "codex", BucketGroup: "codex", PairType: analytics.RatioPair5hToWeekly, DeltaNum: 24, DeltaDen: 100, RatioPer100: 24.0, StepPrecision: 1.0, Source: "cycle_boundary"},
		{TS: now.AddDate(0, 0, -1), Provider: "codex", BucketGroup: "codex", PairType: analytics.RatioPair5hToWeekly, DeltaNum: 11, DeltaDen: 50, RatioPer100: 22.0, StepPrecision: 1.0, Source: "intra_poll"},
		{TS: now.AddDate(0, 0, -7), Provider: "antigravity", BucketGroup: "gemini-flash-pro", PairType: analytics.RatioPair5hToWeekly, DeltaNum: 17, DeltaDen: 100, RatioPer100: 17.0, StepPrecision: 1.0, Source: "cycle_boundary"},
		{TS: now.AddDate(0, 0, -2), Provider: "antigravity", BucketGroup: "gemini-flash-pro", PairType: analytics.RatioPair5hToWeekly, DeltaNum: 21, DeltaDen: 100, RatioPer100: 21.0, StepPrecision: 1.0, Source: "cycle_boundary"},
		{TS: now.AddDate(0, 0, -5), Provider: "opencode", BucketGroup: "opencode-go", PairType: analytics.RatioPair5hToWeekly, DeltaNum: 19, DeltaDen: 95, RatioPer100: 20.0, StepPrecision: 1.0, Source: "cycle_boundary"},
		{TS: now.AddDate(0, 0, -4), Provider: "opencode", BucketGroup: "opencode-go", PairType: analytics.RatioPairWeeklyToMonthly, DeltaNum: 48, DeltaDen: 96, RatioPer100: 50.0, StepPrecision: 1.0, Source: "cycle_boundary"},
		{TS: now.AddDate(0, 0, -2), Provider: "opencode", BucketGroup: "opencode-go", PairType: analytics.RatioPair5hToMonthly, DeltaNum: 10, DeltaDen: 100, RatioPer100: 10.0, StepPrecision: 1.0, Source: "cycle_boundary"},
	}
	for _, rs := range demoRatioSamples {
		_ = s.InsertWindowRatioSample(rs)
	}

	// 14-day historical snapshots (supports both 7d trajectory and previous-week ghost overlay in demo/Lighthouse mode).
	for d := 13; d >= 1; d-- {
		ts := now.AddDate(0, 0, -d)
		weekDayIdx := (13 - d) % 7
		_, _ = s.InsertQuotaSnapshot(store.QuotaSnapshot{
			TS: ts, Provider: "codex", BucketGroup: "codex", PlanType: "plus", Source: "official_poll",
			Has5hWindow: true, Used5hPct: float64(18 + (d%5)*11), Window5hMins: 300,
			HasWeeklyWindow: true, UsedWeeklyPct: float64(8 + weekDayIdx*10), WindowWeeklyMins: 10080,
		})
		_, _ = s.InsertQuotaSnapshot(store.QuotaSnapshot{
			TS: ts, Provider: "antigravity", BucketGroup: "gemini-flash-pro", PlanType: "pro", Source: "official_poll",
			Has5hWindow: true, Used5hPct: float64(14 + (d%4)*12), Window5hMins: 300,
			HasWeeklyWindow: true, UsedWeeklyPct: float64(12 + weekDayIdx*11), WindowWeeklyMins: 10080,
		})
		_, _ = s.InsertQuotaSnapshot(store.QuotaSnapshot{
			TS: ts, Provider: "opencode", BucketGroup: "opencode-go", PlanType: "go", Source: "official_poll",
			Has5hWindow: true, Used5hPct: float64(10 + (d%4)*9), Window5hMins: 300,
			HasWeeklyWindow: true, UsedWeeklyPct: float64(6 + weekDayIdx*9), WindowWeeklyMins: 10080,
			HasMonthlyWindow: true, UsedMonthlyPct: float64(20 + (13-d)*3),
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
			InstalledCLIVersion: "0.42.0", LatestCLIVersion: "0.44.1", UpdateAvailable: true, LastVersionCheckAt: &vc, CheckedHostID: "homelab",
		},
		{
			Provider: "antigravity", AuthOK: true, LastPollAt: &lpAgy, LastSuccessAt: &lpAgy,
			InstalledCLIVersion: "1.6.2", LatestCLIVersion: "1.6.2", UpdateAvailable: false, LastVersionCheckAt: &vc, CheckedHostID: "homelab",
		},
		{
			Provider: "opencode", AuthOK: true, LastPollAt: &lpOC, LastSuccessAt: &lpOC,
			InstalledCLIVersion: "2.2.4", LatestCLIVersion: "2.2.4", UpdateAvailable: false, LastVersionCheckAt: &vc, CheckedHostID: "homelab",
		},
	} {
		if err := s.UpsertProviderHealth(h); err != nil {
			return err
		}
	}

	// Per-machine CLI versions (hub container bind-mount + remote laptop agent)
	for _, hv := range []store.HostCLIVersion{
		{
			Provider: "codex", HostID: "homelab", HostRole: "hub", CLIBinary: "codex",
			BinaryPath: "/usr/local/bin/codex", ResolvedPath: "/home/user/.local/share/mise/installs/codex/0.42.0/bin/codex",
			Environment: "docker-bind-mount", InstallSource: "host bind-mount (mise)", RawOutput: "codex-cli 0.42.0",
			InstalledVersion: "0.42.0", UpdateHint: "update bind-mounted codex on host & recreate hub", ReportedAt: vc,
		},
		{
			Provider: "codex", HostID: "laptop", HostRole: "agent", CLIBinary: "codex",
			BinaryPath: "/home/user/.local/share/mise/shims/codex", ResolvedPath: "/home/user/.local/share/mise/installs/codex/0.43.1/bin/codex",
			Environment: "host-mise", InstallSource: "mise", RawOutput: "codex-cli 0.43.1",
			InstalledVersion: "0.43.1", UpdateHint: "mise upgrade codex", ReportedAt: vc,
		},
		{
			Provider: "antigravity", HostID: "homelab", HostRole: "hub", CLIBinary: "agy",
			BinaryPath: "/usr/local/bin/agy", ResolvedPath: "/home/user/.local/share/mise/installs/agy/1.6.2/antigravity",
			Environment: "docker-bind-mount", InstallSource: "host bind-mount (mise)", RawOutput: "agy 1.6.2",
			InstalledVersion: "1.6.2", UpdateHint: "update bind-mounted agy on host & recreate hub", ReportedAt: vc,
		},
		{
			Provider: "antigravity", HostID: "laptop", HostRole: "agent", CLIBinary: "agy",
			BinaryPath: "/home/user/.local/share/mise/shims/agy", ResolvedPath: "/home/user/.local/share/mise/installs/agy/1.6.2/antigravity",
			Environment: "host-mise", InstallSource: "mise", RawOutput: "agy 1.6.2",
			InstalledVersion: "1.6.2", UpdateHint: "mise upgrade agy", ReportedAt: vc,
		},
		{
			Provider: "opencode", HostID: "homelab", HostRole: "hub", CLIBinary: "opencode",
			BinaryPath: "/usr/local/bin/opencode", ResolvedPath: "/usr/local/lib/node_modules/opencode-ai/bin/opencode",
			Environment: "docker-image", InstallSource: "container image", RawOutput: "opencode 2.2.4",
			InstalledVersion: "2.2.4", UpdateHint: "rebuild hub container or run: npm i -g opencode-ai@latest", ReportedAt: vc,
		},
	} {
		_ = s.UpsertHostCLIVersion(hv)
	}

	// Archived multi-week & multi-month historical cycles for demo preview
	for w := 1; w <= 5; w++ {
		wEnd := nextMon.AddDate(0, 0, -7*w)
		wStart := wEnd.AddDate(0, 0, -7)
		wKey := wEnd.Format("2006-01-02")
		_ = s.UpsertQuotaPeriodRecord(store.QuotaPeriodRecord{
			Provider: "codex", BucketGroup: "codex", PeriodType: "weekly", PeriodKey: wKey,
			StartAt: wStart, EndAt: wEnd, PeakUsedPct: float64(72 + (w%3)*12), SnapshotCount: 48, FiveHourCyclesActive: 4, FinalizedAt: wEnd,
		})
		_ = s.UpsertQuotaPeriodRecord(store.QuotaPeriodRecord{
			Provider: "antigravity", BucketGroup: "gemini-flash-pro", PeriodType: "weekly", PeriodKey: wKey,
			StartAt: wStart, EndAt: wEnd, PeakUsedPct: float64(64 + (w%4)*10), SnapshotCount: 42, FiveHourCyclesActive: 3, FinalizedAt: wEnd,
		})
		_ = s.UpsertQuotaPeriodRecord(store.QuotaPeriodRecord{
			Provider: "antigravity", BucketGroup: "claude-gpt", PeriodType: "weekly", PeriodKey: wKey,
			StartAt: wStart, EndAt: wEnd, PeakUsedPct: float64(28 + (w%3)*14), SnapshotCount: 42, FiveHourCyclesActive: 2, FinalizedAt: wEnd,
		})
		_ = s.UpsertQuotaPeriodRecord(store.QuotaPeriodRecord{
			Provider: "opencode", BucketGroup: "opencode-go", PeriodType: "weekly", PeriodKey: wKey,
			StartAt: wStart, EndAt: wEnd, PeakUsedPct: float64(55 + (w%3)*18), SnapshotCount: 36, FiveHourCyclesActive: 3, FinalizedAt: wEnd,
		})
	}
	for m := 1; m <= 3; m++ {
		mEnd := nextMonth.AddDate(0, -m, 0)
		mStart := mEnd.AddDate(0, -1, 0)
		mKey := mStart.Format("2006-01")
		_ = s.UpsertQuotaPeriodRecord(store.QuotaPeriodRecord{
			Provider: "opencode", BucketGroup: "opencode-go", PeriodType: "monthly", PeriodKey: mKey,
			StartAt: mStart, EndAt: mEnd, PeakUsedPct: float64(74 + (m%3)*11), SnapshotCount: 140, FiveHourCyclesActive: 11, FinalizedAt: mEnd,
		})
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

	// Seed representative special largest-window resets (consumed credit, goodwill, and >=1h early fallback).
	prevResetCred := now.Add(3 * 24 * time.Hour)
	newResetCred := now.Add(5 * 24 * time.Hour)
	_, _, _ = s.InsertSpecialReset(store.SpecialResetEvent{
		TS: now.Add(-4 * 24 * time.Hour), Provider: "codex", BucketGroup: "codex", WindowType: "weekly",
		ResetKind: analytics.SpecialResetUserCredit, Confidence: "confirmed",
		PrevUsedPct: 90.0, NewUsedPct: 3.0, FreedPct: 87.0,
		PrevResetAt: &prevResetCred, NewResetAt: &newResetCred, EarlyByHours: 124.0,
		PrevCreditsCount: 1, NewCreditsCount: 0, CreditSummary: "Full reset (Weekly + 5 hr)",
		Reason: "Reset credit consumed (credits 1 → 0) while weekly reset was 124.0h away (90.0% → 3.0%)",
	})
	prevResetGW := now.Add(48 * time.Hour)
	newResetGW := now.Add(6 * 24 * time.Hour)
	_, _, _ = s.InsertSpecialReset(store.SpecialResetEvent{
		TS: now.Add(-36 * time.Hour), Provider: "codex", BucketGroup: "codex", WindowType: "weekly",
		ResetKind: analytics.SpecialResetGoodwill, Confidence: "confirmed",
		PrevUsedPct: 80.0, NewUsedPct: 1.0, FreedPct: 79.0,
		PrevResetAt: &prevResetGW, NewResetAt: &newResetGW, EarlyByHours: 58.5,
		Reason: "Provider goodwill reset on weekly window (80.0% → 1.0%, schedule shifted forward 58.5h early)",
	})
	prevResetEarly := now.Add(56 * time.Hour)
	_, _, _ = s.InsertSpecialReset(store.SpecialResetEvent{
		TS: now.Add(-18 * time.Hour), Provider: "antigravity", BucketGroup: "gemini-flash-pro", WindowType: "weekly",
		ResetKind: analytics.SpecialResetEarlyUnscheduled, Confidence: "inferred",
		PrevUsedPct: 34.0, NewUsedPct: 12.0, FreedPct: 22.0,
		PrevResetAt: &prevResetEarly, NewResetAt: &prevResetEarly, EarlyByHours: 42.0,
		Reason: "Reset happened while known weekly reset was still 42.0h away (≥1h early; fallback)",
	})

	// Seed precomputed Polars + NumPy probabilistic forecasts & 7x24 burn profile for --demo-seed.
	seedDemoProbabilisticAnalytics(s, cfg, now)

	return nil
}

func seedDemoProbabilisticAnalytics(s *store.Store, cfg *config.Config, now time.Time) {
	weekdays := []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	buildProfile := func(prov string, peakShift int) map[string]any {
		intMat := make([][]float64, 7)
		probMat := make([][]float64, 7)
		shareMat := make([][]float64, 7)
		wdTotals := make([]float64, 7)
		total := 0.0
		for wd := 0; wd < 7; wd++ {
			intMat[wd] = make([]float64, 24)
			probMat[wd] = make([]float64, 24)
			shareMat[wd] = make([]float64, 24)
			wdMul := 1.15
			if wd >= 5 {
				wdMul = 0.65
			}
			for hr := 0; hr < 24; hr++ {
				v := 0.04
				p := 0.03
				if hr >= 9 && hr <= 23 {
					dist := math.Abs(float64(hr - (14 + peakShift)))
					v = wdMul * math.Max(0.25, 2.6-0.28*dist)
					p = math.Min(0.92, 0.25+v*0.24)
				}
				intMat[wd][hr] = v
				probMat[wd][hr] = math.Round(p*1000) / 1000
				total += v
			}
		}
		for wd := 0; wd < 7; wd++ {
			for hr := 0; hr < 24; hr++ {
				norm := intMat[wd][hr] * (168.0 / total)
				intMat[wd][hr] = math.Round(norm*1000) / 1000
				shareMat[wd][hr] = math.Round((norm/168.0*100.0)*1000) / 1000
				wdTotals[wd] += norm
			}
		}
		wdShares := make([]float64, 7)
		for wd := 0; wd < 7; wd++ {
			wdShares[wd] = math.Round((wdTotals[wd]/168.0*100.0)*10) / 10
		}
		return map[string]any{
			"provider":              prov,
			"timezone":              cfg.Timezone,
			"sample_days":           28,
			"total_events":          1240,
			"active_hours_observed": 210,
			"weekdays":              weekdays,
			"intensity_matrix":      intMat,
			"active_prob_matrix":    probMat,
			"hourly_share_matrix":   shareMat,
			"weekday_shares_pct":    wdShares,
			"peak_hours":            []int{13 + peakShift, 14 + peakShift, 15 + peakShift, 11 + peakShift},
			"quiet_hours":           []int{0, 1, 2, 3, 4, 5, 6, 7},
		}
	}

	makePoints := func(cur, p10End, p25End, p50End, p75End, p90End float64, dur time.Duration) []map[string]any {
		const steps = 12
		pts := make([]map[string]any, 0, steps+1)
		for i := 0; i <= steps; i++ {
			f := float64(i) / float64(steps)
			ts := now.Add(time.Duration(float64(dur) * f)).UTC().Format(time.RFC3339)
			lerp := func(end float64) float64 {
				return math.Round(math.Min(100, cur+(end-cur)*f)*10) / 10
			}
			pts = append(pts, map[string]any{
				"ts":  ts,
				"p10": lerp(p10End),
				"p25": lerp(p25End),
				"p50": lerp(p50End),
				"p75": lerp(p75End),
				"p90": lerp(p90End),
			})
		}
		return pts
	}

	p90Hit := now.Add(34 * time.Hour).UTC().Format(time.RFC3339)
	p50Hit := now.Add(52 * time.Hour).UTC().Format(time.RFC3339)

	payload := map[string]any{
		"schema_version":     1,
		"engine":             "polars+numpy+scipy",
		"computed_at":        now.UTC().Format(time.RFC3339),
		"compute_ms":         142.4,
		"timezone":           cfg.Timezone,
		"lookback_days":      90,
		"simulations":        2000,
		"events_analyzed":    3720,
		"snapshots_analyzed": 192,
		"burn_profiles": map[string]any{
			"all":         buildProfile("all", 0),
			"codex":       buildProfile("codex", 0),
			"antigravity": buildProfile("antigravity", 1),
			"opencode":    buildProfile("opencode", -1),
		},
		"forecasts": []map[string]any{
			{
				"provider": "codex", "display_name": "Codex Plus", "bucket_group": "codex", "window": "weekly",
				"current_pct": 38.0, "snapshot_at": now.UTC().Format(time.RFC3339),
				"reset_at": now.Add(64 * time.Hour).UTC().Format(time.RFC3339), "hours_remaining": 64.0,
				"hit_100_probability": 42.5, "p10_end_pct": 68.2, "p25_end_pct": 79.4, "p50_end_pct": 91.8, "p75_end_pct": 100.0, "p90_end_pct": 100.0,
				"expected_unused_pct": 11.4, "p90_hit_at": p90Hit, "p90_hit_hours": 34.0, "p50_hit_at": nil, "p50_hit_hours": nil, "p10_hit_at": nil, "p10_hit_hours": nil,
				"risk_level":               "moderate_risk",
				"five_h_blocks_to_deplete": map[string]float64{"low": 2.4, "mid": 2.9, "high": 3.5},
				"points":                   makePoints(38.0, 68.2, 79.4, 91.8, 100.0, 100.0, 64*time.Hour),
				"diagnostics":              map[string]any{"simulations": 2000, "calibrated_rate_per_intensity_hr": 0.84, "regime_sigma": 0.31, "snapshot_deltas_used": 44, "event_days_used": 28, "remaining_intensity_hours": 63.2},
			},
			{
				"provider": "antigravity", "display_name": "Google AI Pro", "bucket_group": "gemini-flash-pro", "window": "weekly",
				"current_pct": 52.0, "snapshot_at": now.UTC().Format(time.RFC3339),
				"reset_at": now.Add(96 * time.Hour).UTC().Format(time.RFC3339), "hours_remaining": 96.0,
				"hit_100_probability": 71.0, "p10_end_pct": 81.5, "p25_end_pct": 94.0, "p50_end_pct": 100.0, "p75_end_pct": 100.0, "p90_end_pct": 100.0,
				"expected_unused_pct": 4.2, "p90_hit_at": p90Hit, "p90_hit_hours": 34.0, "p50_hit_at": p50Hit, "p50_hit_hours": 52.0, "p10_hit_at": nil, "p10_hit_hours": nil,
				"risk_level":               "high_risk",
				"five_h_blocks_to_deplete": map[string]float64{"low": 2.2, "mid": 2.6, "high": 3.1},
				"points":                   makePoints(52.0, 81.5, 94.0, 100.0, 100.0, 100.0, 96*time.Hour),
				"diagnostics":              map[string]any{"simulations": 2000, "calibrated_rate_per_intensity_hr": 0.62, "regime_sigma": 0.28, "snapshot_deltas_used": 48, "event_days_used": 28, "remaining_intensity_hours": 92.4},
			},
			{
				"provider": "opencode", "display_name": "OpenCode Go", "bucket_group": "opencode-go", "window": "weekly",
				"current_pct": 29.0, "snapshot_at": now.UTC().Format(time.RFC3339),
				"reset_at": now.Add(88 * time.Hour).UTC().Format(time.RFC3339), "hours_remaining": 88.0,
				"hit_100_probability": 8.5, "p10_end_pct": 44.0, "p25_end_pct": 52.5, "p50_end_pct": 63.0, "p75_end_pct": 76.0, "p90_end_pct": 89.5,
				"expected_unused_pct": 35.8, "p90_hit_at": nil, "p90_hit_hours": nil, "p50_hit_at": nil, "p50_hit_hours": nil, "p10_hit_at": nil, "p10_hit_hours": nil,
				"risk_level":               "underuse_likely",
				"five_h_blocks_to_deplete": map[string]float64{"low": 3.0, "mid": 3.5, "high": 4.2},
				"points":                   makePoints(29.0, 44.0, 52.5, 63.0, 76.0, 89.5, 88*time.Hour),
				"diagnostics":              map[string]any{"simulations": 2000, "calibrated_rate_per_intensity_hr": 0.39, "regime_sigma": 0.34, "snapshot_deltas_used": 40, "event_days_used": 28, "remaining_intensity_hours": 85.0},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_ = s.UpsertDerivedInsight(store.DerivedInsight{
		Key:           probabilisticInsightKey,
		SchemaVersion: 1,
		ComputedAt:    now,
		Engine:        "polars+numpy+scipy",
		PayloadJSON:   string(raw),
	})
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
