package store

import "time"

// UsageEvent represents a single normalized, privacy-safe usage turn/event (no prompt/code text).
type UsageEvent struct {
	Provider           string    `json:"provider"`
	EventID            string    `json:"event_id"`
	TS                 time.Time `json:"ts"`
	ClientApp          string    `json:"client_app"`
	HostID             string    `json:"host_id"`
	SessionID          string    `json:"session_id"`
	Project            string    `json:"project"`
	Model              string    `json:"model"`
	Effort             string    `json:"effort"`
	InputTokens        int64     `json:"input_tokens"`
	CachedInputTokens  int64     `json:"cached_input_tokens"`
	OutputTokens       int64     `json:"output_tokens"`
	ReasoningTokens    int64     `json:"reasoning_tokens"`
	DurationMS         int64     `json:"duration_ms"`
	ToolCalls          int64     `json:"tool_calls"`
	Estimated5hPct     float64   `json:"estimated_5h_pct"`
	EstimatedWeeklyPct float64   `json:"estimated_weekly_pct"`
	APIEquivUSD        float64   `json:"api_equiv_usd"`
}

// QuotaSnapshot captures a point-in-time quota measurement from an official poll,
// local JSONL, passive header, or manual user calibration.
type QuotaSnapshot struct {
	ID                  int64      `json:"id"`
	TS                  time.Time  `json:"ts"`
	Provider            string     `json:"provider"`
	BucketGroup         string     `json:"bucket_group"`
	PlanType            string     `json:"plan_type"`
	Source              string     `json:"source"`
	Has5hWindow         bool       `json:"has_5h_window"`
	Used5hPct           float64    `json:"used_5h_pct"`
	Reset5hAt           *time.Time `json:"reset_5h_at,omitempty"`
	Window5hMins        int        `json:"window_5h_mins"`
	HasWeeklyWindow     bool       `json:"has_weekly_window"`
	UsedWeeklyPct       float64    `json:"used_weekly_pct"`
	ResetWeeklyAt       *time.Time `json:"reset_weekly_at,omitempty"`
	WindowWeeklyMins    int        `json:"window_weekly_mins"`
	HasMonthlyWindow    bool       `json:"has_monthly_window"`
	UsedMonthlyPct      float64    `json:"used_monthly_pct"`
	ResetMonthlyAt      *time.Time `json:"reset_monthly_at,omitempty"`
	ResetCreditsCount   int        `json:"reset_credits_count"`
	ResetCreditsSummary string     `json:"reset_credits_summary,omitempty"`
	RawJSON             string     `json:"raw_json,omitempty"`
}

// ExternalUsageEvent tracks quota consumption detected on official polls
// that was NOT accounted for by local agents (e.g., work PC, web chat, phone, cloud tasks).
type ExternalUsageEvent struct {
	ID          int64     `json:"id"`
	TS          time.Time `json:"ts"`
	Provider    string    `json:"provider"`
	BucketGroup string    `json:"bucket_group"`
	WindowType  string    `json:"window_type"` // "5h" | "weekly"
	DeltaPct    float64   `json:"delta_pct"`
	Note        string    `json:"note"`
}

