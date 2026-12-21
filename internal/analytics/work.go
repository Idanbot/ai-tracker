package analytics

import (
	"sort"
	"time"

	"github.com/Idanbot/ai-tracker/internal/store"
)

const (
	// MaxActiveGap defines the max idle gap between consecutive turns inside the same active coding stretch.
	MaxActiveGap = 10 * time.Minute
	// MinTurnDuration is used when an event does not record duration_ms.
	MinTurnDuration = 15 * time.Second
)

// WorkEstimate captures 1-hour active coding rates and estimated remaining hours for a (provider, model, effort).
type WorkEstimate struct {
	Provider           string  `json:"provider"`
	Model              string  `json:"model"`
	Effort             string  `json:"effort"`
	ActiveSeconds      float64 `json:"active_seconds"`
	ActiveHours        float64 `json:"active_hours"`
	EventsCount        int     `json:"events_count"`
	TokensPerHour      float64 `json:"tokens_per_hour"`
	InputPerHour       float64 `json:"input_per_hour"`
	OutputPerHour      float64 `json:"output_per_hour"`
	Pct5hPerHour       float64 `json:"pct_5h_per_hour"`
	PctWeeklyPerHour   float64 `json:"pct_weekly_per_hour"`
	APIUSDPerHour      float64 `json:"api_usd_per_hour"`
	RealUSDPerHour     float64 `json:"real_usd_per_hour"`
	EstHoursLeft5h     float64 `json:"est_hours_left_5h"`
	EstHoursLeftWeekly float64 `json:"est_hours_left_weekly"`
}

// ProviderCodingBurnRate holds aggregate active-coding quota burn rates per provider.
type ProviderCodingBurnRate struct {
	ActiveHours      float64 `json:"active_hours"`
	Pct5hPerHour     float64 `json:"pct_5h_per_hour"`
	PctWeeklyPerHour float64 `json:"pct_weekly_per_hour"`
}

// ComputeProviderCodingBurnRates clusters turns using the same MaxActiveGap/MinTurnDuration rules
// as ComputeWorkEstimates and returns per-provider active-coding quota burn rates.
// Burn rates are left at 0 when a provider has less than 0.25h (15m) of observed coding time.
func ComputeProviderCodingBurnRates(events []store.UsageEvent) map[string]ProviderCodingBurnRate {
	type streamKey struct{ provider, clientApp, hostID string }
	streams := map[streamKey][]store.UsageEvent{}
	for _, e := range events {
		sk := streamKey{e.Provider, e.ClientApp, e.HostID}
		streams[sk] = append(streams[sk], e)
	}

	type accum struct {
		activeSec float64
		pct5h     float64
		pctWeekly float64
	}
	aggs := map[string]*accum{}
	for _, stream := range streams {
		sort.Slice(stream, func(i, j int) bool {
			return stream[i].TS.Before(stream[j].TS)
		})
		for i, e := range stream {
			dur := time.Duration(e.DurationMS) * time.Millisecond
			if dur < MinTurnDuration {
				dur = MinTurnDuration
			}
			activeSec := dur.Seconds()
			if i > 0 {
				gap := e.TS.Sub(stream[i-1].TS)
				if gap > 0 && gap <= MaxActiveGap {
					activeSec = gap.Seconds()
					if dur.Seconds() > activeSec {
						activeSec = dur.Seconds()
					}
				}
			}
			a, ok := aggs[e.Provider]
			if !ok {
				a = &accum{}
				aggs[e.Provider] = a
			}
			a.activeSec += activeSec
			a.pct5h += e.Estimated5hPct
			a.pctWeekly += e.EstimatedWeeklyPct
		}
	}

	out := make(map[string]ProviderCodingBurnRate, len(aggs))
	for prov, a := range aggs {
		hours := a.activeSec / 3600.0
		rate := ProviderCodingBurnRate{ActiveHours: hours}
		if hours >= 0.25 {
			rate.Pct5hPerHour = a.pct5h / hours
			rate.PctWeeklyPerHour = a.pctWeekly / hours
		}
		out[prov] = rate
	}
	return out
}

