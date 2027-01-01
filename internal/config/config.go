package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config represents the full runtime configuration for ai-tracker-hub.
type Config struct {
	Timezone         string                  `yaml:"timezone" json:"timezone"`
	HubHostID        string                  `yaml:"hub_host_id" json:"hub_host_id,omitempty"`
	Listen           string                  `yaml:"listen" json:"listen"`
	DBPath           string                  `yaml:"db_path" json:"db_path"`
	WebDir           string                  `yaml:"web_dir" json:"web_dir"`
	IngestToken      string                  `yaml:"ingest_token" json:"-"`
	OpenCodeGoAPIKey string                  `yaml:"opencode_go_api_key" json:"-"`
	OpenCodeUsageURL string                  `yaml:"opencode_usage_url" json:"-"`
	PrometheusURL    string                  `yaml:"prometheus_url" json:"-"`
	AnalyticsURL     string                  `yaml:"analytics_url" json:"-"`
	ActiveHours      HoursWindow             `yaml:"active_hours" json:"active_hours"`
	QuietHours       HoursWindow             `yaml:"quiet_hours" json:"quiet_hours"`
	Polling          PollingConfig           `yaml:"polling" json:"polling"`
	Hermes           HermesConfig            `yaml:"hermes" json:"hermes"`
	Telegram         TelegramConfig          `yaml:"telegram" json:"telegram"`
	Alerts           AlertsConfig            `yaml:"alerts" json:"alerts"`
	Providers        map[string]ProviderConf `yaml:"providers" json:"providers"`
	Pricing          []ModelPrice            `yaml:"model_pricing" json:"model_pricing"`
}

// HoursWindow defines a daily hour range [StartHour, EndHour) in Config.Timezone.
// EndHour may be 24 to represent midnight (00:00 of the next day).
type HoursWindow struct {
	StartHour int `yaml:"start_hour" json:"start_hour"`
	EndHour   int `yaml:"end_hour" json:"end_hour"`
}

// Contains reports whether t falls within the hours window in loc.
// Supports wrap-around windows (e.g., 22 -> 07).
func (w HoursWindow) Contains(t time.Time, loc *time.Location) bool {
	if loc == nil {
		loc = time.UTC
	}
	lt := t.In(loc)
	h := lt.Hour()
	start := w.StartHour
	end := w.EndHour
	if start == end {
		return false
	}
	if start < end {
		if end == 24 {
			return h >= start && h < 24
		}
		return h >= start && h < end
	}
	// Wraps past midnight, e.g., 23 -> 8.
	return h >= start || h < end
}

// PollingConfig configures official CLI polling cadence, jitter, and update checks.
type PollingConfig struct {
	IntervalMinutes           int  `yaml:"interval_minutes" json:"interval_minutes"`
	JitterMinMinutes          int  `yaml:"jitter_min_minutes" json:"jitter_min_minutes"`
	JitterMaxMinutes          int  `yaml:"jitter_max_minutes" json:"jitter_max_minutes"`
	WakingHoursOnly           bool `yaml:"waking_hours_only" json:"waking_hours_only"`
	PostResetDelayMinMinutes  int  `yaml:"post_reset_delay_min_minutes" json:"post_reset_delay_min_minutes"`
	PostResetDelayMaxMinutes  int  `yaml:"post_reset_delay_max_minutes" json:"post_reset_delay_max_minutes"`
	VersionCheckIntervalHours int  `yaml:"version_check_interval_hours" json:"version_check_interval_hours"`
}

// HermesConfig controls local read-only polling of Hermes Agent's state.db.
type HermesConfig struct {
	Enabled             bool     `yaml:"enabled" json:"enabled"`
	DataDir             string   `yaml:"data_dir" json:"data_dir"`
	PollIntervalSeconds int      `yaml:"poll_interval_seconds" json:"poll_interval_seconds"`
	ProviderFilter      []string `yaml:"provider_filter" json:"provider_filter"`
}

// TelegramConfig holds outbound-only Telegram bot settings.
type TelegramConfig struct {
	Enabled    bool   `yaml:"enabled" json:"enabled"`
	BotToken   string `yaml:"bot_token" json:"-"`
	ChatID     string `yaml:"chat_id" json:"chat_id"`
	APIBaseURL string `yaml:"api_base_url" json:"api_base_url"`
}

