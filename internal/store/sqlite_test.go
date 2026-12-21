package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreIdempotentUsageAndSnapshots(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	ev := UsageEvent{
		Provider:     "codex",
		EventID:      "evt-1",
		TS:           now,
		ClientApp:    "codex-cli",
		HostID:       "devbox",
		SessionID:    "sess-1",
		Project:      "demo",
		Model:        "gpt-6.2-sol",
		Effort:       "high",
		InputTokens:  12000,
		OutputTokens: 2500,
		DurationMS:   45000,
	}

	inserted, err := s.InsertUsageEvent(ev)
	if err != nil || !inserted {
		t.Fatalf("first insert failed: inserted=%v err=%v", inserted, err)
	}
	inserted, err = s.InsertUsageEvent(ev)
	if err != nil || inserted {
		t.Fatalf("duplicate insert should be ignored: inserted=%v err=%v", inserted, err)
	}

	events, err := s.ListUsageEventsSince("codex", now.Add(-time.Hour))
	if err != nil || len(events) != 1 {
		t.Fatalf("expected 1 event, got %d err=%v", len(events), err)
	}

	reset5h := now.Add(3 * time.Hour)
	if _, err := s.InsertQuotaSnapshot(QuotaSnapshot{
		TS:           now,
		Provider:     "codex",
		BucketGroup:  "codex",
		PlanType:     "plus",
		Source:       "official_poll",
		Has5hWindow:  true,
		Used5hPct:    32.5,
		Reset5hAt:    &reset5h,
		Window5hMins: 300,
	}); err != nil {
		t.Fatal(err)
	}
	latest, err := s.LatestQuotaSnapshot("codex", "codex")
	if err != nil || latest == nil || latest.Used5hPct != 32.5 {
		t.Fatalf("unexpected latest snapshot: %+v err=%v", latest, err)
	}

	// Alert dedupe
	ok, id, err := s.InsertAlert(AlertRecord{
		DedupeKey: "codex:warn_5h:123",
		TS:        now,
		Provider:  "codex",
		Rule:      "threshold_5h_warn",
		Severity:  "warning",
		Title:     "Warn",
		Body:      "Body",
		Status:    "queued_quiet",
	})
	if err != nil || !ok || id == 0 {
		t.Fatalf("insert alert failed: ok=%v id=%d err=%v", ok, id, err)
	}
	ok2, _, err := s.InsertAlert(AlertRecord{DedupeKey: "codex:warn_5h:123", TS: now, Status: "sent"})
	if err != nil || ok2 {
		t.Fatalf("duplicate alert should be ignored: ok=%v err=%v", ok2, err)
	}
	queued, err := s.ListQueuedQuietAlerts()
	if err != nil || len(queued) != 1 {
		t.Fatalf("expected 1 queued alert, got %d err=%v", len(queued), err)
	}

	// Settings roundtrip
	type sample struct{ Name string }
	if err := s.SaveSettingJSON("k1", sample{Name: "ok"}); err != nil {
		t.Fatal(err)
	}
	var got sample
	found, err := s.LoadSettingJSON("k1", &got)
	if err != nil || !found || got.Name != "ok" {
		t.Fatalf("setting roundtrip failed: found=%v got=%+v err=%v", found, got, err)
	}

	// Activity logs: insert, filter, count, and prune to 500
	if err := s.InsertActivityLog(ActivityLog{TS: now, Level: "info", Provider: "codex", Source: "poller", Summary: "poll ok", Details: "200 OK"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertActivityLog(ActivityLog{TS: now.Add(time.Second), Level: "warn", Provider: "antigravity", Source: "poller", Summary: "drift", Details: "schema check"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertActivityLog(ActivityLog{TS: now.Add(2 * time.Second), Level: "error", Provider: "codex", Source: "poller", Summary: "auth expired", Details: "401"}); err != nil {
		t.Fatal(err)
	}
	errsOnly, err := s.ListActivityLogs(10, "error", "codex")
	if err != nil || len(errsOnly) != 1 || errsOnly[0].Summary != "auth expired" {
		t.Fatalf("expected 1 codex error log, got %+v err=%v", errsOnly, err)
	}
	total, errCnt, warnCnt, err := s.CountActivityLogsSince(now.Add(-time.Minute))
	if err != nil || total != 3 || errCnt != 1 || warnCnt != 1 {
		t.Fatalf("unexpected log counts: total=%d errs=%d warns=%d err=%v", total, errCnt, warnCnt, err)
	}

	// Pruning cap at 500 rows
	for i := 0; i < 505; i++ {
		if err := s.InsertActivityLog(ActivityLog{TS: now.Add(time.Duration(i+10) * time.Second), Level: "info", Provider: "system", Source: "test", Summary: "msg"}); err != nil {
			t.Fatal(err)
		}
	}
	allLogs, err := s.ListActivityLogs(500, "", "")
	if err != nil || len(allLogs) != 500 {
		t.Fatalf("expected activity_logs pruned to 500, got %d err=%v", len(allLogs), err)
	}

	// Connected clients
	clients, err := s.ListConnectedClients(now.Add(-24*time.Hour), 2*time.Hour, now.Add(30*time.Minute))
	if err != nil || len(clients) != 1 || !clients[0].Active || clients[0].ClientApp != "codex-cli" || clients[0].Events24h != 1 {
		t.Fatalf("unexpected connected clients: %+v err=%v", clients, err)
	}

	// Account-wide summary, daily totals, and local token sum
	if err := s.UpsertProviderAccountSummary(ProviderAccountSummary{
		Provider:          "codex",
		LifetimeTokens:    9_700_000_000,
		PeakDailyTokens:   260_000_000,
		LongestTurnSec:    30000,
		CurrentStreakDays: 4,
		LongestStreakDays: 43,
		UpdatedAt:         now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertProviderDailyTotals("codex", []ProviderDailyTotal{
		{Date: "2025-12-21", Tokens: 11_000_000},
		{Date: "2026-12-19", Tokens: 20_000_000},
		{Date: "2026-12-20", Tokens: 0},
	}); err != nil {
		t.Fatal(err)
	}
	summaries, err := s.ListProviderAccountSummaries()
	if err != nil || len(summaries) != 1 {
		t.Fatalf("expected 1 summary, got %+v err=%v", summaries, err)
	}
	if summaries[0].EarliestDate != "2025-12-21" || summaries[0].LatestDate != "2026-12-19" || summaries[0].ActiveDays != 2 {
		t.Fatalf("unexpected summary date bounds: %+v", summaries[0])
	}
	daily, err := s.ListProviderDailyTotals("codex", "2026-12-01")
	if err != nil || len(daily) != 2 || daily[0].Tokens != 20_000_000 {
		t.Fatalf("unexpected daily totals: %+v err=%v", daily, err)
	}
	localTok, err := s.SumLocalTokensSince("codex", now.Add(-time.Hour))
	if err != nil || localTok != 14500 {
		t.Fatalf("expected 14500 local tokens, got %d err=%v", localTok, err)
	}

	// Subscription plans CRUD
	created, err := s.CreateSubscriptionPlan(SubscriptionPlan{
		Provider: "codex", PlanName: "Plus", MonthlyPriceUSD: 20, StartMonth: "2026-06", IsPresent: true, Note: "main",
	})
	if err != nil || created.ID == 0 {
		t.Fatalf("create subscription plan failed: %+v err=%v", created, err)
	}
	created.MonthlyPriceUSD = 100
	created.PlanName = "Pro"
	if err := s.UpdateSubscriptionPlan(created); err != nil {
		t.Fatal(err)
	}
	plans, err := s.ListSubscriptionPlans()
	if err != nil || len(plans) != 1 || plans[0].PlanName != "Pro" || plans[0].MonthlyPriceUSD != 100 {
		t.Fatalf("unexpected plans: %+v err=%v", plans, err)
	}
	if err := s.DeleteSubscriptionPlan(created.ID); err != nil {
		t.Fatal(err)
	}
	plansAfter, _ := s.ListSubscriptionPlans()
	if len(plansAfter) != 0 {
		t.Fatalf("expected 0 plans after delete, got %d", len(plansAfter))
	}

	// Daily token series and quota snapshots since
	pts, err := s.ListDailyTokenSeriesSince(now.Add(-24 * time.Hour))
	if err != nil || len(pts) != 1 || pts[0].Total != 14500 {
		t.Fatalf("unexpected daily token points: %+v err=%v", pts, err)
	}
	snapsSince, err := s.ListQuotaSnapshotsSince(now.Add(-24 * time.Hour))
	if err != nil || len(snapsSince) != 1 {
		t.Fatalf("unexpected snapshots since: %+v err=%v", snapsSince, err)
	}

	// Authoritative snapshot filtering & HasOfficialQuotaSnapshot
	hasOff, err := s.HasOfficialQuotaSnapshot("codex")
	if err != nil || !hasOff {
		t.Fatalf("expected HasOfficialQuotaSnapshot(codex)=true, got %v err=%v", hasOff, err)
	}
	hasOffOC, err := s.HasOfficialQuotaSnapshot("opencode")
	if err != nil || hasOffOC {
		t.Fatalf("expected HasOfficialQuotaSnapshot(opencode)=false, got %v err=%v", hasOffOC, err)
	}
	filtered := FilterAuthoritativeSnapshots([]QuotaSnapshot{
		{Provider: "codex", BucketGroup: "base_model_inference", Source: "local_jsonl"},
		{Provider: "codex", BucketGroup: "codex", Source: "official_poll"},
		{Provider: "opencode", BucketGroup: "opencode-go", Source: "local_jsonl"},
	})
	if len(filtered) != 2 || filtered[0].BucketGroup != "codex" || filtered[1].Provider != "opencode" {
		t.Fatalf("unexpected FilterAuthoritativeSnapshots result: %+v", filtered)
	}

	// Recent activity, cadence, earliest, total sessions, all-time totals
	rec, err := s.RecentProviderActivity(now.Add(-5 * time.Minute))
	if err != nil || rec["codex"].EventsCount != 1 || rec["codex"].TokensCount != 14500 || rec["codex"].ActiveModel != "gpt-6.2-sol" {
		t.Fatalf("unexpected recent activity: %+v err=%v", rec, err)
	}
	hourly, weekday, err := s.ListHourlyAndWeekdayCadence(now.Add(-24*time.Hour), time.UTC)
	if err != nil || len(hourly) != 24 || len(weekday) != 7 || hourly[12].Tokens != 14500 || weekday[int(now.Weekday())].ActiveDays != 1 {
		t.Fatalf("unexpected cadence: h[12]=%+v w=%+v err=%v", hourly[12], weekday[int(now.Weekday())], err)
	}
	earliest, err := s.EarliestEventByProvider()
	if err != nil || earliest["codex"].Unix() != now.Unix() {
		t.Fatalf("unexpected earliest map: %+v err=%v", earliest, err)
	}
	sessCnt, err := s.TotalSessionsCount()
	if err != nil || sessCnt != 1 {
		t.Fatalf("expected 1 total session, got %d err=%v", sessCnt, err)
	}
	allTotals, err := s.TotalEventsAndTokensByProvider()
	if err != nil || allTotals["codex"].TotalTokens != 14500 || allTotals["codex"].TotalEvents != 1 {
		t.Fatalf("unexpected all-time totals: %+v err=%v", allTotals, err)
	}

	// Streak helper & local historic stats
	cur, best := ComputeDateStreaks([]string{"2026-12-10", "2026-12-11", "2026-12-12", "2026-12-18", "2026-12-19"}, "2026-12-20")
	if cur != 2 || best != 3 {
		t.Fatalf("expected streak cur=2 best=3, got cur=%d best=%d", cur, best)
	}
	curBroken, bestBroken := ComputeDateStreaks([]string{"2026-12-10", "2026-12-11"}, "2026-12-20")
	if curBroken != 0 || bestBroken != 2 {
		t.Fatalf("expected broken streak cur=0 best=2, got cur=%d best=%d", curBroken, bestBroken)
	}
	localHist, err := s.ListLocalHistoricStats(now)
	if err != nil || localHist["codex"].LifetimeTokens != 14500 || localHist["codex"].SessionsCount != 1 || localHist["codex"].ActiveDays != 1 || len(localHist["codex"].Clients) != 1 {
		t.Fatalf("unexpected local historic stats: %+v err=%v", localHist["codex"], err)
	}

	// Alert bucket_group, hold_until, pending listing, and LastAlertTime (including legacy empty bucket_group).
	hold := now.Add(30 * time.Minute)
	okP, idP, err := s.InsertAlert(AlertRecord{
		DedupeKey:   "antigravity:gemini-models:reset_5h:1",
		TS:          now,
		Provider:    "antigravity",
		BucketGroup: "gemini-models",
		Rule:        "reset_5h",
		Severity:    "info",
		Title:       "5h reset",
		Body:        "ready",
		Status:      "pending_reset_group",
		HoldUntil:   &hold,
	})
	if err != nil || !okP || idP == 0 {
		t.Fatalf("insert pending alert failed: ok=%v id=%d err=%v", okP, idP, err)
	}
	pending, err := s.ListPendingAlerts("pending_reset_group", "pending_batch")
	if err != nil || len(pending) != 1 || pending[0].BucketGroup != "gemini-models" || pending[0].HoldUntil == nil || pending[0].HoldUntil.Unix() != hold.Unix() {
		t.Fatalf("unexpected pending alerts: %+v err=%v", pending, err)
	}
	newHold := now.Add(45 * time.Minute)
	if err := s.UpdateAlertHoldUntil(idP, &newHold); err != nil {
		t.Fatal(err)
	}
	pending2, err := s.ListPendingAlerts("pending_reset_group")
	if err != nil || len(pending2) != 1 || pending2[0].HoldUntil == nil || pending2[0].HoldUntil.Unix() != newHold.Unix() {
		t.Fatalf("expected updated hold_until=%v, got %+v err=%v", newHold, pending2, err)
	}
	lastT, err := s.LastAlertTime("antigravity", "gemini-models", "reset_5h")
	if err != nil || lastT == nil || lastT.Unix() != now.Unix() {
		t.Fatalf("expected LastAlertTime=%v, got %v err=%v", now, lastT, err)
	}
	// Legacy empty bucket_group row ("codex:warn_5h:123") matches a bucket-scoped query.
	lastLegacy, err := s.LastAlertTime("codex", "codex", "threshold_5h_warn")
	if err != nil || lastLegacy == nil || lastLegacy.Unix() != now.Unix() {
		t.Fatalf("expected legacy LastAlertTime=%v, got %v err=%v", now, lastLegacy, err)
	}
}

func TestActivityLogAcknowledgeAndClear(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	if err := s.InsertActivityLog(ActivityLog{TS: now, Level: "info", Provider: "codex", Source: "poller", Summary: "poll ok"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertActivityLog(ActivityLog{TS: now.Add(time.Second), Level: "warn", Provider: "codex", Source: "poller", Summary: "codex warn"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertActivityLog(ActivityLog{TS: now.Add(2 * time.Second), Level: "error", Provider: "opencode", Source: "alerts", Summary: "opencode err"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertActivityLog(ActivityLog{TS: now.Add(3 * time.Second), Level: "warn", Provider: "opencode", Source: "hermes", Summary: "opencode warn"}); err != nil {
		t.Fatal(err)
	}

	issues, err := s.ListActivityLogsFiltered(20, "issues", "", "unacknowledged")
	if err != nil || len(issues) != 3 {
		t.Fatalf("expected 3 unacknowledged issues, got %d err=%v", len(issues), err)
	}
	opencodeErr := issues[1]
	if opencodeErr.Level != "error" || opencodeErr.Provider != "opencode" {
		t.Fatalf("expected opencode error at index 1, got %+v", opencodeErr)
	}

	// Single acknowledge is idempotent and preserves first timestamp.
	ack1 := now.Add(10 * time.Minute)
	ack2 := now.Add(20 * time.Minute)
	if err := s.AcknowledgeActivityLog(opencodeErr.ID, ack1); err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeActivityLog(opencodeErr.ID, ack2); err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeActivityLog(99999, ack1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for unknown id, got %v", err)
	}

	acked, err := s.ListActivityLogsFiltered(20, "issues", "", "acknowledged")
	if err != nil || len(acked) != 1 || acked[0].ID != opencodeErr.ID || acked[0].AcknowledgedAt == nil || acked[0].AcknowledgedAt.Unix() != ack1.Unix() {
		t.Fatalf("unexpected acknowledged list: %+v err=%v", acked, err)
	}

	// Counts exclude acknowledged errors/warnings.
	total, errs, warns, err := s.CountActivityLogsSince(now.Add(-time.Minute))
	if err != nil || total != 4 || errs != 0 || warns != 2 {
		t.Fatalf("unexpected counts after ack: total=%d errs=%d warns=%d err=%v", total, errs, warns, err)
	}
	uErr, uWarn, totalIssues, err := s.CountActivityLogIssues()
	if err != nil || uErr != 0 || uWarn != 2 || totalIssues != 3 {
		t.Fatalf("unexpected issue counts: uErr=%d uWarn=%d totalIssues=%d err=%v", uErr, uWarn, totalIssues, err)
	}

	// Bulk acknowledge filtered by provider skips info logs and leaves other providers untouched.
	nAck, err := s.AcknowledgeActivityLogs("warn", "codex", ack2)
	if err != nil || nAck != 1 {
		t.Fatalf("expected 1 codex warn acknowledged, got %d err=%v", nAck, err)
	}
	uErr, uWarn, totalIssues, err = s.CountActivityLogIssues()
	if err != nil || uErr != 0 || uWarn != 1 || totalIssues != 3 {
		t.Fatalf("unexpected issue counts after bulk ack: uErr=%d uWarn=%d totalIssues=%d err=%v", uErr, uWarn, totalIssues, err)
	}

	// Delete single entry + sql.ErrNoRows for missing ID.
	if err := s.DeleteActivityLog(opencodeErr.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteActivityLog(opencodeErr.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows deleting missing id, got %v", err)
	}

	// ClearActivityLogs deletes remaining warn/error rows while preserving info rows.
	cleared, err := s.ClearActivityLogs("", "")
	if err != nil || cleared != 2 {
		t.Fatalf("expected 2 warning/error logs cleared, got %d err=%v", cleared, err)
	}
	remaining, err := s.ListActivityLogs(20, "", "")
	if err != nil || len(remaining) != 1 || remaining[0].Level != "info" {
		t.Fatalf("expected only info log remaining, got %+v err=%v", remaining, err)
	}
}
