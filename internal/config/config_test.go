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
