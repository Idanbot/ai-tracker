package analytics

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

const (
	RatioPair5hToWeekly      = "5h_to_weekly"
	RatioPairWeeklyToMonthly = "weekly_to_monthly"
	RatioPair5hToMonthly     = "5h_to_monthly"
)

// RatioBand expresses a learned or prior conversion ratio between two quota windows
// with uncertainty bounds (low / mid / high) and inverse multiplier representation.
type RatioBand struct {
	PairType        string  `json:"pair_type"`
	LowPct          float64 `json:"low_pct"`
	MidPct          float64 `json:"mid_pct"`
	HighPct         float64 `json:"high_pct"`
	InverseLow      float64 `json:"inverse_low"`
	InverseMid      float64 `json:"inverse_mid"`
	InverseHigh     float64 `json:"inverse_high"`
	PriorPct        float64 `json:"prior_pct"`
	SamplesSeen     int     `json:"samples_seen"`
	CycleSamples    int     `json:"cycle_samples"`
	TotalDeltaDen   float64 `json:"total_delta_den"`
	Confidence      float64 `json:"confidence"`
	ConfidenceLabel string  `json:"confidence_label"`
	Source          string  `json:"source"` // prior | config_prior | blended | learned | derived
}

// BucketRatioProfile bundles all applicable window conversion ratios for one (provider, bucket_group).
type BucketRatioProfile struct {
	Provider           string     `json:"provider"`
	BucketGroup        string     `json:"bucket_group"`
	FiveHToWeekly      *RatioBand `json:"five_h_to_weekly,omitempty"`
	WeeklyToMonthly    *RatioBand `json:"weekly_to_monthly,omitempty"`
	FiveHToMonthly     *RatioBand `json:"five_h_to_monthly,omitempty"`
	Implied5hToMonthly float64    `json:"implied_5h_to_monthly,omitempty"`
	TriangleDivergence float64    `json:"triangle_divergence_pct,omitempty"`
	TriangleWarning    bool       `json:"triangle_warning,omitempty"`
}

func defaultPairPrior(provider, pairType string) float64 {
	_, _, def5hW := DefaultPriors(provider)
	switch pairType {
	case RatioPairWeeklyToMonthly:
		return 25.0
	case RatioPair5hToMonthly:
		return clamp(def5hW*0.25, 1.0, 100.0)
	default:
		return def5hW
	}
}

