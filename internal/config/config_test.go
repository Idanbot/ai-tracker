package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHoursWindowContains(t *testing.T) {
	loc := time.UTC
	active := HoursWindow{StartHour: 9, EndHour: 24}
	cases := []struct {
		hour int
		want bool
	}{
		{0, false},
		{8, false},
		{9, true},
		{15, true},
		{23, true},
	}
	for _, tc := range cases {
		ts := time.Date(2026, 12, 20, tc.hour, 30, 0, 0, loc)
		if got := active.Contains(ts, loc); got != tc.want {
			t.Errorf("active.Contains(%02d:30) = %v, want %v", tc.hour, got, tc.want)
		}
	}

	wrap := HoursWindow{StartHour: 23, EndHour: 8}
	if !wrap.Contains(time.Date(2026, 12, 20, 23, 0, 0, 0, loc), loc) {
		t.Fatal("expected 23:00 inside wrap window")
	}
	if !wrap.Contains(time.Date(2026, 12, 20, 3, 0, 0, 0, loc), loc) {
		t.Fatal("expected 03:00 inside wrap window")
	}
	if wrap.Contains(time.Date(2026, 12, 20, 12, 0, 0, 0, loc), loc) {
		t.Fatal("expected 12:00 outside wrap window")
	}
}

func TestLoadEnvOverridesAndValidation(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	content := `
timezone: UTC
polling:
  interval_minutes: 60
  jitter_min_minutes: 1
  jitter_max_minutes: 13
providers:
  codex:
    enabled: true
    monthly_price_usd: 20
    billing_reset_day: 5
    has_5h_limit_override: auto
  claude:
    enabled: false
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TZ", "America/New_York")
	t.Setenv("ENABLED_PROVIDERS", "codex,claude")
	t.Setenv("HUB_INGEST_TOKEN", "secret-token")

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Timezone != "America/New_York" {
		t.Fatalf("got tz %q", cfg.Timezone)
	}
	if !cfg.Providers["claude"].Enabled || !cfg.Providers["codex"].Enabled {
		t.Fatalf("expected codex and claude enabled: %+v", cfg.Providers)
	}
	if cfg.IngestToken != "secret-token" {
		t.Fatalf("expected ingest token override")
	}
	if p := cfg.LookupPrice("codex", "gpt-6.1-terra-fast"); p.InputPer1M != 1.25 {
		t.Fatalf("expected prefix match price 1.25, got %+v", p)
	}
	if p := cfg.LookupPrice("codex", "unknown-future-model"); p.Model != "default" {
		t.Fatalf("expected default fallback, got %+v", p)
	}
}

func TestApplyRuntimeSettingsPreservesSecrets(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Telegram.BotToken = "real-secret-token"
	cfg.Telegram.ChatID = "12345"

	rs := cfg.ToRuntimeSettings()
	if rs.Telegram.BotToken != "" {
		t.Fatal("expected BotToken redacted from RuntimeSettings")
	}
	rs.Alerts.Warn5hPct = 82
	rs.Telegram.Enabled = true
	if err := cfg.ApplyRuntimeSettings(rs); err != nil {
		t.Fatalf("ApplyRuntimeSettings failed: %v", err)
	}
	if cfg.Telegram.BotToken != "real-secret-token" {
		t.Fatal("expected BotToken preserved")
	}
	if cfg.Alerts.Warn5hPct != 82 {
		t.Fatalf("expected Warn5hPct updated, got %v", cfg.Alerts.Warn5hPct)
	}
}

func TestInvalidJitterFailsValidation(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Polling.JitterMinMinutes = 10
	cfg.Polling.JitterMaxMinutes = 5
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation error for jitter max < min")
	}
}

func TestApplyRuntimeSettingsJSONUpgradeAndPersistence(t *testing.T) {
	// Simulate upgrading from an older DB snapshot missing morning_brief, new provider fields,
	// and saved before Telegram env vars were configured.
	cfg := DefaultConfig()
	cfg.Telegram.BotToken = "env-secret-token"
	cfg.Telegram.ChatID = "987654"
	cfg.Telegram.Enabled = true

	legacyJSON := `{
		"timezone": "America/New_York",
		"active_hours": {"start_hour": 0, "end_hour": 0},
		"telegram": {"enabled": false, "chat_id": ""},
		"alerts": {
			"warn_5h_pct": 80,
			"crit_5h_pct": 95
		},
		"providers": {
			"antigravity": {
				"enabled": true,
				"monthly_price_usd": 5.7
			},
			"opencode": {
				"enabled": true,
				"monthly_price_usd": 10
			}
		}
	}`

	if err := cfg.ApplyRuntimeSettingsJSON([]byte(legacyJSON), true); err != nil {
		t.Fatalf("startup restore failed: %v", err)
	}
	if cfg.Timezone != "America/New_York" {
		t.Fatalf("expected persisted timezone preserved, got %q", cfg.Timezone)
	}
	if cfg.ActiveHours.EndHour != 24 {
		t.Fatalf("expected invalid legacy active_hours {0,0} restored to default, got %+v", cfg.ActiveHours)
	}
	if cfg.Telegram.ChatID != "987654" || !cfg.Telegram.Enabled || cfg.Telegram.BotToken != "env-secret-token" {
		t.Fatalf("expected env telegram credentials preserved across empty legacy DB row, got %+v", cfg.Telegram)
	}
	if cfg.Alerts.Warn5hPct != 80 || cfg.Alerts.Crit5hPct != 95 {
		t.Fatalf("expected persisted thresholds preserved, got warn=%v crit=%v", cfg.Alerts.Warn5hPct, cfg.Alerts.Crit5hPct)
	}
	if !cfg.Alerts.EnableSpecialResetAlerts || !cfg.Alerts.MorningBrief.Enabled || cfg.Alerts.MorningBrief.Format != "executive" {
		t.Fatalf("expected newly added alert defaults preserved (format=executive), got %+v", cfg.Alerts)
	}
	for _, validFmt := range []string{"executive", "color_blocks", "cards", "detailed", "compact"} {
		if err := cfg.ApplyRuntimeSettingsJSON([]byte(`{"alerts":{"morning_brief":{"format":"`+validFmt+`"}}}`), false); err != nil {
			t.Fatalf("expected format %q valid, got err=%v", validFmt, err)
		}
		if cfg.Alerts.MorningBrief.Format != validFmt {
			t.Fatalf("expected format %q, got %q", validFmt, cfg.Alerts.MorningBrief.Format)
		}
	}
	if cfg.Providers["antigravity"].MonthlyPriceUSD != 5.7 || cfg.Providers["antigravity"].CLIBinary != "agy" || cfg.Providers["antigravity"].ReleasesURL == "" {
		t.Fatalf("expected provider metadata merged with persisted price, got %+v", cfg.Providers["antigravity"])
	}
	if cfg.Providers["opencode"].FiveHourSharePct != 20 || cfg.Providers["opencode"].WeeklySharePct != 50 {
		t.Fatalf("expected opencode default ratios preserved when omitted from legacy JSON, got %+v", cfg.Providers["opencode"])
	}

	// Strict PUT mode updates morning_brief.format = "detailed" and rejects invalid input.
	putJSON := `{"alerts":{"morning_brief":{"format":"detailed","silent":false}}}`
	if err := cfg.ApplyRuntimeSettingsJSON([]byte(putJSON), false); err != nil {
		t.Fatalf("PUT morning_brief format detailed failed: %v", err)
	}
	if cfg.Alerts.MorningBrief.Format != "detailed" || cfg.Alerts.MorningBrief.Silent {
		t.Fatalf("expected detailed non-silent morning brief, got %+v", cfg.Alerts.MorningBrief)
	}
	if cfg.Clone().Alerts.MorningBrief.Providers == nil {
		t.Fatal("expected Clone() to keep MorningBrief.Providers non-nil")
	}

	badJSON := `{"alerts":{"morning_brief":{"format":"bogus"}}}`
	if err := cfg.ApplyRuntimeSettingsJSON([]byte(badJSON), false); err == nil {
		t.Fatal("expected strict PUT validation error for bogus morning_brief.format")
	}
}
