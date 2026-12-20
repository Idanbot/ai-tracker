package analytics

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/Idanbot/ai-tracker/internal/format"
	"github.com/Idanbot/ai-tracker/internal/store"
)

// AchievementBadge represents a milestone badge computed from real historic account usage.
type AchievementBadge struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Subtitle    string  `json:"subtitle"`
	Category    string  `json:"category"` // tokens | streak | roi | cache | endurance | focus | diversity | rhythm
	Tier        string  `json:"tier"`     // locked | bronze | silver | gold | platinum
	MetricValue string  `json:"metric_value"`
	Unlocked    bool    `json:"unlocked"`
	ProgressPct float64 `json:"progress_pct"`
}

// InsightsSummary summarizes all-time account-wide milestones, rhythm, ROI, and achievements.
type InsightsSummary struct {
	LifetimeTokens    int64              `json:"lifetime_tokens"`
	TotalActiveDays   int                `json:"total_active_days"`
	CurrentStreakDays int                `json:"current_streak_days"`
	LongestStreakDays int                `json:"longest_streak_days"`
	PeakDayDate       string             `json:"peak_day_date"`
	PeakDayTokens     int64              `json:"peak_day_tokens"`
	LongestTurnSec    int64              `json:"longest_turn_sec"`
	TotalSessions     int                `json:"total_sessions"`
	TotalAPIValueUSD  float64            `json:"total_api_value_usd"`
	TotalSpentUSD     float64            `json:"total_spent_usd"`
	OverallROIMult    float64            `json:"overall_roi_mult"`
	NetSavedUSD       float64            `json:"net_saved_usd"`
	CacheHitRatio     float64            `json:"cache_hit_ratio"`
	CacheSavedUSD     float64            `json:"cache_saved_usd"`
	PeakHour          int                `json:"peak_hour"`
	PeakHourLabel     string             `json:"peak_hour_label"`
	BusiestWeekday    string             `json:"busiest_weekday"`
	Momentum7dPct     float64            `json:"momentum_7d_pct"`
	FavoriteProvider  string             `json:"favorite_provider"`
	FavoriteModel     string             `json:"favorite_model"`
	Achievements      []AchievementBadge `json:"achievements"`
}

// InsightsInput bundles pre-aggregated historic data for ComputeInsights.
type InsightsInput struct {
	Now           time.Time
	Summaries     []store.ProviderAccountSummary
	AllTimeByProv map[string]store.ProviderAllTimeTotals
	DailyHeatmap  []struct {
		Date   string
		Tokens int64
	}
	HourlyCadence  []store.HourlyCadencePoint
	WeekdayCadence []store.WeekdayCadencePoint
	TotalSessions  int
	Billing        BillingSummary
	AllTimeROIs    map[string]ProviderROISummary
	FavoriteModel  string
}

