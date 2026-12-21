export type TabID = 'overview' | 'models' | 'alerts' | 'settings';
export type RangeID = '7d' | '14d' | '30d' | '90d' | 'all';
export type ThemePreference = 'system' | 'light' | 'dark';
export type SortDir = 'asc' | 'desc';
export type ModelSortKey =
	| 'api_equiv_usd'
	| 'total_tokens'
	| 'tokens_per_hour'
	| 'pct_5h_per_hour'
	| 'real_usd_per_hour'
	| 'active_hours'
	| 'model';

export interface WeeklyPlan {
	has_5h_planner: boolean;
	remaining_weekly_pct: number;
	target_remaining_pct: number;
	pct_to_burn: number;
	learned_weekly_pct_per_5h: number;
	confidence: number;
	confidence_label: string;
	exact_5h_blocks_needed: number;
	full_5h_resets_needed: number;
	realistic_5h_blocks_fit: number;
	hours_until_weekly_reset: number;
	underutilization_risk: boolean;
	start_clock_nudge: boolean;
	status_message: string;
}

export interface BucketView {
	provider: string;
	display_name: string;
	bucket_group: string;
	plan_type: string;
	source: string;
	last_updated_at: string;
	has_5h_window: boolean;
	used_5h_pct: number;
	estimated_5h_pct: number;
	reset_5h_at?: string;
	idle_5h: boolean;
	has_weekly_window: boolean;
	used_weekly_pct: number;
	estimated_weekly_pct: number;
	reset_weekly_at?: string;
	has_monthly_window: boolean;
	used_monthly_pct: number;
	reset_monthly_at?: string;
	reset_credits_count?: number;
	reset_credits_summary?: string;
	external_5h_pct: number;
	external_weekly_pct: number;
	active_last_5m?: boolean;
	last_activity_at?: string;
	recent_events_5m?: number;
	recent_tokens_5m?: number;
	active_model?: string;
	limit_hit?: boolean;
	limit_hit_window?: string;
	planner: WeeklyPlan;
}

export interface ProviderROISummary {
	provider: string;
	monthly_price_usd: number;
	period_plan_cost_usd: number;
	plan_cost_source?: 'billing_history' | 'estimated_rate';
	plan_months_paid?: number;
	tracked_api_equiv_usd: number;
	cache_saved_usd?: number;
	tracked_quota_share: number;
	quota_adjusted_cost_usd: number;
	raw_effective_ratio: number;
	adj_effective_ratio: number;
	roi_multiplier: number;
	savings_pct: number;
	external_weekly_pct: number;
}

export interface ModelRow {
	provider: string;
	model: string;
	effort: string;
	clients?: string[];
	input_tokens: number;
	cached_input_tokens: number;
	output_tokens: number;
	reasoning_tokens: number;
	total_tokens: number;
	api_equiv_usd: number;
	list_price_in_per_1m: number;
	list_price_out_per_1m: number;
	real_raw_in_per_1m: number;
	real_raw_out_per_1m: number;
	real_raw_blended_per_1m: number;
	real_adj_in_per_1m: number;
	real_adj_out_per_1m: number;
	real_adj_blended_per_1m: number;
	savings_pct: number;
	active_hours: number;
	events_count: number;
	tokens_per_hour: number;
	pct_5h_per_hour: number;
	pct_weekly_per_hour: number;
	api_usd_per_hour: number;
	real_usd_per_hour: number;
	est_hours_left_5h: number;
	est_hours_left_weekly: number;
}

export interface ProviderHealth {
	provider: string;
	auth_ok: boolean;
	circuit_open: boolean;
	last_poll_at?: string;
	last_success_at?: string;
	last_error?: string;
	schema_drift_detected: boolean;
	installed_cli_version?: string;
	latest_cli_version?: string;
	update_available: boolean;
	last_version_check_at?: string;
	next_poll_at?: string;
}

