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

export interface RatioBand {
	pair_type: string;
	low_pct: number;
	mid_pct: number;
	high_pct: number;
	inverse_low: number;
	inverse_mid: number;
	inverse_high: number;
	prior_pct: number;
	samples_seen: number;
	cycle_samples: number;
	total_delta_den: number;
	confidence: number;
	confidence_label: string;
	source: string;
}

export interface BucketRatioProfile {
	provider: string;
	bucket_group: string;
	five_h_to_weekly?: RatioBand;
	weekly_to_monthly?: RatioBand;
	five_h_to_monthly?: RatioBand;
	implied_5h_to_monthly?: number;
	triangle_divergence_pct?: number;
	triangle_warning?: boolean;
}

export interface WindowRatioSample {
	id: number;
	ts: string;
	provider: string;
	bucket_group: string;
	pair_type: string;
	delta_num: number;
	delta_den: number;
	ratio_per_100: number;
	step_precision: number;
	source: string;
}

export interface BucketRatioDetail extends BucketRatioProfile {
	display_name: string;
	recent_samples: WindowRatioSample[];
}

export interface ModelWeight {
	provider: string;
	model: string;
	effort: string;
	pct_5h_per_1m_weighted: number;
	pct_weekly_per_1m_weighted: number;
	samples_seen: number;
	confidence: number;
	updated_at: string;
}

export interface RatiosPayload {
	generated_at: string;
	buckets: BucketRatioDetail[];
	model_weights: ModelWeight[];
}

export interface WeeklyPlan {
	has_5h_planner: boolean;
	remaining_weekly_pct: number;
	target_remaining_pct: number;
	pct_to_burn: number;
	learned_weekly_pct_per_5h: number;
	confidence: number;
	confidence_label: string;
	ratio_5h_to_weekly?: RatioBand;
	exact_5h_blocks_needed: number;
	exact_5h_blocks_low?: number;
	exact_5h_blocks_high?: number;
	full_5h_resets_needed: number;
	full_5h_resets_low?: number;
	full_5h_resets_high?: number;
	full_deplete_5h_blocks_low?: number;
	full_deplete_5h_blocks_mid?: number;
	full_deplete_5h_blocks_high?: number;
	current_5h_remaining_frac?: number;
	fresh_5h_blocks_low?: number;
	fresh_5h_blocks_mid?: number;
	fresh_5h_blocks_high?: number;
	span_hours_needed?: number;
	full_block_span_hours?: number;
	est_coding_hours_needed?: number;
	realistic_5h_blocks_fit: number;
	total_capacity_5h_blocks?: number;
	hours_until_weekly_reset: number;
	feasibility?: 'on_target' | 'can_deplete' | 'tight' | 'impossible' | 'no_5h_cap' | 'no_weekly';
	min_waste_at_reset_pct?: number;
	expected_waste_at_reset_pct?: number;
	required_weekly_pct_per_day?: number;
	required_5h_blocks_per_day?: number;
	underutilization_risk: boolean;
	start_clock_nudge: boolean;
	status_message: string;
}