// MorningBriefConfig controls the configurable start-of-active-hours / morning Telegram status summary.
type MorningBriefConfig struct {
	Enabled             bool     `yaml:"enabled" json:"enabled"`
	ScheduleMode        string   `yaml:"schedule_mode" json:"schedule_mode"` // quiet_end | custom_time
	CustomTime          string   `yaml:"custom_time" json:"custom_time"`     // HH:MM in Config.Timezone
	DelayMinutes        int      `yaml:"delay_minutes" json:"delay_minutes"` // 0..180 after quiet_end or custom_time
	Format              string   `yaml:"format" json:"format"`               // executive | color_blocks | cards | detailed | compact
	Silent              bool     `yaml:"silent" json:"silent"`
	MergeOvernight      bool     `yaml:"merge_overnight_alerts" json:"merge_overnight_alerts"`
	HideInactiveBuckets bool     `yaml:"hide_inactive_buckets" json:"hide_inactive_buckets"`
	Include5h           bool     `yaml:"include_5h" json:"include_5h"`
	IncludeWeeklyPlan   bool     `yaml:"include_weekly_plan" json:"include_weekly_plan"`
	IncludeMonthlyPlan  bool     `yaml:"include_monthly_plan" json:"include_monthly_plan"`
	IncludeWorkHours    bool     `yaml:"include_work_hours" json:"include_work_hours"`
	Providers           []string `yaml:"providers" json:"providers"` // empty = all enabled providers
}

// AlertsConfig holds thresholds and rule toggles.
type AlertsConfig struct {
	Warn5hPct                     float64            `yaml:"warn_5h_pct" json:"warn_5h_pct"`
	Crit5hPct                     float64            `yaml:"crit_5h_pct" json:"crit_5h_pct"`
	WarnWeeklyPct                 float64            `yaml:"warn_weekly_pct" json:"warn_weekly_pct"`
	WeeklyUnderuseLeadHours       int                `yaml:"weekly_underuse_lead_hours" json:"weekly_underuse_lead_hours"`
	WeeklyUnderuseMinRemainingPct float64            `yaml:"weekly_underuse_min_remaining_pct" json:"weekly_underuse_min_remaining_pct"`
	WeeklyTargetRemainingPct      float64            `yaml:"weekly_target_remaining_pct" json:"weekly_target_remaining_pct"`
	EnableWeeklyMonthlyReset      bool               `yaml:"enable_weekly_monthly_reset_alerts" json:"enable_weekly_monthly_reset_alerts"`
	EnableSpecialResetAlerts      bool               `yaml:"enable_special_reset_alerts" json:"enable_special_reset_alerts"`
	Enable5hReset                 bool               `yaml:"enable_5h_reset_alerts" json:"enable_5h_reset_alerts"`
	EnableStartClockNudge         bool               `yaml:"enable_start_clock_nudge" json:"enable_start_clock_nudge"`
	EnableCLIUpdateAlerts         bool               `yaml:"enable_cli_update_alerts" json:"enable_cli_update_alerts"`
	EnableDailyMorningBrief       bool               `yaml:"enable_daily_morning_brief" json:"enable_daily_morning_brief"`
	SameRuleCooldownMinutes       int                `yaml:"same_rule_cooldown_minutes" json:"same_rule_cooldown_minutes"`
	ResetGroupWindowMinutes       int                `yaml:"reset_group_window_minutes" json:"reset_group_window_minutes"`
	BatchWindowSeconds            int                `yaml:"batch_window_seconds" json:"batch_window_seconds"`
	FastUnblockThresholdPct       float64            `yaml:"fast_unblock_threshold_pct" json:"fast_unblock_threshold_pct"`
	Idle5hThresholdPct            float64            `yaml:"idle_5h_threshold_pct" json:"idle_5h_threshold_pct"`
	IdleStreakResets              int                `yaml:"idle_streak_resets" json:"idle_streak_resets"`
	SilentInfoNotifications       bool               `yaml:"silent_info_notifications" json:"silent_info_notifications"`
	MorningBrief                  MorningBriefConfig `yaml:"morning_brief" json:"morning_brief"`
}

// ProviderConf holds configuration for a single AI provider subscription.
type ProviderConf struct {
	Enabled             bool    `yaml:"enabled" json:"enabled"`
	DisplayName         string  `yaml:"display_name" json:"display_name"`
	PlanName            string  `yaml:"plan_name" json:"plan_name"`
	MonthlyPriceUSD     float64 `yaml:"monthly_price_usd" json:"monthly_price_usd"`
	BillingResetDay     int     `yaml:"billing_reset_day" json:"billing_reset_day"`
	Has5hLimitOverride  string  `yaml:"has_5h_limit_override" json:"has_5h_limit_override"` // auto | true | false
	CLIBinary           string  `yaml:"cli_binary" json:"cli_binary"`
	NPMPackage          string  `yaml:"npm_package" json:"npm_package,omitempty"`
	ReleasesURL         string  `yaml:"releases_url" json:"releases_url,omitempty"`
	PollIntervalMinutes int     `yaml:"poll_interval_minutes,omitempty" json:"poll_interval_minutes,omitempty"`
	FiveHourSharePct    float64 `yaml:"five_hour_share_pct" json:"five_hour_share_pct,omitempty"`
	WeeklySharePct      float64 `yaml:"weekly_share_pct" json:"weekly_share_pct,omitempty"`
	MuteAlerts          bool    `yaml:"mute_alerts,omitempty" json:"mute_alerts,omitempty"`
	Mute5hAlerts        bool    `yaml:"mute_5h_alerts,omitempty" json:"mute_5h_alerts,omitempty"`
}

