package analytics

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

const (
	// SpecialResetUserCredit indicates the user consumed an available reset credit.
	SpecialResetUserCredit = "user_credit"
	// SpecialResetGoodwill indicates a confirmed sudden provider goodwill reset.
	SpecialResetGoodwill = "goodwill"
	// SpecialResetEarlyUnscheduled is the fallback classification when a largest-window reset
	// occurred while the known scheduled reset was still at least 1 hour away.
	SpecialResetEarlyUnscheduled = "early_unscheduled"

	// MinSpecialResetEarlyLead is the minimum remaining time before the known scheduled reset
	// required to treat a drop as an unscheduled / early reset (per user requirement: >= 1 hour).
	MinSpecialResetEarlyLead = time.Hour

	// MinSpecialResetDropPct prevents tiny rounding jitter or 0%->0% idle rolling clocks from triggering.
	MinSpecialResetDropPct = 5.0
)

// ProviderSpecialResetStats aggregates special reset counts and bonus quota freed for one provider.
type ProviderSpecialResetStats struct {
	Provider              string  `json:"provider"`
	TotalCount            int     `json:"total_count"`
	GoodwillCount         int     `json:"goodwill_count"`
	UserCreditCount       int     `json:"user_credit_count"`
	EarlyUnscheduledCount int     `json:"early_unscheduled_count"`
	TotalFreedPct         float64 `json:"total_freed_pct"`
}

// SpecialResetsSummary summarizes tracked sudden goodwill, user-credit, and early unscheduled resets.
type SpecialResetsSummary struct {
	TotalCount            int                         `json:"total_count"`
	GoodwillCount         int                         `json:"goodwill_count"`
	UserCreditCount       int                         `json:"user_credit_count"`
	EarlyUnscheduledCount int                         `json:"early_unscheduled_count"`
	TotalFreedPct         float64                     `json:"total_freed_pct"`
	Recent7dCount         int                         `json:"recent_7d_count"`
	Recent7dFreedPct      float64                     `json:"recent_7d_freed_pct"`
	ByProvider            []ProviderSpecialResetStats `json:"by_provider,omitempty"`
}

// LargestResetWindow returns the bucket's largest tracked reset block ("monthly" > "weekly").
// 5-hour windows are explicitly excluded.
func LargestResetWindow(snap store.QuotaSnapshot) (windowType string, usedPct float64, resetAt *time.Time) {
	if snap.HasMonthlyWindow {
		return "monthly", snap.UsedMonthlyPct, snap.ResetMonthlyAt
	}
	if snap.HasWeeklyWindow {
		return "weekly", snap.UsedWeeklyPct, snap.ResetWeeklyAt
	}
	return "", 0, nil
}

// DetectLargestWindowSpecialReset classifies whether transitioning from prev -> curr represents
// a sudden provider goodwill reset, a user-consumed reset credit, or an inferred early reset
// (>= 1h before the known scheduled reset) on the bucket's LARGEST reset block (monthly or weekly).
// 5-hour resets are never counted.
func DetectLargestWindowSpecialReset(prev, curr store.QuotaSnapshot) *store.SpecialResetEvent {
	// Only inspect authoritative snapshots so stale local_jsonl estimates never trigger false resets.
	if prev.Source == "local_jsonl" || curr.Source == "local_jsonl" {
		return nil
	}
	if prev.Provider != curr.Provider || prev.BucketGroup != curr.BucketGroup {
		return nil
	}
	if !curr.TS.After(prev.TS) {
		return nil
	}

	prevWin, prevUsed, prevReset := LargestResetWindow(prev)
	currWin, currUsed, currReset := LargestResetWindow(curr)
	if prevWin == "" || currWin == "" || prevWin != currWin {
		return nil
	}

	freed := prevUsed - currUsed
	if freed < MinSpecialResetDropPct {
		return nil
	}

	creditDropped := prev.ResetCreditsCount > 0 && curr.ResetCreditsCount < prev.ResetCreditsCount
	creditConsumedHint := creditDropped || (prev.ResetCreditsCount > 0 && hasConsumedCreditMarker(curr.RawJSON))

	hasPrevReset := prevReset != nil && prevReset.Year() > 1971
	var earlyBy time.Duration
	if hasPrevReset {
		earlyBy = prevReset.Sub(curr.TS)
	}

	resetShiftedForward := hasPrevReset && currReset != nil && currReset.Year() > 1971 && currReset.Sub(*prevReset) >= time.Hour

	// Core rule: require the known scheduled largest-window reset to still be >= 1h away.
	// Only allow a missing prevReset when a reset credit was positively consumed and the reset clock jumped forward.
	if hasPrevReset {
		if earlyBy < MinSpecialResetEarlyLead {
			return nil
		}
	} else {
		if !creditConsumedHint {
			return nil
		}
	}

	earlyHrs := round1(earlyBy.Hours())
	if earlyHrs < 0 {
		earlyHrs = 0
	}

	kind := SpecialResetEarlyUnscheduled
	confidence := "inferred"
	var reason string

	switch {
	case creditConsumedHint:
		kind = SpecialResetUserCredit
		confidence = "confirmed"
		if earlyHrs >= 1.0 {
			reason = fmt.Sprintf(
				"Reset credit consumed (credits %d → %d) while %s reset was %.1fh away (%.1f%% → %.1f%%)",
				prev.ResetCreditsCount, curr.ResetCreditsCount, currWin, earlyHrs, prevUsed, currUsed,
			)
		} else {
			reason = fmt.Sprintf(
				"Reset credit consumed (credits %d → %d) on %s window (%.1f%% → %.1f%%)",
				prev.ResetCreditsCount, curr.ResetCreditsCount, currWin, prevUsed, currUsed,
			)
		}
	case resetShiftedForward || (currUsed <= 2.0 && prevUsed >= 20.0) || curr.ResetCreditsCount > prev.ResetCreditsCount:
		kind = SpecialResetGoodwill
		confidence = "confirmed"
		if resetShiftedForward {
			reason = fmt.Sprintf(
				"Provider goodwill reset on %s window (%.1f%% → %.1f%%, schedule shifted forward %.1fh early)",
				currWin, prevUsed, currUsed, earlyHrs,
			)
		} else {
			reason = fmt.Sprintf(
				"Provider goodwill reset wiped %s window (%.1f%% → %.1f%%) %.1fh before scheduled reset",
				currWin, prevUsed, currUsed, earlyHrs,
			)
		}
	default:
		// Exact fallback rule: reset happened while known weekly/monthly reset is >= 1 hour away.
		kind = SpecialResetEarlyUnscheduled
		confidence = "inferred"
		reason = fmt.Sprintf(
			"Reset happened while known %s reset was still %.1fh away (≥1h early; fallback)",
			currWin, earlyHrs,
		)
	}

	creditSummary := strings.TrimSpace(prev.ResetCreditsSummary)
	if creditSummary == "" {
		creditSummary = strings.TrimSpace(curr.ResetCreditsSummary)
	}

	return &store.SpecialResetEvent{
		TS:               curr.TS.UTC(),
		Provider:         curr.Provider,
		BucketGroup:      curr.BucketGroup,
		WindowType:       currWin,
		ResetKind:        kind,
		Confidence:       confidence,
		PrevUsedPct:      round1(clamp(prevUsed, 0, 100)),
		NewUsedPct:       round1(clamp(currUsed, 0, 100)),
		FreedPct:         round1(clamp(freed, 0, 100)),
		PrevResetAt:      prevReset,
		NewResetAt:       currReset,
		EarlyByHours:     earlyHrs,
		PrevCreditsCount: prev.ResetCreditsCount,
		NewCreditsCount:  curr.ResetCreditsCount,
		CreditSummary:    creditSummary,
		Reason:           reason,
	}
}