var weekdayNames = [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// ComputeInsights derives all-time KPIs and tiered achievement badges without double-counting Codex.
func ComputeInsights(in InsightsInput) InsightsSummary {
	out := InsightsSummary{
		TotalSessions: in.TotalSessions,
		TotalSpentUSD: in.Billing.TotalSpentUSD,
		FavoriteModel: in.FavoriteModel,
	}

	// Dedupe lifetime tokens: prefer official account summary when larger than local totals.
	acctByProv := map[string]store.ProviderAccountSummary{}
	for _, sum := range in.Summaries {
		acctByProv[sum.Provider] = sum
		if sum.CurrentStreakDays > out.CurrentStreakDays {
			out.CurrentStreakDays = sum.CurrentStreakDays
		}
		if sum.LongestStreakDays > out.LongestStreakDays {
			out.LongestStreakDays = sum.LongestStreakDays
		}
		if sum.LongestTurnSec > out.LongestTurnSec {
			out.LongestTurnSec = sum.LongestTurnSec
		}
		if sum.PeakDailyTokens > out.PeakDayTokens {
			out.PeakDayTokens = sum.PeakDailyTokens
		}
	}

	provSeen := map[string]bool{}
	var favProv string
	var favProvTokens int64
	var totalIn, totalCached int64
	for prov, pt := range in.AllTimeByProv {
		provSeen[prov] = true
		tok := pt.TotalTokens
		if sum, ok := acctByProv[prov]; ok && sum.LifetimeTokens > tok {
			tok = sum.LifetimeTokens
		}
		out.LifetimeTokens += tok
		out.TotalAPIValueUSD += pt.APIUSD
		totalIn += pt.InputTokens
		totalCached += pt.CachedToks
		if tok > favProvTokens {
			favProvTokens = tok
			favProv = prov
		}
	}
	for prov, sum := range acctByProv {
		if provSeen[prov] {
			continue
		}
		out.LifetimeTokens += sum.LifetimeTokens
		if sum.LifetimeTokens > favProvTokens {
			favProvTokens = sum.LifetimeTokens
			favProv = prov
		}
	}
	out.FavoriteProvider = favProv

	for _, roi := range in.AllTimeROIs {
		out.CacheSavedUSD += roi.CacheSavedUSD
	}
	if totalIn+totalCached > 0 {
		out.CacheHitRatio = float64(totalCached) / float64(totalIn+totalCached)
	}
	if out.TotalSpentUSD > 0 {
		out.OverallROIMult = out.TotalAPIValueUSD / out.TotalSpentUSD
	}
	out.NetSavedUSD = out.TotalAPIValueUSD - out.TotalSpentUSD

	// Heatmap metrics: peak day, active days, streak fallback, and 7d momentum.
	var cur7d, prev7d int64
	nowDay := in.Now.UTC().Truncate(24 * time.Hour)
	activeDateSet := map[string]bool{}
	for _, d := range in.DailyHeatmap {
		if d.Tokens <= 0 {
			continue
		}
		activeDateSet[d.Date] = true
		if d.Tokens >= out.PeakDayTokens {
			out.PeakDayTokens = d.Tokens
			out.PeakDayDate = d.Date
		}
		if dt, err := time.Parse("2006-01-02", d.Date); err == nil {
			diffDays := int(nowDay.Sub(dt).Hours() / 24.0)
			if diffDays >= 0 && diffDays < 7 {
				cur7d += d.Tokens
			} else if diffDays >= 7 && diffDays < 14 {
				prev7d += d.Tokens
			}
		}
	}
	out.TotalActiveDays = len(activeDateSet)
	for _, sum := range in.Summaries {
		if sum.ActiveDays > out.TotalActiveDays {
			out.TotalActiveDays = sum.ActiveDays
		}
	}
	if prev7d > 0 {
		out.Momentum7dPct = (float64(cur7d-prev7d) / float64(prev7d)) * 100.0
	} else if cur7d > 0 {
		out.Momentum7dPct = 100.0
	}

	// Cadence: peak hour & busiest weekday.
	var maxHourTok int64
	for _, h := range in.HourlyCadence {
		if h.Tokens > maxHourTok {
			maxHourTok = h.Tokens
			out.PeakHour = h.Hour
		}
	}
	out.PeakHourLabel = fmt.Sprintf("%02d:00–%02d:00", out.PeakHour, (out.PeakHour+1)%24)

	var maxWDTok int64
	bestWD := 0
	for _, wd := range in.WeekdayCadence {
		if wd.Tokens > maxWDTok && wd.Weekday >= 0 && wd.Weekday < 7 {
			maxWDTok = wd.Tokens
			bestWD = wd.Weekday
		}
	}
	if maxWDTok > 0 {
		out.BusiestWeekday = weekdayNames[bestWD]
	}

	// Compute active providers count (>= 1 event).
	activeProviders := 0
	for _, pt := range in.AllTimeByProv {
		if pt.TotalEvents > 0 {
			activeProviders++
		}
	}

	out.Achievements = buildAchievements(out, activeProviders, maxHourTok > 0)
	return out
}

func tierProgress(val float64, bronze, silver, gold, platinum float64) (tier string, unlocked bool, pct float64) {
	switch {
	case val >= platinum:
		return "platinum", true, 100
	case val >= gold:
		return "gold", true, clamp((val-gold)/(platinum-gold)*100, 0, 100)
	case val >= silver:
		return "silver", true, clamp((val-silver)/(gold-silver)*100, 0, 100)
	case val >= bronze:
		return "bronze", true, clamp((val-bronze)/(silver-bronze)*100, 0, 100)
	default:
		if bronze <= 0 {
			return "locked", false, 0
		}
		return "locked", false, clamp((val/bronze)*100, 0, 99)
	}
}

func buildAchievements(s InsightsSummary, activeProviders int, hasCadence bool) []AchievementBadge {
	tokTier, tokUn, tokPct := tierProgress(float64(s.LifetimeTokens), 100e6, 1e9, 10e9, 25e9)
	strTier, strUn, strPct := tierProgress(float64(s.LongestStreakDays), 7, 14, 30, 60)
	roiTier, roiUn, roiPct := tierProgress(s.OverallROIMult, 3, 10, 25, 50)
	cacheTier, cacheUn, cachePct := tierProgress(s.CacheHitRatio*100, 40, 60, 75, 85)
	endTier, endUn, endPct := tierProgress(float64(s.TotalActiveDays), 30, 100, 200, 365)
	focusMins := float64(s.LongestTurnSec) / 60.0
	focTier, focUn, focPct := tierProgress(focusMins, 15, 60, 240, 600)

	divTier, divUn, divPct := "locked", false, 0.0
	switch {
	case activeProviders >= 3:
		divTier, divUn, divPct = "gold", true, 100
	case activeProviders == 2:
		divTier, divUn, divPct = "silver", true, 66
	case activeProviders == 1:
		divTier, divUn, divPct = "bronze", true, 33
	}

	rhythmTitle := "Steady Sprinter"
	rhythmSub := "Peak coding hour sits in daytime hours"
	if s.PeakHour >= 22 || s.PeakHour < 5 {
		rhythmTitle = "Night Owl"
		rhythmSub = "Most tokens burned late at night"
	} else if s.PeakHour >= 5 && s.PeakHour < 10 {
		rhythmTitle = "Early Bird"
		rhythmSub = "Most tokens burned in the morning"
	}
	rhythmTier := "locked"
	rhythmPct := 0.0
	if hasCadence {
		rhythmTier = "silver"
		rhythmPct = 100
	}

	badges := []AchievementBadge{
		{
			ID:          "token-club",
			Title:       "Token Club",
			Subtitle:    "100M / 1B / 10B / 25B lifetime tokens",
			Category:    "tokens",
			Tier:        tokTier,
			MetricValue: format.FormatCompact(float64(s.LifetimeTokens)) + " tok",
			Unlocked:    tokUn,
			ProgressPct: math.Round(tokPct),
		},
		{
			ID:          "roi-titan",
			Title:       "ROI Titan",
			Subtitle:    "3× / 10× / 25× / 50× API value vs spent",
			Category:    "roi",
			Tier:        roiTier,
			MetricValue: fmt.Sprintf("%.1f× ROI", s.OverallROIMult),
			Unlocked:    roiUn,
			ProgressPct: math.Round(roiPct),
		},
		{
			ID:          "streak-master",
			Title:       "Streak Master",
			Subtitle:    "7d / 14d / 30d / 60d best streak",
			Category:    "streak",
			Tier:        strTier,
			MetricValue: fmt.Sprintf("%dd best", s.LongestStreakDays),
			Unlocked:    strUn,
			ProgressPct: math.Round(strPct),
		},
		{
			ID:          "cache-wizard",
			Title:       "Cache Wizard",
			Subtitle:    "40% / 60% / 75% / 85% cache hit rate",
			Category:    "cache",
			Tier:        cacheTier,
			MetricValue: fmt.Sprintf("%.0f%% · %s saved", s.CacheHitRatio*100, format.FormatUSD(s.CacheSavedUSD)),
			Unlocked:    cacheUn,
			ProgressPct: math.Round(cachePct),
		},
		{
			ID:          "endurance-veteran",
			Title:       "Endurance Veteran",
			Subtitle:    "30 / 100 / 200 / 365 active days",
			Category:    "endurance",
			Tier:        endTier,
			MetricValue: fmt.Sprintf("%d active days", s.TotalActiveDays),
			Unlocked:    endUn,
			ProgressPct: math.Round(endPct),
		},
		{
			ID:          "deep-focus",
			Title:       "Deep Focus",
			Subtitle:    "Longest single turn (15m / 1h / 4h / 10h)",
			Category:    "focus",
			Tier:        focTier,
			MetricValue: format.FormatDurationShort(time.Duration(s.LongestTurnSec) * time.Second),
			Unlocked:    focUn,
			ProgressPct: math.Round(focPct),
		},
		{
			ID:          "multi-provider",
			Title:       "Polyglot Stack",
			Subtitle:    "Active across 1 / 2 / 3+ AI providers",
			Category:    "diversity",
			Tier:        divTier,
			MetricValue: fmt.Sprintf("%d providers", activeProviders),
			Unlocked:    divUn,
			ProgressPct: math.Round(divPct),
		},
		{
			ID:          "coding-rhythm",
			Title:       rhythmTitle,
			Subtitle:    rhythmSub,
			Category:    "rhythm",
			Tier:        rhythmTier,
			MetricValue: s.PeakHourLabel,
			Unlocked:    hasCadence,
			ProgressPct: rhythmPct,
		},
	}

	sort.SliceStable(badges, func(i, j int) bool {
		if badges[i].Unlocked != badges[j].Unlocked {
			return badges[i].Unlocked
		}
		return false
	})
	return badges
}
