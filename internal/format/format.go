package format

import (
	"fmt"
	"math"
	"strings"
	"time"
)

var compactUnits = []string{"", "K", "M", "B", "T", "P", "E"}

// FormatCompact formats a numeric count with SI-style suffixes (K, M, B, T, P, E)
// and promotes across thresholds so 1000M renders as 1.00B and 1000B renders as 1.00T.
func FormatCompact(n float64) string {
	if math.IsNaN(n) || math.IsInf(n, 0) || n == 0 {
		return "0"
	}
	neg := n < 0
	abs := math.Abs(n)
	if abs < 1000 {
		s := fmt.Sprintf("%.0f", math.Round(abs))
		if neg && s != "0" {
			return "-" + s
		}
		return s
	}

	unitIdx := 0
	val := abs
	for val >= 1000 && unitIdx < len(compactUnits)-1 {
		val /= 1000
		unitIdx++
	}
	decimals := 2
	if unitIdx == 1 {
		decimals = 1
	} else if val >= 100 {
		decimals = 1
	}

	// Guard rounding rollover (e.g., 999.999M rounding to 1000.0M -> 1.00B).
	factor := math.Pow(10, float64(decimals))
	rounded := math.Round(val*factor) / factor
	if rounded >= 1000 && unitIdx < len(compactUnits)-1 {
		val = rounded / 1000
		unitIdx++
		decimals = 2
	}

	out := fmt.Sprintf("%.*f%s", decimals, val, compactUnits[unitIdx])
	if neg {
		return "-" + out
	}
	return out
}

// FormatUSD formats a dollar amount with compact suffixes when >= $10,000.
func FormatUSD(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "$0.00"
	}
	if math.Abs(v) >= 10_000 {
		if v < 0 {
			return "-$" + FormatCompact(-v)
		}
		return "$" + FormatCompact(v)
	}
	if v < 0 {
		return fmt.Sprintf("-$%.2f", -v)
	}
	return fmt.Sprintf("$%.2f", v)
}

// FormatPct clamps a percentage into [0, 100] and formats with 1 decimal place.
func FormatPct(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0.0%"
	}
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	return fmt.Sprintf("%.1f%%", v)
}

// FormatDurationShort formats a duration concisely (e.g., "2d 4h", "3h 15m", "12m").
func FormatDurationShort(d time.Duration) string {
	if d <= 0 {
		return "0m"
	}
	totalMins := int64(d.Minutes())
	days := totalMins / (60 * 24)
	hours := (totalMins % (60 * 24)) / 60
	mins := totalMins % 60
	parts := make([]string, 0, 2)
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 && len(parts) < 2 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if len(parts) == 0 || (days == 0 && mins > 0) {
		parts = append(parts, fmt.Sprintf("%dm", mins))
	}
	return strings.Join(parts, " ")
}