export interface AlertRecord {
	id: number;
	dedupe_key: string;
	ts: string;
	provider: string;
	rule: string;
	severity: string;
	title: string;
	body: string;
	status: string;
	sent_at?: string;
}

export interface ActivityLog {
	id: number;
	ts: string;
	level: 'info' | 'warn' | 'error';
	provider: string;
	source: string;
	summary: string;
	details: string;
	acknowledged_at?: string;
}

export interface ConnectedClient {
	provider: string;
	client_app: string;
	host_id: string;
	last_seen_at: string;
	events_24h: number;
	active: boolean;
}

export interface LogCounts {
	total: number;
	errors_24h: number;
	warnings_24h: number;
	unacknowledged_errors?: number;
	unacknowledged_warnings?: number;
	issues_total?: number;
}

export interface UnpricedModel {
	provider: string;
	model: string;
}

export interface AccountHistoryView {
	provider: string;
	display_name: string;
	coverage_source?: 'combined' | 'official_rpc' | 'local_history';
	lifetime_tokens: number;
	peak_daily_tokens: number;
	peak_date?: string;
	avg_daily_tokens?: number;
	longest_turn_sec: number;
	current_streak_days: number;
	longest_streak_days: number;
	earliest_date: string;
	latest_date: string;
	active_days: number;
	sessions_count?: number;
	events_count?: number;
	cache_hit_ratio?: number;
	clients?: string[];
	period_account_tokens: number;
	period_local_tokens: number;
	period_untracked_tokens: number;
}

export interface SubscriptionPlan {
	id: number;
	provider: string;
	plan_name: string;
	monthly_price_usd: number;
	start_month: string;
	end_month: string;
	is_present: boolean;
	note: string;
	updated_at?: string;
}

export interface ProviderBillingSummary {
	provider: string;
	display_name: string;
	total_spent_usd: number;
	total_months_paid: number;
	current_monthly_usd: number;
	projected_annual_usd: number;
	has_manual_history: boolean;
	active_plans_count: number;
}

export interface BillingSummary {
	total_spent_usd: number;
	current_monthly_usd: number;
	projected_annual_usd: number;
	total_months_paid: number;
	by_provider: ProviderBillingSummary[];
}

export interface DailyTokenPoint {
	date: string;
	provider: string;
	input: number;
	cached: number;
	output: number;
	reasoning: number;
	total: number;
	api_usd: number;
}

export interface QuotaSeriesPoint {
	ts: string;
	provider: string;
	bucket_group: string;
	window: string;
	pct: number;
	official_pct: number;
}

export interface HeatmapDay {
	date: string;
	tokens: number;
}

export interface TimeseriesPayload {
	range_label: string;
	source: 'prometheus' | 'sqlite';
	daily_tokens: DailyTokenPoint[];
	quota_series: QuotaSeriesPoint[];
	activity_heatmap?: HeatmapDay[];
}

export interface HourlyCadencePoint {
	hour: number;
	tokens: number;
	events: number;
}

export interface WeekdayCadencePoint {
	weekday: number;
	tokens: number;
	active_days: number;
}

export interface AchievementBadge {
	id: string;
	title: string;
	subtitle: string;
	category: string;
	tier: 'locked' | 'bronze' | 'silver' | 'gold' | 'platinum';
	metric_value: string;
	unlocked: boolean;
	progress_pct: number;
}

export interface InsightsSummary {
	lifetime_tokens: number;
	total_active_days: number;
	current_streak_days: number;
	longest_streak_days: number;
	peak_day_date: string;
	peak_day_tokens: number;
	longest_turn_sec: number;
	total_sessions: number;
	total_api_value_usd: number;
	total_spent_usd: number;
	overall_roi_mult: number;
	net_saved_usd: number;
	cache_hit_ratio: number;
	cache_saved_usd: number;
	peak_hour: number;
	peak_hour_label: string;
	busiest_weekday: string;
	momentum_7d_pct: number;
	favorite_provider: string;
	favorite_model: string;
	achievements: AchievementBadge[];
}