export interface MonthlyPlan {
	remaining_monthly_pct: number;
	target_remaining_pct: number;
	pct_to_burn: number;
	monthly_pct_per_weekly: number;
	ratio_weekly_to_monthly?: RatioBand;
	ratio_5h_to_monthly?: RatioBand;
	exact_weekly_chunks_needed: number;
	exact_weekly_chunks_low: number;
	exact_weekly_chunks_high: number;
	full_weekly_chunks_needed: number;
	full_weekly_chunks_low: number;
	full_weekly_chunks_high: number;
	exact_5h_blocks_low?: number;
	exact_5h_blocks_mid?: number;
	exact_5h_blocks_high?: number;
	full_5h_blocks_low?: number;
	full_5h_blocks_mid?: number;
	full_5h_blocks_high?: number;
	span_days_needed: number;
	span_full_weeks: number;
	span_remainder_days: number;
	est_coding_hours_needed?: number;
	weekly_cycles_fit: number;
	max_burnable_before_reset_pct?: number;
	weekly_cap_constrains: boolean;
	min_waste_at_reset_pct: number;
	feasibility: 'on_target' | 'can_deplete' | 'tight' | 'impossible';
	hours_until_monthly_reset: number;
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
	estimated_monthly_pct?: number;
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
	ratios?: BucketRatioProfile;
	planner: WeeklyPlan;
	monthly_planner?: MonthlyPlan;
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

export interface UpgradeCommand {
	label: string;
	command: string;
	note?: string;
}

export interface HostCLIVersionView {
	host_id: string;
	host_role: 'hub' | 'agent' | string;
	cli_binary?: string;
	binary_path?: string;
	resolved_path?: string;
	environment?: string;
	install_source?: string;
	raw_output?: string;
	installed_version: string;
	latest_version?: string;
	update_available: boolean;
	update_hint?: string;
	upgrade_commands?: UpgradeCommand[];
	reported_at: string;
}

export interface ProviderHealth {
	provider: string;
	display_name?: string;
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
	checked_host_id?: string;
	cli_binary?: string;
	npm_package?: string;
	releases_url?: string;
	version_source_url?: string;
	poll_interval_minutes?: number;
	has_5h_limit_override?: string;
	next_poll_at?: string;
	host_versions?: HostCLIVersionView[];
	outdated_hosts?: string[];
}

export interface SpecialResetEvent {
	id: number;
	ts: string;
	provider: string;
	bucket_group: string;
	window_type: 'weekly' | 'monthly';
	reset_kind: 'user_credit' | 'goodwill' | 'early_unscheduled';
	confidence: 'confirmed' | 'inferred' | 'manual';
	prev_used_pct: number;
	new_used_pct: number;
	freed_pct: number;
	prev_reset_at?: string;
	new_reset_at?: string;
	early_by_hours: number;
	prev_credits_count: number;
	new_credits_count: number;
	credit_summary?: string;
	reason?: string;
	note?: string;
}

export interface ProviderSpecialResetStats {
	provider: string;
	total_count: number;
	goodwill_count: number;
	user_credit_count: number;
	early_unscheduled_count: number;
	total_freed_pct: number;
}

export interface SpecialResetsSummary {
	total_count: number;
	goodwill_count: number;
	user_credit_count: number;
	early_unscheduled_count: number;
	total_freed_pct: number;
	recent_7d_count: number;
	recent_7d_freed_pct: number;
	by_provider?: ProviderSpecialResetStats[];
}

export interface QuotaPeriodEntry {
	provider: string;
	bucket_group: string;
	period_type: 'weekly' | 'monthly';
	period_key: string;
	period_label: string;
	start_at: string;
	end_at: string;
	is_current: boolean;
	is_derived: boolean;
	peak_used_pct: number;
	effective_used_pct?: number;
	bonus_freed_pct?: number;
	unused_pct: number;
	snapshot_count: number;
	weekly_cycles_count?: number;
	five_hour_cycles_active?: number;
	monthly_maxed_out?: boolean;
	special_resets_count?: number;
	goodwill_resets_count?: number;
	credit_resets_count?: number;
	early_resets_count?: number;
	interrupted_early?: boolean;
	elapsed_before_reset_pct?: number;
	pace_normalized_pct?: number;
	special_resets?: SpecialResetEvent[];
	tracked_tokens: number;
	api_equiv_usd: number;
	active_days: number;
	active_hours: number;
}

export interface BucketPeriodHistory {
	provider: string;
	display_name: string;
	bucket_group: string;
	has_weekly_window: boolean;
	has_monthly_window: boolean;
	weekly_cycles: QuotaPeriodEntry[];
	monthly_cycles: QuotaPeriodEntry[];
}

export interface BucketUtilization {
	provider: string;
	display_name: string;
	bucket_group: string;
	has_weekly_window: boolean;
	has_monthly_window: boolean;
	score_pct: number;
	weekly_score_pct: number;
	monthly_score_pct: number;
	current_cycle_used_pct: number;
	current_cycle_projected_pct: number;
	current_cycle_elapsed_pct: number;
	completed_weekly_count: number;
	completed_monthly_count: number;
	avg_unused_weekly_pct: number;
	avg_unused_monthly_pct: number;
	best_cycle_pct: number;
	worst_cycle_pct: number;
	bonus_freed_pct?: number;
	special_resets_count?: number;
	score_source: 'historical' | 'blended' | 'current_cycle' | 'idle';
	grade: string;
	label: string;
}

export interface ProviderUtilization {
	provider: string;
	display_name: string;
	monthly_price_usd: number;
	score_pct: number;
	weekly_score_pct: number;
	monthly_score_pct: number;
	utilized_value_usd: number;
	unused_cost_usd: number;
	grade: string;
	label: string;
	buckets: BucketUtilization[];
}

export interface UtilizationReport {
	overall_score_pct: number;
	unweighted_score_pct: number;
	total_monthly_cost_usd: number;
	utilized_value_usd: number;
	unused_cost_usd: number;
	grade: string;
	label: string;
	scoring_summary: string;
	special_resets?: SpecialResetsSummary;
	by_provider: ProviderUtilization[];
	by_bucket: BucketUtilization[];
}

export interface PeriodHistoryPayload {
	generated_at: string;
	timezone: string;
	buckets: BucketPeriodHistory[];
	utilization: UtilizationReport;
	special_resets?: SpecialResetEvent[];
	special_resets_summary?: SpecialResetsSummary;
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

export interface ForecastPoint {
	ts: string;
	low: number;
	mid: number;
	high: number;
	ideal?: number;
}

export interface BucketWindowForecast {
	provider: string;
	display_name: string;
	bucket_group: string;
	window: '5h' | 'weekly' | 'monthly';
	current_pct: number;
	official_pct: number;
	target_pct: number;
	reset_at?: string;
	hours_until_reset: number;
	active_now: boolean;
	slope_low_per_hr: number;
	slope_mid_per_hr: number;
	slope_high_per_hr: number;
	projected_at_reset_low: number;
	projected_at_reset_mid: number;
	projected_at_reset_high: number;
	est_waste_at_reset_pct: number;
	runway_hours_low?: number;
	runway_hours_mid?: number;
	will_cap_before_reset: boolean;
	required_pct_per_day?: number;
	required_pct_per_wake_hr?: number;
	pace_status: 'ahead_cap_risk' | 'on_pace' | 'behind_underuse' | 'limit_hit' | 'idle';
	points: ForecastPoint[];
}

export interface PreviousCyclePoint {
	ts: string;
	provider: string;
	bucket_group: string;
	pct: number;
}

export interface StaticChartsPayload {
	generated_at: string;
	timezone: string;
	active_hours?: { start_hour: number; end_hour: number };
	target_remaining_pct?: number;
	quota_source: 'prometheus' | 'sqlite';
	weekly_quota_series: QuotaSeriesPoint[];
	previous_cycle_weekly?: PreviousCyclePoint[];
	forecasts?: BucketWindowForecast[];
	activity_heatmap: HeatmapDay[];
	hourly_cadence: HourlyCadencePoint[];
	weekday_cadence: WeekdayCadencePoint[];
	insights: InsightsSummary;
}

export interface ProbabilisticPoint {
	ts: string;
	p10: number;
	p25: number;
	p50: number;
	p75: number;
	p90: number;
}

export interface ProbabilisticForecast {
	provider: string;
	display_name: string;
	bucket_group: string;
	window: '5h' | 'weekly' | 'monthly';
	current_pct: number;
	snapshot_at: string;
	reset_at: string;
	hours_remaining: number;
	hit_100_probability: number;
	p10_end_pct: number;
	p25_end_pct: number;
	p50_end_pct: number;
	p75_end_pct: number;
	p90_end_pct: number;
	expected_unused_pct: number;
	p90_hit_at?: string | null;
	p90_hit_hours?: number | null;
	p50_hit_at?: string | null;
	p50_hit_hours?: number | null;
	p10_hit_at?: string | null;
	p10_hit_hours?: number | null;
	risk_level: 'limit_hit' | 'high_risk' | 'moderate_risk' | 'on_track' | 'underuse_likely' | 'idle';
	five_h_blocks_to_deplete?: { low: number; mid: number; high: number } | null;
	points: ProbabilisticPoint[];
	diagnostics?: {
		simulations: number;
		calibrated_rate_per_intensity_hr: number;
		regime_sigma: number;
		snapshot_deltas_used: number;
		event_days_used: number;
		remaining_intensity_hours: number;
	};
}

export interface BurnProfile7x24 {
	provider: string;
	timezone: string;
	sample_days: number;
	total_events: number;
	active_hours_observed: number;
	weekdays: string[];
	intensity_matrix: number[][];
	active_prob_matrix: number[][];
	hourly_share_matrix: number[][];
	weekday_shares_pct: number[];
	peak_hours: number[];
	quiet_hours: number[];
}

export interface ProbabilisticAnalyticsData {
	schema_version: number;
	engine: string;
	computed_at: string;
	compute_ms: number;
	timezone: string;
	lookback_days: number;
	simulations: number;
	events_analyzed: number;
	snapshots_analyzed: number;
	burn_profiles: Record<string, BurnProfile7x24>;
	forecasts: ProbabilisticForecast[];
}

export interface ProbabilisticAnalyticsResponse {
	available: boolean;
	stale: boolean;
	sidecar_configured: boolean;
	engine?: string;
	computed_at?: string;
	data?: ProbabilisticAnalyticsData;
	error?: string;
}

export interface DashboardPayload {
	generated_at: string;
	timezone: string;
	hub_host_id?: string;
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
	utilization?: UtilizationReport;
	special_resets?: SpecialResetEvent[];
	special_resets_summary?: SpecialResetsSummary;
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
		enable_special_reset_alerts: boolean;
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

export type TelegramNotificationStyle =
	| 'executive'
	| 'color_blocks'
	| 'cards'
	| 'detailed'
	| 'compact';

export interface MorningBriefConfig {
	enabled: boolean;
	schedule_mode: 'quiet_end' | 'custom_time';
	custom_time: string;
	delay_minutes: number;
	format: TelegramNotificationStyle;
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
