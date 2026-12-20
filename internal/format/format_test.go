package format

import (
	"math"
	"testing"
	"time"
)

func TestFormatCompactBoundaries(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{0, "0"},
		{math.NaN(), "0"},
		{math.Inf(1), "0"},
		{999, "999"},
		{1000, "1.0K"},
		{12_345, "12.3K"},
		{999_950, "1.00M"},
		{1_000_000, "1.00M"},
		{128_400_000, "128.4M"},
		{999_999_999, "1.00B"},
		{1_000_000_000, "1.00B"},
		{9_727_270_017, "9.73B"},
		{999_999_999_999, "1.00T"},
		{1_000_000_000_000, "1.00T"},
		{2_500_000_000_000_000, "2.50P"},
		{-1500, "-1.5K"},
	}
	for _, tc := range cases {
		if got := FormatCompact(tc.in); got != tc.want {
			t.Errorf("FormatCompact(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFormatHelpers(t *testing.T) {
	if got := FormatUSD(12.345); got != "$12.35" {
		t.Fatalf("FormatUSD(12.345) = %q", got)
	}
	if got := FormatUSD(15_400); got != "$15.4K" {
		t.Fatalf("FormatUSD(15400) = %q", got)
	}
	if got := FormatUSD(-4.5); got != "-$4.50" {
		t.Fatalf("FormatUSD(-4.5) = %q", got)
	}
	if got := FormatPct(125); got != "100.0%" {
		t.Fatalf("FormatPct(125) = %q", got)
	}
	if got := FormatPct(-3); got != "0.0%" {
		t.Fatalf("FormatPct(-3) = %q", got)
	}
	if got := FormatDurationShort(52 * time.Hour); got != "2d 4h" {
		t.Fatalf("FormatDurationShort(52h) = %q", got)
	}
	if got := FormatDurationShort(3*time.Hour + 15*time.Minute); got != "3h 15m" {
		t.Fatalf("FormatDurationShort(3h15m) = %q", got)
	}
	if got := FormatDurationShort(12 * time.Minute); got != "12m" {
		t.Fatalf("FormatDurationShort(12m) = %q", got)
	}
}