// ModelPrice holds public API list pricing in USD per 1M tokens.
type ModelPrice struct {
	Provider         string  `yaml:"provider" json:"provider"`
	Model            string  `yaml:"model" json:"model"`
	InputPer1M       float64 `yaml:"input_per_1m" json:"input_per_1m"`
	CachedInputPer1M float64 `yaml:"cached_input_per_1m" json:"cached_input_per_1m"`
	OutputPer1M      float64 `yaml:"output_per_1m" json:"output_per_1m"`
	ReasoningPer1M   float64 `yaml:"reasoning_per_1m" json:"reasoning_per_1m"`
}

// DefaultConfig returns sensible defaults with UTC timezone and zero PII.
func DefaultConfig() *Config {
	return &Config{
		Timezone:         "UTC",
		Listen:           ":8080",
		DBPath:           "./data/ai-tracker.db",
		WebDir:           "./web/build",
		OpenCodeUsageURL: "https://opencode.ai/zen/go/v1/usage",
		PrometheusURL:    "http://prometheus:9090",
		ActiveHours:      HoursWindow{StartHour: 9, EndHour: 24},
		QuietHours:       HoursWindow{StartHour: 0, EndHour: 9},
		Polling: PollingConfig{
			IntervalMinutes:           60,
			JitterMinMinutes:          1,
			JitterMaxMinutes:          13,
			WakingHoursOnly:           true,
			PostResetDelayMinMinutes:  2,
			PostResetDelayMaxMinutes:  5,
			VersionCheckIntervalHours: 24,
		},
		Hermes: HermesConfig{
			Enabled:             true,
			DataDir:             "/mnt/hermes",
			PollIntervalSeconds: 60,
			ProviderFilter:      []string{"opencode-go", "opencode"},
		},
		Telegram: TelegramConfig{
			Enabled:    false,
			APIBaseURL: "https://api.telegram.org",
		},
		Alerts: AlertsConfig{
			Warn5hPct:                     75,
			Crit5hPct:                     90,
			WarnWeeklyPct:                 80,
			WeeklyUnderuseLeadHours:       48,
			WeeklyUnderuseMinRemainingPct: 25,
			WeeklyTargetRemainingPct:      5,
			EnableWeeklyMonthlyReset:      true,
			EnableSpecialResetAlerts:      true,
			Enable5hReset:                 true,
			EnableStartClockNudge:         true,
			EnableCLIUpdateAlerts:         true,
			EnableDailyMorningBrief:       true,
			SameRuleCooldownMinutes:       120,
			ResetGroupWindowMinutes:       45,
			BatchWindowSeconds:            60,
			FastUnblockThresholdPct:       90,
			Idle5hThresholdPct:            5,
			IdleStreakResets:              2,
			SilentInfoNotifications:       true,
			MorningBrief: MorningBriefConfig{
				Enabled:             true,
				ScheduleMode:        "quiet_end",
				CustomTime:          "09:00",
				DelayMinutes:        0,
				Format:              "executive",
				Silent:              true,
				MergeOvernight:      true,
				HideInactiveBuckets: true,
				Include5h:           true,
				IncludeWeeklyPlan:   true,
				IncludeMonthlyPlan:  true,
				IncludeWorkHours:    true,
				Providers:           []string{},
			},
		},
		Providers: map[string]ProviderConf{
			"codex": {
				Enabled:            true,
				DisplayName:        "Codex Plus",
				PlanName:           "Plus",
				MonthlyPriceUSD:    20,
				BillingResetDay:    1,
				Has5hLimitOverride: "auto",
				CLIBinary:          "codex",
				NPMPackage:         "@openai/codex",
			},
			"antigravity": {
				Enabled:            true,
				DisplayName:        "Google AI Pro",
				PlanName:           "Pro",
				MonthlyPriceUSD:    20,
				BillingResetDay:    1,
				Has5hLimitOverride: "auto",
				CLIBinary:          "agy",
				ReleasesURL:        "https://antigravity.google/api/releases.json",
			},
			"opencode": {
				Enabled:            true,
				DisplayName:        "OpenCode Go",
				PlanName:           "Go",
				MonthlyPriceUSD:    10,
				BillingResetDay:    1,
				Has5hLimitOverride: "true",
				CLIBinary:          "opencode",
				NPMPackage:         "opencode-ai",
				FiveHourSharePct:   20,
				WeeklySharePct:     50,
			},
			"claude": {
				Enabled:            false,
				DisplayName:        "Claude",
				PlanName:           "Pro",
				MonthlyPriceUSD:    20,
				BillingResetDay:    1,
				Has5hLimitOverride: "auto",
				CLIBinary:          "claude",
				NPMPackage:         "@anthropic-ai/claude-code",
			},
		},
		Pricing: []ModelPrice{
			{Provider: "codex", Model: "gpt-6.3-astra", InputPer1M: 2.5, CachedInputPer1M: 0.25, OutputPer1M: 15.0, ReasoningPer1M: 15.0},
			{Provider: "codex", Model: "gpt-6.2-sol", InputPer1M: 1.75, CachedInputPer1M: 0.175, OutputPer1M: 12.0, ReasoningPer1M: 12.0},
			{Provider: "codex", Model: "gpt-6.1-terra", InputPer1M: 1.25, CachedInputPer1M: 0.125, OutputPer1M: 10.0, ReasoningPer1M: 10.0},
			{Provider: "codex", Model: "gpt-6-luna", InputPer1M: 0.5, CachedInputPer1M: 0.05, OutputPer1M: 3.5, ReasoningPer1M: 3.5},
			{Provider: "codex", Model: "default", InputPer1M: 1.5, CachedInputPer1M: 0.15, OutputPer1M: 10.0, ReasoningPer1M: 10.0},
			{Provider: "antigravity", Model: "gemini-4-neon", InputPer1M: 2.5, CachedInputPer1M: 0.25, OutputPer1M: 15.0, ReasoningPer1M: 15.0},
			{Provider: "antigravity", Model: "gemini-4-carbon", InputPer1M: 1.25, CachedInputPer1M: 0.125, OutputPer1M: 10.0, ReasoningPer1M: 10.0},
			{Provider: "antigravity", Model: "gemini-4-hydrogen", InputPer1M: 0.3, CachedInputPer1M: 0.03, OutputPer1M: 2.5, ReasoningPer1M: 2.5},
			{Provider: "antigravity", Model: "default", InputPer1M: 1.25, CachedInputPer1M: 0.125, OutputPer1M: 10.0, ReasoningPer1M: 10.0},
			{Provider: "opencode", Model: "default", InputPer1M: 0.5, CachedInputPer1M: 0.1, OutputPer1M: 2.0, ReasoningPer1M: 2.0},
			{Provider: "claude", Model: "claude-5.5-opus", InputPer1M: 15.0, CachedInputPer1M: 1.5, OutputPer1M: 75.0, ReasoningPer1M: 75.0},
			{Provider: "claude", Model: "claude-5.5-sonnet", InputPer1M: 3.0, CachedInputPer1M: 0.3, OutputPer1M: 15.0, ReasoningPer1M: 15.0},
			{Provider: "claude", Model: "claude-5.2-fable", InputPer1M: 2.0, CachedInputPer1M: 0.2, OutputPer1M: 10.0, ReasoningPer1M: 10.0},
			{Provider: "claude", Model: "default", InputPer1M: 3.0, CachedInputPer1M: 0.3, OutputPer1M: 15.0, ReasoningPer1M: 15.0},
		},
	}
}