func populateInverse(b *RatioBand) {
	if b.HighPct > 0 {
		b.InverseLow = round2(100.0 / b.HighPct)
	}
	if b.MidPct > 0 {
		b.InverseMid = round2(100.0 / b.MidPct)
	}
	if b.LowPct > 0 {
		b.InverseHigh = round2(100.0 / b.LowPct)
	}
	b.LowPct = round2(b.LowPct)
	b.MidPct = round2(b.MidPct)
	b.HighPct = round2(b.HighPct)
	b.PriorPct = round2(b.PriorPct)
	b.TotalDeltaDen = round1(b.TotalDeltaDen)
	b.Confidence = round2(b.Confidence)
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

// RatioBandFromScalar builds a conservative RatioBand around a single ratio value when sample history is unavailable.
func RatioBandFromScalar(pairType string, midPct, conf float64, samples int, priorFromConfig bool) RatioBand {
	mid := clamp(midPct, 2.0, 100.0)
	spread := 0.25
	if samples > 0 {
		spread = clamp(0.25-0.13*clamp(conf, 0, 1), 0.10, 0.25)
	}
	src := "prior"
	if samples > 0 {
		if conf >= 0.6 {
			src = "learned"
		} else {
			src = "blended"
		}
	} else if priorFromConfig {
		src = "config_prior"
	}
	b := RatioBand{
		PairType:        pairType,
		LowPct:          clamp(mid*(1.0-spread), 2.0, mid),
		MidPct:          mid,
		HighPct:         clamp(mid*(1.0+spread), mid, 100.0),
		PriorPct:        mid,
		SamplesSeen:     samples,
		Confidence:      clamp(conf, 0, 1),
		ConfidenceLabel: ConfidenceLabel(conf, samples),
		Source:          src,
	}
	populateInverse(&b)
	return b
}

type weightedObs struct {
	ratio  float64
	weight float64
}

// ComputeRatioBand estimates low/mid/high window conversion percentages from empirical samples
// using recency decay, denominator weighting, Bayesian prior shrinkage, and quantization bounds.
func ComputeRatioBand(
	pairType string,
	samples []store.WindowRatioSample,
	priorPct float64,
	priorFromConfig bool,
	legacy *store.ProviderWindowRatio,
	now time.Time,
) RatioBand {
	if priorPct <= 0 {
		priorPct = defaultPairPrior("", pairType)
	}
	priorPct = clamp(priorPct, 2.0, 100.0)

	var valid []weightedObs
	var sumW, sumWeightedRatio, totalDen float64
	var sumQDownW, sumQUpW float64
	cycleCount := 0

	for _, s := range samples {
		if s.DeltaDen <= 0 || s.RatioPer100 <= 0 {
			continue
		}
		ageDays := 0.0
		if !s.TS.IsZero() && now.After(s.TS) {
			ageDays = now.Sub(s.TS).Hours() / 24.0
		}
		wTime := clamp(math.Pow(0.5, ageDays/28.0), 0.1, 1.0)
		wSrc := 0.35
		if s.Source == "cycle_boundary" || s.Source == "manual" {
			wSrc = 1.0
			cycleCount++
		}
		w := s.DeltaDen * wTime * wSrc
		r := clamp(s.RatioPer100, 1.0, 100.0)
		valid = append(valid, weightedObs{ratio: r, weight: w})
		sumW += w
		sumWeightedRatio += w * r
		totalDen += s.DeltaDen

		step := s.StepPrecision
		if step <= 0 {
			step = 1.0
		}
		eps := 0.7 * step
		qLo := clamp((math.Max(0.1, s.DeltaNum-eps)/(s.DeltaDen+eps))*100.0, 1.0, 100.0)
		qHi := clamp(((s.DeltaNum+eps)/math.Max(1.0, s.DeltaDen-eps))*100.0, 1.0, 100.0)
		sumQDownW += w * math.Max(0, r-qLo)
		sumQUpW += w * math.Max(0, qHi-r)
	}

	if len(valid) == 0 {
		if legacy != nil && legacy.SamplesSeen > 0 && pairType == RatioPair5hToWeekly {
			b := RatioBandFromScalar(pairType, legacy.WeeklyPctPer5h, legacy.Confidence, legacy.SamplesSeen, priorFromConfig)
			b.PriorPct = round2(priorPct)
			return b
		}
		return RatioBandFromScalar(pairType, priorPct, 0, 0, priorFromConfig)
	}

	// Prior pseudo-weight in denominator-% units (100 = 1 full source window).
	priorK := 100.0
	if priorFromConfig && cycleCount == 0 {
		priorK = 120.0
	} else if cycleCount >= 3 {
		priorK = 40.0
	} else if cycleCount >= 1 {
		priorK = 70.0
	}

	mid := clamp((sumWeightedRatio+priorK*priorPct)/(sumW+priorK), 1.0, 100.0)

	// Build distribution for weighted p15 / p85; anchor with prior while total evidence is still small.
	dist := make([]weightedObs, 0, len(valid)+1)
	dist = append(dist, valid...)
	if sumW < 250.0 {
		dist = append(dist, weightedObs{ratio: priorPct, weight: priorK * 0.5})
	}
	p15 := weightedQuantile(dist, 0.15)
	p85 := weightedQuantile(dist, 0.85)

	effBlocks := sumW / 100.0
	shrinkRoot := math.Sqrt(math.Max(1.0, effBlocks))
	qDown := (sumQDownW / sumW) / shrinkRoot
	qUp := (sumQUpW / sumW) / shrinkRoot

	low := math.Min(p15, mid-qDown)
	high := math.Max(p85, mid+qUp)

	// Prevent overly narrow intervals when less than 1 full block of effective weight has been seen.
	if sumW < 80.0 {
		low = math.Min(low, mid*0.85)
		high = math.Max(high, mid*1.15)
	}
	low = clamp(low, 1.0, mid)
	high = clamp(high, mid, 100.0)

	conf := clamp((effBlocks+0.5*float64(cycleCount))/5.0, 0.0, 1.0)
	src := "blended"
	if conf >= 0.6 || cycleCount >= 2 {
		src = "learned"
	}

	label := ConfidenceLabel(conf, len(valid))
	if cycleCount > 0 {
		tier := "low"
		if conf >= 0.8 {
			tier = "high"
		} else if conf >= 0.4 {
			tier = "medium"
		}
		label = fmt.Sprintf("%s (%d samples, %d full)", tier, len(valid), cycleCount)
	}

	b := RatioBand{
		PairType:        pairType,
		LowPct:          low,
		MidPct:          mid,
		HighPct:         high,
		PriorPct:        priorPct,
		SamplesSeen:     len(valid),
		CycleSamples:    cycleCount,
		TotalDeltaDen:   totalDen,
		Confidence:      conf,
		ConfidenceLabel: label,
		Source:          src,
	}
	populateInverse(&b)
	return b
}

func weightedQuantile(items []weightedObs, q float64) float64 {
	if len(items) == 0 {
		return 0
	}
	sorted := append([]weightedObs(nil), items...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ratio < sorted[j].ratio })
	var total float64
	for _, it := range sorted {
		total += it.weight
	}
	if total <= 0 {
		return sorted[len(sorted)/2].ratio
	}
	target := clamp(q, 0, 1) * total
	var acc float64
	for i, it := range sorted {
		prevAcc := acc
		acc += it.weight
		if acc >= target {
			if i == 0 || it.weight <= 0 {
				return it.ratio
			}
			frac := clamp((target-prevAcc)/it.weight, 0, 1)
			return sorted[i-1].ratio + frac*(it.ratio-sorted[i-1].ratio)
		}
	}
	return sorted[len(sorted)-1].ratio
}