// ModelWeight holds learned quota consumption per 1M weighted tokens.
type ModelWeight struct {
	Provider             string    `json:"provider"`
	Model                string    `json:"model"`
	Effort               string    `json:"effort"`
	Pct5hPer1MWeighted   float64   `json:"pct_5h_per_1m_weighted"`
	PctWeeklyPer1MWeight float64   `json:"pct_weekly_per_1m_weighted"`
	SamplesSeen          int       `json:"samples_seen"`
	Confidence           float64   `json:"confidence"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// ProviderWindowRatio holds learned weekly percentage burned per full 5h window.
type ProviderWindowRatio struct {
	Provider       string    `json:"provider"`
	BucketGroup    string    `json:"bucket_group"`
	WeeklyPctPer5h float64   `json:"weekly_pct_per_full_5h"`
	SamplesSeen    int       `json:"samples_seen"`
	Confidence     float64   `json:"confidence"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// WindowRatioSample records an individual observed conversion ratio between two quota windows.
type WindowRatioSample struct {
	ID            int64     `json:"id"`
	TS            time.Time `json:"ts"`
	Provider      string    `json:"provider"`
	BucketGroup   string    `json:"bucket_group"`
	PairType      string    `json:"pair_type"` // "5h_to_weekly" | "weekly_to_monthly" | "5h_to_monthly"
	DeltaNum      float64   `json:"delta_num"`
	DeltaDen      float64   `json:"delta_den"`
	RatioPer100   float64   `json:"ratio_per_100"`
	StepPrecision float64   `json:"step_precision"`
	Source        string    `json:"source"` // "cycle_boundary" | "intra_poll" | "manual"
}

// WindowCycleBaseline tracks start and peak percentages across an active 5h or weekly window
// so full-cycle ratio samples can be emitted cleanly even under hourly polling or across resets.
type WindowCycleBaseline struct {
	Provider        string     `json:"provider"`
	BucketGroup     string     `json:"bucket_group"`
	WindowType      string     `json:"window_type"` // "5h" | "weekly"
	WindowResetAt   *time.Time `json:"window_reset_at,omitempty"`
	StartedAt       time.Time  `json:"started_at"`
	Start5hPct      float64    `json:"start_5h_pct"`
	StartWeeklyPct  float64    `json:"start_weekly_pct"`
	StartMonthlyPct float64    `json:"start_monthly_pct"`
	Peak5hPct       float64    `json:"peak_5h_pct"`
	PeakWeeklyPct   float64    `json:"peak_weekly_pct"`
	PeakMonthlyPct  float64    `json:"peak_monthly_pct"`
	SampleEmitted   bool       `json:"sample_emitted"`
}

// ProviderHealth tracks CLI auth health, circuit-breaker state, schema drift, and CLI updates.
type ProviderHealth struct {
	Provider            string     `json:"provider"`
	AuthOK              bool       `json:"auth_ok"`
	CircuitOpen         bool       `json:"circuit_open"`
	LastPollAt          *time.Time `json:"last_poll_at,omitempty"`
	LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
	LastError           string     `json:"last_error,omitempty"`
	SchemaDriftDetected bool       `json:"schema_drift_detected"`
	InstalledCLIVersion string     `json:"installed_cli_version,omitempty"`
	LatestCLIVersion    string     `json:"latest_cli_version,omitempty"`
	UpdateAvailable     bool       `json:"update_available"`
	LastVersionCheckAt  *time.Time `json:"last_version_check_at,omitempty"`
	CheckedHostID       string     `json:"checked_host_id,omitempty"`
}

// HostCLIVersion records a detected CLI binary version and provenance on a specific machine (hub or agent host).
type HostCLIVersion struct {
	Provider         string    `json:"provider"`
	HostID           string    `json:"host_id"`
	HostRole         string    `json:"host_role"` // "hub" | "agent"
	CLIBinary        string    `json:"cli_binary,omitempty"`
	BinaryPath       string    `json:"binary_path,omitempty"`
	ResolvedPath     string    `json:"resolved_path,omitempty"`
	Environment      string    `json:"environment,omitempty"` // docker-bind-mount | docker-image | host-mise | host-npm | host
	InstallSource    string    `json:"install_source,omitempty"`
	RawOutput        string    `json:"raw_output,omitempty"`
	InstalledVersion string    `json:"installed_version"`
	UpdateHint       string    `json:"update_hint,omitempty"`
	ReportedAt       time.Time `json:"reported_at"`
}

// QuotaPeriodRecord stores a finalized historical weekly or monthly quota cycle for a bucket.
type QuotaPeriodRecord struct {
	Provider             string    `json:"provider"`
	BucketGroup          string    `json:"bucket_group"`
	PeriodType           string    `json:"period_type"` // "weekly" | "monthly"
	PeriodKey            string    `json:"period_key"`
	StartAt              time.Time `json:"start_at"`
	EndAt                time.Time `json:"end_at"`
	PeakUsedPct          float64   `json:"peak_used_pct"`
	SnapshotCount        int       `json:"snapshot_count"`
	FiveHourCyclesActive int       `json:"five_hour_cycles_active"`
	MonthlyMaxedOut      bool      `json:"monthly_maxed_out"`
	FinalizedAt          time.Time `json:"finalized_at"`
}

// AlertRecord represents a persisted alert (sent, queued during quiet hours, or suppressed).
type AlertRecord struct {
	ID          int64      `json:"id"`
	DedupeKey   string     `json:"dedupe_key"`
	TS          time.Time  `json:"ts"`
	Provider    string     `json:"provider"`
	BucketGroup string     `json:"bucket_group,omitempty"`
	Rule        string     `json:"rule"`
	Severity    string     `json:"severity"` // info | warning | critical
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	Status      string     `json:"status"` // sent | queued_quiet | pending_batch | pending_reset_group | suppressed
	SentAt      *time.Time `json:"sent_at,omitempty"`
	HoldUntil   *time.Time `json:"hold_until,omitempty"`
}

// SessionCount aggregates distinct session counts by provider, client_app, and host.
type SessionCount struct {
	Provider  string `json:"provider"`
	ClientApp string `json:"client_app"`
	HostID    string `json:"host_id"`
	Sessions  int64  `json:"sessions"`
}

// ActivityLog records structured runtime events, warnings, and errors for UI inspection.
type ActivityLog struct {
	ID             int64      `json:"id"`
	TS             time.Time  `json:"ts"`
	Level          string     `json:"level"` // info | warn | error
	Provider       string     `json:"provider"`
	Source         string     `json:"source"` // poller | hermes | ingest | alerts | calibrate | system
	Summary        string     `json:"summary"`
	Details        string     `json:"details"`
	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
}

// ConnectedClient reports a client_app + host_id that has sent usage events recently.
type ConnectedClient struct {
	Provider   string    `json:"provider"`
	ClientApp  string    `json:"client_app"`
	HostID     string    `json:"host_id"`
	LastSeenAt time.Time `json:"last_seen_at"`
	Events24h  int64     `json:"events_24h"`
	Active     bool      `json:"active"`
}

// ProviderAccountSummary holds account-wide lifetime usage stats reported by official RPCs (e.g., Codex account/usage/read).
// Stored separately from usage_events so local per-model/effort analytics are never double-counted.
type ProviderAccountSummary struct {
	Provider          string    `json:"provider"`
	LifetimeTokens    int64     `json:"lifetime_tokens"`
	PeakDailyTokens   int64     `json:"peak_daily_tokens"`
	LongestTurnSec    int64     `json:"longest_turn_sec"`
	CurrentStreakDays int       `json:"current_streak_days"`
	LongestStreakDays int       `json:"longest_streak_days"`
	EarliestDate      string    `json:"earliest_date"`
	LatestDate        string    `json:"latest_date"`
	ActiveDays        int       `json:"active_days"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// ProviderDailyTotal holds an account-wide daily token bucket for a provider (YYYY-MM-DD).
type ProviderDailyTotal struct {
	Provider string `json:"provider"`
	Date     string `json:"date"`
	Tokens   int64  `json:"tokens"`
}

// SubscriptionPlan represents a historical or active (IsPresent) paid subscription period.
type SubscriptionPlan struct {
	ID              int64     `json:"id"`
	Provider        string    `json:"provider"`
	PlanName        string    `json:"plan_name"`
	MonthlyPriceUSD float64   `json:"monthly_price_usd"`
	StartMonth      string    `json:"start_month"` // YYYY-MM
	EndMonth        string    `json:"end_month"`   // YYYY-MM (empty when is_present=true)
	IsPresent       bool      `json:"is_present"`
	Note            string    `json:"note"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// DailyTokenPoint aggregates tracked token counts and API-equivalent USD per (date, provider).
type DailyTokenPoint struct {
	Date      string  `json:"date"`
	Provider  string  `json:"provider"`
	Input     int64   `json:"input"`
	Cached    int64   `json:"cached"`
	Output    int64   `json:"output"`
	Reasoning int64   `json:"reasoning"`
	Total     int64   `json:"total"`
	APIUSD    float64 `json:"api_usd"`
}

// ProviderRecentActivity summarizes very recent usage activity (e.g., last 5 minutes) for a provider.
type ProviderRecentActivity struct {
	LastEventAt time.Time `json:"last_event_at"`
	EventsCount int       `json:"events_count"`
	TokensCount int64     `json:"tokens_count"`
	ActiveModel string    `json:"active_model"`
}

// HourlyCadencePoint aggregates token volume and events by local hour-of-day (0..23).
type HourlyCadencePoint struct {
	Hour   int   `json:"hour"`
	Tokens int64 `json:"tokens"`
	Events int   `json:"events"`
}

// WeekdayCadencePoint aggregates token volume and active days by local weekday (0=Sun..6=Sat).
type WeekdayCadencePoint struct {
	Weekday    int   `json:"weekday"`
	Tokens     int64 `json:"tokens"`
	ActiveDays int   `json:"active_days"`
}

// ProviderAllTimeTotals holds cumulative local usage counts for a provider.
type ProviderAllTimeTotals struct {
	Provider    string  `json:"provider"`
	TotalTokens int64   `json:"total_tokens"`
	TotalEvents int     `json:"total_events"`
	InputTokens int64   `json:"input_tokens"`
	CachedToks  int64   `json:"cached_tokens"`
	APIUSD      float64 `json:"api_usd"`
}

// ProviderLocalHistoricStats aggregates all-time local usage_events metrics for a provider.
type ProviderLocalHistoricStats struct {
	Provider          string
	LifetimeTokens    int64
	PeakDailyTokens   int64
	PeakDate          string
	EarliestDate      string
	LatestDate        string
	ActiveDays        int
	CurrentStreakDays int
	LongestStreakDays int
	SessionsCount     int
	EventsCount       int
	InputTokens       int64
	CachedTokens      int64
	Clients           []string
	DailyTotals       map[string]int64
}

// DerivedInsight stores precomputed JSON analytics produced by external/sidecar engines (e.g. Polars + NumPy).
type DerivedInsight struct {
	Key           string    `json:"key"`
	SchemaVersion int       `json:"schema_version"`
	ComputedAt    time.Time `json:"computed_at"`
	Engine        string    `json:"engine"`
	PayloadJSON   string    `json:"payload_json"`
}

// SpecialResetEvent records an unscheduled largest-window quota reset — either a provider goodwill
// reset, a user-consumed reset credit, or an inferred early reset (>=1h before the scheduled reset).
// 5-hour resets are intentionally excluded; only the bucket's largest reset window (monthly or weekly) is tracked.
type SpecialResetEvent struct {
	ID               int64      `json:"id"`
	TS               time.Time  `json:"ts"`
	Provider         string     `json:"provider"`
	BucketGroup      string     `json:"bucket_group"`
	WindowType       string     `json:"window_type"` // "weekly" | "monthly" (largest window only)
	ResetKind        string     `json:"reset_kind"`  // "user_credit" | "goodwill" | "early_unscheduled"
	Confidence       string     `json:"confidence"`  // "confirmed" | "inferred" | "manual"
	PrevUsedPct      float64    `json:"prev_used_pct"`
	NewUsedPct       float64    `json:"new_used_pct"`
	FreedPct         float64    `json:"freed_pct"`
	PrevResetAt      *time.Time `json:"prev_reset_at,omitempty"`
	NewResetAt       *time.Time `json:"new_reset_at,omitempty"`
	EarlyByHours     float64    `json:"early_by_hours"`
	PrevCreditsCount int        `json:"prev_credits_count"`
	NewCreditsCount  int        `json:"new_credits_count"`
	CreditSummary    string     `json:"credit_summary,omitempty"`
	Reason           string     `json:"reason,omitempty"`
	Note             string     `json:"note,omitempty"`
}