// Load reads a YAML file (if path is non-empty and exists) and applies environment overrides.
func Load(path string) (*Config, error) {
	cfg := DefaultConfig()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				return nil, fmt.Errorf("read config %s: %w", path, err)
			}
		} else {
			if err := yaml.Unmarshal(raw, cfg); err != nil {
				return nil, fmt.Errorf("parse config %s: %w", path, err)
			}
		}
	}
	cfg.ApplyEnv()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ApplyEnv overlays environment variables onto the config.
func (c *Config) ApplyEnv() {
	if v := strings.TrimSpace(os.Getenv("TZ")); v != "" {
		c.Timezone = v
	}
	if v := strings.TrimSpace(os.Getenv("AI_TRACKER_HUB_HOST_ID")); v != "" {
		c.HubHostID = v
	}
	if v := strings.TrimSpace(os.Getenv("AI_TRACKER_LISTEN")); v != "" {
		c.Listen = v
	}
	if v := strings.TrimSpace(os.Getenv("AI_TRACKER_DB_PATH")); v != "" {
		c.DBPath = v
	}
	if v := strings.TrimSpace(os.Getenv("AI_TRACKER_WEB_DIR")); v != "" {
		c.WebDir = v
	}
	if v := strings.TrimSpace(os.Getenv("HUB_INGEST_TOKEN")); v != "" {
		c.IngestToken = v
	}
	if v := strings.TrimSpace(os.Getenv("OPENCODE_GO_API_KEY")); v != "" {
		c.OpenCodeGoAPIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("OPENCODE_USAGE_URL")); v != "" {
		c.OpenCodeUsageURL = v
	}
	if v := strings.TrimSpace(os.Getenv("PROMETHEUS_URL")); v != "" {
		c.PrometheusURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv("ANALYTICS_URL")); v != "" {
		c.AnalyticsURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")); v != "" {
		c.Telegram.BotToken = v
		c.Telegram.Enabled = true
	}
	if v := strings.TrimSpace(os.Getenv("TELEGRAM_CHAT_ID")); v != "" {
		c.Telegram.ChatID = v
	}
	if v := strings.TrimSpace(os.Getenv("HERMES_DATA_DIR")); v != "" {
		c.Hermes.DataDir = v
	}
	if v := strings.TrimSpace(os.Getenv("ENABLED_PROVIDERS")); v != "" {
		set := make(map[string]bool)
		for _, p := range strings.Split(v, ",") {
			p = strings.ToLower(strings.TrimSpace(p))
			if p != "" {
				set[p] = true
			}
		}
		for name, pc := range c.Providers {
			pc.Enabled = set[name]
			c.Providers[name] = pc
		}
	}
	if v := strings.TrimSpace(os.Getenv("POLL_JITTER_MIN")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Polling.JitterMinMinutes = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("POLL_JITTER_MAX")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Polling.JitterMaxMinutes = n
		}
	}
}