// LoadBucketRatioProfile builds the complete 5h / weekly / monthly conversion profile for a snapshot bucket.
func LoadBucketRatioProfile(s *store.Store, cfg *config.Config, snap store.QuotaSnapshot, has5h bool, now time.Time) BucketRatioProfile {
	prof := BucketRatioProfile{
		Provider:    snap.Provider,
		BucketGroup: snap.BucketGroup,
	}
	var pc config.ProviderConf
	if cfg != nil {
		pc = cfg.Providers[snap.Provider]
	}

	prior5hW := defaultPairPrior(snap.Provider, RatioPair5hToWeekly)
	prior5hWFromCfg := false
	if pc.FiveHourSharePct > 0 {
		prior5hW = pc.FiveHourSharePct
		prior5hWFromCfg = true
	}

	priorWMo := defaultPairPrior(snap.Provider, RatioPairWeeklyToMonthly)
	priorWMoFromCfg := false
	if pc.WeeklySharePct > 0 {
		priorWMo = pc.WeeklySharePct
		priorWMoFromCfg = true
	}

	if has5h && snap.HasWeeklyWindow {
		var samples []store.WindowRatioSample
		var legacy *store.ProviderWindowRatio
		if s != nil {
			samples, _ = s.ListWindowRatioSamples(snap.Provider, snap.BucketGroup, RatioPair5hToWeekly, 40)
			legacy, _ = s.GetProviderWindowRatio(snap.Provider, snap.BucketGroup)
		}
		band := ComputeRatioBand(RatioPair5hToWeekly, samples, prior5hW, prior5hWFromCfg, legacy, now)
		prof.FiveHToWeekly = &band
	}

	if snap.HasWeeklyWindow && snap.HasMonthlyWindow {
		var samples []store.WindowRatioSample
		if s != nil {
			samples, _ = s.ListWindowRatioSamples(snap.Provider, snap.BucketGroup, RatioPairWeeklyToMonthly, 40)
		}
		band := ComputeRatioBand(RatioPairWeeklyToMonthly, samples, priorWMo, priorWMoFromCfg, nil, now)
		prof.WeeklyToMonthly = &band
	}

	if has5h && snap.HasMonthlyWindow {
		var samples []store.WindowRatioSample
		if s != nil {
			samples, _ = s.ListWindowRatioSamples(snap.Provider, snap.BucketGroup, RatioPair5hToMonthly, 40)
		}
		if len(samples) > 0 {
			prior5hMo := clamp(prior5hW*priorWMo/100.0, 1.0, 100.0)
			band := ComputeRatioBand(RatioPair5hToMonthly, samples, prior5hMo, prior5hWFromCfg && priorWMoFromCfg, nil, now)
			prof.FiveHToMonthly = &band
			if prof.FiveHToWeekly != nil && prof.WeeklyToMonthly != nil {
				implied := round2(prof.FiveHToWeekly.MidPct * prof.WeeklyToMonthly.MidPct / 100.0)
				prof.Implied5hToMonthly = implied
				denom := math.Max(band.MidPct, implied)
				if denom > 0 {
					prof.TriangleDivergence = round1(math.Abs(band.MidPct-implied) / denom * 100.0)
					if prof.TriangleDivergence >= 15.0 && band.SamplesSeen >= 2 {
						prof.TriangleWarning = true
					}
				}
			}
		} else if prof.FiveHToWeekly != nil && prof.WeeklyToMonthly != nil {
			// Derive chained 5h -> monthly ratio from 5h -> weekly and weekly -> monthly bands.
			derived := RatioBand{
				PairType:        RatioPair5hToMonthly,
				LowPct:          clamp(prof.FiveHToWeekly.LowPct*prof.WeeklyToMonthly.LowPct/100.0, 1.0, 100.0),
				MidPct:          clamp(prof.FiveHToWeekly.MidPct*prof.WeeklyToMonthly.MidPct/100.0, 1.0, 100.0),
				HighPct:         clamp(prof.FiveHToWeekly.HighPct*prof.WeeklyToMonthly.HighPct/100.0, 1.0, 100.0),
				PriorPct:        clamp(prior5hW*priorWMo/100.0, 1.0, 100.0),
				SamplesSeen:     prof.FiveHToWeekly.SamplesSeen + prof.WeeklyToMonthly.SamplesSeen,
				CycleSamples:    prof.FiveHToWeekly.CycleSamples + prof.WeeklyToMonthly.CycleSamples,
				Confidence:      math.Min(prof.FiveHToWeekly.Confidence, prof.WeeklyToMonthly.Confidence),
				ConfidenceLabel: "derived from 5h→wk×wk→mo",
				Source:          "derived",
			}
			populateInverse(&derived)
			prof.FiveHToMonthly = &derived
			prof.Implied5hToMonthly = derived.MidPct
		} else {
			prior5hMo := clamp(prior5hW*priorWMo/100.0, 1.0, 100.0)
			band := ComputeRatioBand(RatioPair5hToMonthly, nil, prior5hMo, prior5hWFromCfg && priorWMoFromCfg, nil, now)
			prof.FiveHToMonthly = &band
		}
	}

	return prof
}