export interface StaticChartsPayload {
	generated_at: string;
	timezone: string;
	quota_source: 'prometheus' | 'sqlite';
	weekly_quota_series: QuotaSeriesPoint[];
	activity_heatmap: HeatmapDay[];
	hourly_cadence: HourlyCadencePoint[];
	weekday_cadence: WeekdayCadencePoint[];
	insights: InsightsSummary;
}

export interface DashboardPayload {
	generated_at: string;
	timezone: string;
	range_days: number;
	range_label?: string;
	active_hours: { start_hour: number; end_hour: number };
	buckets: BucketView[];
	roi: ProviderROISummary[];
	models: ModelRow[];
	health: ProviderHealth[];
	alerts: AlertRecord[];
	connected_clients: ConnectedClient[];
	logs: ActivityLog[];
	log_counts: LogCounts;
	unpriced_observed_models: UnpricedModel[];
	account_history?: AccountHistoryView[];
	billing_plans?: SubscriptionPlan[];
	billing_summary?: BillingSummary;
}

export interface ProviderConf {
	enabled: boolean;
	display_name: string;
	plan_name: string;
	monthly_price_usd: number;
	billing_reset_day: number;
	has_5h_limit_override: string;
	cli_binary: string;
	npm_package?: string;
	releases_url?: string;
	poll_interval_minutes?: number;
	five_hour_share_pct?: number;
	weekly_share_pct?: number;
	mute_alerts?: boolean;
	mute_5h_alerts?: boolean;
}

export interface ModelPrice {
	provider: string;
	model: string;
	input_per_1m: number;
	cached_input_per_1m: number;
	output_per_1m: number;
	reasoning_per_1m: number;
}

export interface RuntimeSettings {
	timezone: string;
	active_hours: { start_hour: number; end_hour: number };
	quiet_hours: { start_hour: number; end_hour: number };
	polling: {
		interval_minutes: number;
		jitter_min_minutes: number;
		jitter_max_minutes: number;
		waking_hours_only: boolean;
		post_reset_delay_min_minutes: number;
		post_reset_delay_max_minutes: number;
		version_check_interval_hours: number;
	};
	telegram: {
		enabled: boolean;
		chat_id: string;
		api_base_url: string;
	};
	alerts: {
		warn_5h_pct: number;
		crit_5h_pct: number;
		warn_weekly_pct: number;
		weekly_underuse_lead_hours: number;
		weekly_underuse_min_remaining_pct: number;
		weekly_target_remaining_pct: number;
		enable_weekly_monthly_reset_alerts: boolean;
		enable_5h_reset_alerts: boolean;
		enable_start_clock_nudge: boolean;
		enable_cli_update_alerts: boolean;
		enable_daily_morning_brief: boolean;
		same_rule_cooldown_minutes: number;
		reset_group_window_minutes: number;
		batch_window_seconds: number;
		fast_unblock_threshold_pct: number;
		idle_5h_threshold_pct: number;
		idle_streak_resets: number;
		silent_info_notifications: boolean;
		morning_brief: MorningBriefConfig;
	};
	providers: Record<string, ProviderConf>;
	model_pricing: ModelPrice[];
}

export interface MorningBriefConfig {
	enabled: boolean;
	schedule_mode: 'quiet_end' | 'custom_time';
	custom_time: string;
	delay_minutes: number;
	format: 'compact' | 'detailed';
	silent: boolean;
	merge_overnight_alerts: boolean;
	hide_inactive_buckets: boolean;
	include_5h: boolean;
	include_weekly_plan: boolean;
	include_monthly_plan: boolean;
	include_work_hours: boolean;
	providers: string[];
}

export interface MorningBriefPreview {
	title: string;
	body: string;
	html: string;
	has_content: boolean;
}