// Validate checks bounds and parses timezone.
func (c *Config) Validate() error {
	if c.Timezone == "" {
		c.Timezone = "UTC"
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return fmt.Errorf("invalid timezone %q: %w", c.Timezone, err)
	}
	if c.ActiveHours.StartHour < 0 || c.ActiveHours.StartHour > 23 || c.ActiveHours.EndHour < 1 || c.ActiveHours.EndHour > 24 {
		return fmt.Errorf("invalid active_hours: %d-%d", c.ActiveHours.StartHour, c.ActiveHours.EndHour)
	}
	if c.QuietHours.StartHour < 0 || c.QuietHours.StartHour > 23 || c.QuietHours.EndHour < 0 || c.QuietHours.EndHour > 24 {
		return fmt.Errorf("invalid quiet_hours: %d-%d", c.QuietHours.StartHour, c.QuietHours.EndHour)
	}
	if c.Polling.IntervalMinutes <= 0 {
		c.Polling.IntervalMinutes = 60
	}
	if c.Polling.IntervalMinutes < 5 || c.Polling.IntervalMinutes > 1440 {
		return fmt.Errorf("polling.interval_minutes (%d) must be between 5 and 1440", c.Polling.IntervalMinutes)
	}
	if c.Polling.JitterMinMinutes < 0 {
		return fmt.Errorf("jitter_min_minutes must be >= 0")
	}
	if c.Polling.JitterMaxMinutes < c.Polling.JitterMinMinutes {
		return fmt.Errorf("jitter_max_minutes (%d) must be >= jitter_min_minutes (%d)", c.Polling.JitterMaxMinutes, c.Polling.JitterMinMinutes)
	}
	if c.Polling.PostResetDelayMinMinutes < 0 || c.Polling.PostResetDelayMaxMinutes < c.Polling.PostResetDelayMinMinutes {
		return fmt.Errorf("invalid post_reset_delay range: %d-%d", c.Polling.PostResetDelayMinMinutes, c.Polling.PostResetDelayMaxMinutes)
	}
	if c.Polling.VersionCheckIntervalHours <= 0 {
		c.Polling.VersionCheckIntervalHours = 24
	}
	if c.Alerts.SameRuleCooldownMinutes < 0 || c.Alerts.SameRuleCooldownMinutes > 1440 {
		return fmt.Errorf("alerts.same_rule_cooldown_minutes (%d) must be between 0 and 1440", c.Alerts.SameRuleCooldownMinutes)
	}
	if c.Alerts.ResetGroupWindowMinutes < 0 || c.Alerts.ResetGroupWindowMinutes > 240 {
		return fmt.Errorf("alerts.reset_group_window_minutes (%d) must be between 0 and 240", c.Alerts.ResetGroupWindowMinutes)
	}
	if c.Alerts.BatchWindowSeconds < 0 || c.Alerts.BatchWindowSeconds > 600 {
		return fmt.Errorf("alerts.batch_window_seconds (%d) must be between 0 and 600", c.Alerts.BatchWindowSeconds)
	}
	if c.Alerts.FastUnblockThresholdPct < 0 || c.Alerts.FastUnblockThresholdPct > 100 {
		return fmt.Errorf("alerts.fast_unblock_threshold_pct (%.1f) must be between 0 and 100", c.Alerts.FastUnblockThresholdPct)
	}
	if c.Alerts.Idle5hThresholdPct < 0 || c.Alerts.Idle5hThresholdPct > 50 {
		return fmt.Errorf("alerts.idle_5h_threshold_pct (%.1f) must be between 0 and 50", c.Alerts.Idle5hThresholdPct)
	}
	if c.Alerts.IdleStreakResets == 0 {
		c.Alerts.IdleStreakResets = 2
	} else if c.Alerts.IdleStreakResets < 1 || c.Alerts.IdleStreakResets > 20 {
		return fmt.Errorf("alerts.idle_streak_resets (%d) must be between 1 and 20", c.Alerts.IdleStreakResets)
	}
	if err := c.Alerts.MorningBrief.Validate(); err != nil {
		return err
	}
	c.Alerts.EnableDailyMorningBrief = c.Alerts.MorningBrief.Enabled
	if c.Telegram.APIBaseURL == "" {
		c.Telegram.APIBaseURL = "https://api.telegram.org"
	}
	for name, p := range c.Providers {
		if p.BillingResetDay < 1 || p.BillingResetDay > 28 {
			p.BillingResetDay = 1
		}
		if p.PollIntervalMinutes != 0 && (p.PollIntervalMinutes < 5 || p.PollIntervalMinutes > 1440) {
			return fmt.Errorf("provider %s poll_interval_minutes (%d) must be 0 or between 5 and 1440", name, p.PollIntervalMinutes)
		}
		if p.FiveHourSharePct < 0 || p.FiveHourSharePct > 100 {
			return fmt.Errorf("provider %s five_hour_share_pct (%.1f) must be between 0 and 100", name, p.FiveHourSharePct)
		}
		if p.WeeklySharePct < 0 || p.WeeklySharePct > 100 {
			return fmt.Errorf("provider %s weekly_share_pct (%.1f) must be between 0 and 100", name, p.WeeklySharePct)
		}
		switch strings.ToLower(p.Has5hLimitOverride) {
		case "", "auto":
			p.Has5hLimitOverride = "auto"
		case "true", "false":
			p.Has5hLimitOverride = strings.ToLower(p.Has5hLimitOverride)
		default:
			return fmt.Errorf("provider %s has invalid has_5h_limit_override %q", name, p.Has5hLimitOverride)
		}
		c.Providers[name] = p
	}
	return nil
}