func hasConsumedCreditMarker(rawJSON string) bool {
	low := strings.ToLower(rawJSON)
	if !strings.Contains(low, "ratelimitresetcredits") {
		return false
	}
	return strings.Contains(low, `"status":"used"`) ||
		strings.Contains(low, `"status":"consumed"`) ||
		strings.Contains(low, `"status":"redeemed"`)
}

// BackfillSpecialResetsFromSnapshots scans historical authoritative snapshots and idempotently
// records any missed goodwill, user-credit, or early unscheduled largest-window resets.
func BackfillSpecialResetsFromSnapshots(s *store.Store, since time.Time) (int, error) {
	if s == nil {
		return 0, nil
	}
	snaps, err := s.ListQuotaSnapshotsSince(since)
	if err != nil {
		return 0, err
	}
	// Group authoritative snapshots by (provider, bucket_group) sorted chronologically.
	byBucket := map[string][]store.QuotaSnapshot{}
	for _, sn := range snaps {
		if sn.Source == "local_jsonl" {
			continue
		}
		k := sn.Provider + "|" + sn.BucketGroup
		byBucket[k] = append(byBucket[k], sn)
	}

	insertedCount := 0
	for _, list := range byBucket {
		sort.Slice(list, func(i, j int) bool {
			if !list[i].TS.Equal(list[j].TS) {
				return list[i].TS.Before(list[j].TS)
			}
			return list[i].ID < list[j].ID
		})
		for i := 1; i < len(list); i++ {
			ev := DetectLargestWindowSpecialReset(list[i-1], list[i])
			if ev == nil {
				continue
			}
			ok, _, err := s.InsertSpecialReset(*ev)
			if err != nil {
				return insertedCount, err
			}
			if ok {
				insertedCount++
			}
		}
	}
	return insertedCount, nil
}

// SummarizeSpecialResets aggregates counts and bonus freed quota % across special reset events.
func SummarizeSpecialResets(events []store.SpecialResetEvent, now time.Time) SpecialResetsSummary {
	var sum SpecialResetsSummary
	if len(events) == 0 {
		return sum
	}
	cutoff7d := now.Add(-7 * 24 * time.Hour)
	byProv := map[string]*ProviderSpecialResetStats{}

	for _, ev := range events {
		sum.TotalCount++
		sum.TotalFreedPct += ev.FreedPct
		if !ev.TS.Before(cutoff7d) {
			sum.Recent7dCount++
			sum.Recent7dFreedPct += ev.FreedPct
		}
		ps, ok := byProv[ev.Provider]
		if !ok {
			ps = &ProviderSpecialResetStats{Provider: ev.Provider}
			byProv[ev.Provider] = ps
		}
		ps.TotalCount++
		ps.TotalFreedPct += ev.FreedPct

		switch ev.ResetKind {
		case SpecialResetGoodwill:
			sum.GoodwillCount++
			ps.GoodwillCount++
		case SpecialResetUserCredit:
			sum.UserCreditCount++
			ps.UserCreditCount++
		default:
			sum.EarlyUnscheduledCount++
			ps.EarlyUnscheduledCount++
		}
	}

	sum.TotalFreedPct = round1(sum.TotalFreedPct)
	sum.Recent7dFreedPct = round1(sum.Recent7dFreedPct)
	provs := make([]string, 0, len(byProv))
	for p := range byProv {
		provs = append(provs, p)
	}
	sort.Strings(provs)
	for _, p := range provs {
		ps := byProv[p]
		ps.TotalFreedPct = round1(ps.TotalFreedPct)
		sum.ByProvider = append(sum.ByProvider, *ps)
	}
	return sum
}