// ComputeWorkEstimates clusters turns separated by <= MaxActiveGap per (provider, client_app, host_id)
// into active coding hours and derives per-hour burn rates and remaining-hour estimates.
func ComputeWorkEstimates(
	events []store.UsageEvent,
	remaining5hByProvider map[string]float64,
	remainingWeeklyByProvider map[string]float64,
	adjRatioByProvider map[string]float64,
) []WorkEstimate {
	type streamKey struct{ provider, clientApp, hostID string }
	streams := map[streamKey][]store.UsageEvent{}
	for _, e := range events {
		sk := streamKey{e.Provider, e.ClientApp, e.HostID}
		streams[sk] = append(streams[sk], e)
	}

	type aggKey struct{ provider, model, effort string }
	type accum struct {
		activeSec float64
		count     int
		inTok     int64
		outTok    int64
		totalTok  int64
		pct5h     float64
		pctWeekly float64
		apiUSD    float64
	}
	aggs := map[aggKey]*accum{}

	for _, stream := range streams {
		sort.Slice(stream, func(i, j int) bool {
			return stream[i].TS.Before(stream[j].TS)
		})
		for i, e := range stream {
			dur := time.Duration(e.DurationMS) * time.Millisecond
			if dur < MinTurnDuration {
				dur = MinTurnDuration
			}
			activeSec := dur.Seconds()
			if i > 0 {
				gap := e.TS.Sub(stream[i-1].TS)
				if gap > 0 && gap <= MaxActiveGap {
					activeSec = gap.Seconds()
					if dur.Seconds() > activeSec {
						activeSec = dur.Seconds()
					}
				}
			}
			k := aggKey{e.Provider, e.Model, e.Effort}
			a, ok := aggs[k]
			if !ok {
				a = &accum{}
				aggs[k] = a
			}
			a.activeSec += activeSec
			a.count++
			a.inTok += e.InputTokens + e.CachedInputTokens
			a.outTok += e.OutputTokens + e.ReasoningTokens
			a.totalTok += e.InputTokens + e.CachedInputTokens + e.OutputTokens + e.ReasoningTokens
			a.pct5h += e.Estimated5hPct
			a.pctWeekly += e.EstimatedWeeklyPct
			a.apiUSD += e.APIEquivUSD
		}
	}

	out := make([]WorkEstimate, 0, len(aggs))
	for k, a := range aggs {
		hours := a.activeSec / 3600.0
		if hours <= 0 {
			continue
		}
		tokPerHr := float64(a.totalTok) / hours
		inPerHr := float64(a.inTok) / hours
		outPerHr := float64(a.outTok) / hours
		pct5PerHr := a.pct5h / hours
		pctWPerHr := a.pctWeekly / hours
		apiPerHr := a.apiUSD / hours
		ratio := adjRatioByProvider[k.provider]
		realPerHr := apiPerHr * ratio

		var left5, leftW float64
		if pct5PerHr > 0 {
			left5 = remaining5hByProvider[k.provider] / pct5PerHr
		}
		if pctWPerHr > 0 {
			leftW = remainingWeeklyByProvider[k.provider] / pctWPerHr
		}

		out = append(out, WorkEstimate{
			Provider:           k.provider,
			Model:              k.model,
			Effort:             k.effort,
			ActiveSeconds:      a.activeSec,
			ActiveHours:        hours,
			EventsCount:        a.count,
			TokensPerHour:      tokPerHr,
			InputPerHour:       inPerHr,
			OutputPerHour:      outPerHr,
			Pct5hPerHour:       pct5PerHr,
			PctWeeklyPerHour:   pctWPerHr,
			APIUSDPerHour:      apiPerHr,
			RealUSDPerHour:     realPerHr,
			EstHoursLeft5h:     left5,
			EstHoursLeftWeekly: leftW,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].ActiveSeconds != out[j].ActiveSeconds {
			return out[i].ActiveSeconds > out[j].ActiveSeconds
		}
		return out[i].TokensPerHour > out[j].TokensPerHour
	})
	return out
}