// EffectiveHubHostID returns a human-readable machine identifier for the hub host
// (AI_TRACKER_HUB_HOST_ID / hub_host_id, falling back to os.Hostname() or "homelab-hub").
func (c *Config) EffectiveHubHostID() string {
	if c != nil && strings.TrimSpace(c.HubHostID) != "" {
		return strings.TrimSpace(c.HubHostID)
	}
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return strings.TrimSpace(h)
	}
	return "homelab-hub"
}

// Location returns the loaded *time.Location (falls back to UTC).
func (c *Config) Location() *time.Location {
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// LookupPrice finds the best matching list price for (provider, model).
// Checks exact match, case-insensitive prefix match, provider "default", then a zero fallback.
func (c *Config) LookupPrice(provider, model string) ModelPrice {
	prov := strings.ToLower(strings.TrimSpace(provider))
	mod := strings.ToLower(strings.TrimSpace(model))
	var providerDefault *ModelPrice
	for i := range c.Pricing {
		p := &c.Pricing[i]
		if strings.ToLower(p.Provider) != prov {
			continue
		}
		pm := strings.ToLower(p.Model)
		if pm == mod {
			return *p
		}
		if pm == "default" {
			providerDefault = p
		}
	}
	for i := range c.Pricing {
		p := &c.Pricing[i]
		if strings.ToLower(p.Provider) != prov {
			continue
		}
		pm := strings.ToLower(p.Model)
		if pm != "default" && strings.HasPrefix(mod, pm) {
			return *p
		}
	}
	if providerDefault != nil {
		return *providerDefault
	}
	return ModelPrice{Provider: provider, Model: model}
}

func cloneStringSlice(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

// Clone returns a deep copy of the Config.
func (c *Config) Clone() *Config {
	out := *c
	out.Hermes.ProviderFilter = cloneStringSlice(c.Hermes.ProviderFilter)
	out.Alerts.MorningBrief.Providers = cloneStringSlice(c.Alerts.MorningBrief.Providers)
	out.Providers = make(map[string]ProviderConf, len(c.Providers))
	for k, v := range c.Providers {
		out.Providers[k] = v
	}
	out.Pricing = append([]ModelPrice(nil), c.Pricing...)
	return &out
}

// Validate normalizes defaults and checks bounds on MorningBriefConfig.
func (m *MorningBriefConfig) Validate() error {
	mode := strings.ToLower(strings.TrimSpace(m.ScheduleMode))
	if mode == "" {
		mode = "quiet_end"
	}
	if mode != "quiet_end" && mode != "custom_time" {
		return fmt.Errorf("alerts.morning_brief.schedule_mode %q must be quiet_end or custom_time", m.ScheduleMode)
	}
	m.ScheduleMode = mode

	ct := strings.TrimSpace(m.CustomTime)
	if ct == "" {
		ct = "09:00"
	}
	if len(ct) != 5 || ct[2] != ':' {
		return fmt.Errorf("alerts.morning_brief.custom_time %q must be HH:MM", m.CustomTime)
	}
	hh, errH := strconv.Atoi(ct[:2])
	mm, errM := strconv.Atoi(ct[3:])
	if errH != nil || errM != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return fmt.Errorf("alerts.morning_brief.custom_time %q must be valid 24h HH:MM", m.CustomTime)
	}
	m.CustomTime = ct

	if m.DelayMinutes < 0 || m.DelayMinutes > 180 {
		return fmt.Errorf("alerts.morning_brief.delay_minutes (%d) must be between 0 and 180", m.DelayMinutes)
	}

	fm := strings.ToLower(strings.TrimSpace(m.Format))
	if fm == "" {
		fm = "executive"
	}
	switch fm {
	case "executive", "color_blocks", "cards", "detailed", "compact":
	default:
		return fmt.Errorf("alerts.morning_brief.format %q must be executive, color_blocks, cards, detailed, or compact", m.Format)
	}
	m.Format = fm

	cleaned := make([]string, 0, len(m.Providers))
	seen := make(map[string]bool, len(m.Providers))
	for _, p := range m.Providers {
		key := strings.ToLower(strings.TrimSpace(p))
		if key != "" && !seen[key] {
			seen[key] = true
			cleaned = append(cleaned, key)
		}
	}
	m.Providers = cleaned
	return nil
}

// RuntimeSettings is the subset of Config editable via the Web UI and persisted in SQLite.
type RuntimeSettings struct {
	Timezone    string                  `json:"timezone"`
	ActiveHours HoursWindow             `json:"active_hours"`
	QuietHours  HoursWindow             `json:"quiet_hours"`
	Polling     PollingConfig           `json:"polling"`
	Telegram    TelegramConfig          `json:"telegram"`
	Alerts      AlertsConfig            `json:"alerts"`
	Providers   map[string]ProviderConf `json:"providers"`
	Pricing     []ModelPrice            `json:"model_pricing"`
}

// ToRuntimeSettings extracts the editable settings view (redacting BotToken).
func (c *Config) ToRuntimeSettings() RuntimeSettings {
	tg := c.Telegram
	tg.BotToken = ""
	alerts := c.Alerts
	alerts.MorningBrief.Providers = cloneStringSlice(alerts.MorningBrief.Providers)
	provs := make(map[string]ProviderConf, len(c.Providers))
	for k, v := range c.Providers {
		provs[k] = v
	}
	return RuntimeSettings{
		Timezone:    c.Timezone,
		ActiveHours: c.ActiveHours,
		QuietHours:  c.QuietHours,
		Polling:     c.Polling,
		Telegram:    tg,
		Alerts:      alerts,
		Providers:   provs,
		Pricing:     append([]ModelPrice(nil), c.Pricing...),
	}
}

func mergeProviderMetadata(base, incoming ProviderConf) ProviderConf {
	if incoming.DisplayName == "" {
		incoming.DisplayName = base.DisplayName
	}
	if incoming.PlanName == "" {
		incoming.PlanName = base.PlanName
	}
	if incoming.CLIBinary == "" {
		incoming.CLIBinary = base.CLIBinary
	}
	if incoming.NPMPackage == "" {
		incoming.NPMPackage = base.NPMPackage
	}
	if incoming.ReleasesURL == "" {
		incoming.ReleasesURL = base.ReleasesURL
	}
	if incoming.Has5hLimitOverride == "" {
		incoming.Has5hLimitOverride = base.Has5hLimitOverride
	}
	if incoming.BillingResetDay == 0 {
		incoming.BillingResetDay = base.BillingResetDay
	}
	return incoming
}

// ApplyRuntimeSettings overlays persisted/edited settings onto Config without clearing secrets.
func (c *Config) ApplyRuntimeSettings(rs RuntimeSettings) error {
	next := c.Clone()
	if rs.Timezone != "" {
		next.Timezone = rs.Timezone
	}
	next.ActiveHours = rs.ActiveHours
	next.QuietHours = rs.QuietHours
	next.Polling = rs.Polling
	next.Alerts = rs.Alerts
	next.Alerts.MorningBrief.Providers = cloneStringSlice(rs.Alerts.MorningBrief.Providers)
	next.Telegram.Enabled = rs.Telegram.Enabled
	next.Telegram.ChatID = rs.Telegram.ChatID
	if rs.Telegram.APIBaseURL != "" {
		next.Telegram.APIBaseURL = rs.Telegram.APIBaseURL
	}
	if len(rs.Providers) > 0 {
		for k, v := range rs.Providers {
			if base, ok := next.Providers[k]; ok {
				v = mergeProviderMetadata(base, v)
			}
			next.Providers[k] = v
		}
	}
	if len(rs.Pricing) > 0 {
		next.Pricing = append([]ModelPrice(nil), rs.Pricing...)
	}
	if err := next.Validate(); err != nil {
		return err
	}
	*c = *next
	return nil
}

// ApplyRuntimeSettingsJSON safely merges raw RuntimeSettings JSON onto Config while preserving
// defaults for newly added nested struct and per-provider fields across upgrades.
// When isStartupRestore is true, legacy invalid/zeroed fields fall back to base defaults and
// newly supplied environment Telegram credentials are not wiped by older empty persisted state.
func (c *Config) ApplyRuntimeSettingsJSON(raw []byte, isStartupRestore bool) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return fmt.Errorf("empty runtime settings JSON")
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &top); err != nil {
		return fmt.Errorf("invalid settings JSON: %w", err)
	}

	base := c.Clone()
	rs := base.ToRuntimeSettings()

	unmarshalSection := func(key string, dst any) error {
		v, ok := top[key]
		if !ok {
			return nil
		}
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return nil
		}
		return json.Unmarshal(v, dst)
	}

	if err := unmarshalSection("timezone", &rs.Timezone); err != nil {
		return fmt.Errorf("invalid timezone JSON: %w", err)
	}
	if err := unmarshalSection("active_hours", &rs.ActiveHours); err != nil {
		return fmt.Errorf("invalid active_hours JSON: %w", err)
	}
	if err := unmarshalSection("quiet_hours", &rs.QuietHours); err != nil {
		return fmt.Errorf("invalid quiet_hours JSON: %w", err)
	}
	if err := unmarshalSection("polling", &rs.Polling); err != nil {
		return fmt.Errorf("invalid polling JSON: %w", err)
	}
	if err := unmarshalSection("telegram", &rs.Telegram); err != nil {
		return fmt.Errorf("invalid telegram JSON: %w", err)
	}
	if err := unmarshalSection("alerts", &rs.Alerts); err != nil {
		return fmt.Errorf("invalid alerts JSON: %w", err)
	}
	if rawAlerts, ok := top["alerts"]; ok && !bytes.Equal(bytes.TrimSpace(rawAlerts), []byte("null")) {
		var alertMap map[string]json.RawMessage
		if err := json.Unmarshal(rawAlerts, &alertMap); err == nil {
			if rawMB, hasMB := alertMap["morning_brief"]; hasMB && bytes.Equal(bytes.TrimSpace(rawMB), []byte("null")) {
				rs.Alerts.MorningBrief = base.Alerts.MorningBrief
			}
		}
	}
	if rawProvs, ok := top["providers"]; ok && !bytes.Equal(bytes.TrimSpace(rawProvs), []byte("null")) {
		var provMap map[string]json.RawMessage
		if err := json.Unmarshal(rawProvs, &provMap); err != nil {
			return fmt.Errorf("invalid providers JSON: %w", err)
		}
		for k, praw := range provMap {
			if bytes.Equal(bytes.TrimSpace(praw), []byte("null")) {
				continue
			}
			cur := rs.Providers[k]
			if err := json.Unmarshal(praw, &cur); err != nil {
				return fmt.Errorf("invalid provider %q JSON: %w", k, err)
			}
			if baseProv, hadBase := base.Providers[k]; hadBase {
				cur = mergeProviderMetadata(baseProv, cur)
			}
			rs.Providers[k] = cur
		}
	}
	if err := unmarshalSection("model_pricing", &rs.Pricing); err != nil {
		return fmt.Errorf("invalid model_pricing JSON: %w", err)
	}

	if isStartupRestore {
		// Never let an older pre-Telegram DB snapshot overwrite newly configured env credentials.
		if strings.TrimSpace(rs.Telegram.ChatID) == "" && strings.TrimSpace(base.Telegram.ChatID) != "" {
			rs.Telegram.ChatID = base.Telegram.ChatID
			if base.Telegram.BotToken != "" && !rs.Telegram.Enabled {
				rs.Telegram.Enabled = base.Telegram.Enabled
			}
		}
		// Normalize legacy zero/invalid bounds gracefully on startup so one stale field
		// cannot cause all other persisted settings to be discarded.
		if rs.Timezone == "" {
			rs.Timezone = base.Timezone
		} else if _, err := time.LoadLocation(rs.Timezone); err != nil {
			rs.Timezone = base.Timezone
		}
		if rs.ActiveHours.StartHour < 0 || rs.ActiveHours.StartHour > 23 || rs.ActiveHours.EndHour < 1 || rs.ActiveHours.EndHour > 24 {
			rs.ActiveHours = base.ActiveHours
		}
		if rs.QuietHours.StartHour < 0 || rs.QuietHours.StartHour > 23 || rs.QuietHours.EndHour < 0 || rs.QuietHours.EndHour > 24 {
			rs.QuietHours = base.QuietHours
		}
		if rs.Polling.IntervalMinutes < 5 || rs.Polling.IntervalMinutes > 1440 {
			rs.Polling.IntervalMinutes = base.Polling.IntervalMinutes
		}
		if rs.Polling.JitterMinMinutes < 0 || rs.Polling.JitterMaxMinutes < rs.Polling.JitterMinMinutes {
			rs.Polling.JitterMinMinutes = base.Polling.JitterMinMinutes
			rs.Polling.JitterMaxMinutes = base.Polling.JitterMaxMinutes
		}
		if rs.Polling.PostResetDelayMinMinutes < 0 || rs.Polling.PostResetDelayMaxMinutes < rs.Polling.PostResetDelayMinMinutes {
			rs.Polling.PostResetDelayMinMinutes = base.Polling.PostResetDelayMinMinutes
			rs.Polling.PostResetDelayMaxMinutes = base.Polling.PostResetDelayMaxMinutes
		}
		if err := rs.Alerts.MorningBrief.Validate(); err != nil {
			rs.Alerts.MorningBrief = base.Alerts.MorningBrief
		}
	}

	return c.ApplyRuntimeSettings(rs)
}
