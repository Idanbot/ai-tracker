import { describe, expect, it } from 'vitest';
import {
	normalizeSettings,
	parseTelegramPreviewLines,
	serializeSettings,
	validateSettingsForSave
} from './settings';
import type { RuntimeSettings } from './types';

function makeSettings(): RuntimeSettings {
	return {
		timezone: 'America/New_York',
		active_hours: { start_hour: 9, end_hour: 24 },
		quiet_hours: { start_hour: 0, end_hour: 9 },
		polling: {
			interval_minutes: 60,
			jitter_min_minutes: 1,
			jitter_max_minutes: 13,
			waking_hours_only: true,
			post_reset_delay_min_minutes: 2,
			post_reset_delay_max_minutes: 5,
			version_check_interval_hours: 24
		},
		telegram: {
			enabled: true,
			chat_id: '12345',
			api_base_url: 'https://api.telegram.org'
		},
		alerts: {
			warn_5h_pct: 75,
			crit_5h_pct: 90,
			warn_weekly_pct: 80,
			weekly_underuse_lead_hours: 48,
			weekly_underuse_min_remaining_pct: 25,
			weekly_target_remaining_pct: 5,
			enable_weekly_monthly_reset_alerts: true,
			enable_special_reset_alerts: true,
			enable_5h_reset_alerts: true,
			enable_start_clock_nudge: true,
			enable_cli_update_alerts: true,
			enable_daily_morning_brief: true,
			same_rule_cooldown_minutes: 120,
			reset_group_window_minutes: 45,
			batch_window_seconds: 60,
			fast_unblock_threshold_pct: 90,
			idle_5h_threshold_pct: 5,
			idle_streak_resets: 2,
			silent_info_notifications: true,
			morning_brief: {
				enabled: true,
				schedule_mode: 'quiet_end',
				custom_time: '09:00',
				delay_minutes: 0,
				format: 'detailed',
				silent: true,
				merge_overnight_alerts: true,
				hide_inactive_buckets: true,
				include_5h: true,
				include_weekly_plan: true,
				include_monthly_plan: true,
				include_work_hours: true,
				providers: []
			}
		},
		providers: {
			codex: {
				enabled: true,
				display_name: 'Codex Plus',
				plan_name: 'Plus',
				monthly_price_usd: 20,
				billing_reset_day: 1,
				has_5h_limit_override: 'auto',
				cli_binary: 'codex'
			}
		},
		model_pricing: [
			{
				provider: 'codex',
				model: 'default',
				input_per_1m: 1.5,
				cached_input_per_1m: 0.15,
				output_per_1m: 10,
				reasoning_per_1m: 10
			}
		]
	};
}

describe('settings normalization and validation', () => {
	it('normalizes missing optional fields without mutating caller input', () => {
		const raw = makeSettings();
		raw.alerts.morning_brief.providers = null as unknown as string[];
		const norm = normalizeSettings(raw);
		expect(norm.alerts.morning_brief.providers).toEqual([]);
		expect(norm.providers.codex.poll_interval_minutes).toBe(0);
		expect(norm.providers.codex.five_hour_share_pct).toBe(0);
		expect(serializeSettings(norm)).toContain('"format":"detailed"');
	});

	it('accepts valid settings and rejects mid-edit empty/invalid fields cleanly', () => {
		const valid = normalizeSettings(makeSettings());
		expect(validateSettingsForSave(valid)).toBeNull();

		const badTime = normalizeSettings(makeSettings());
		badTime.alerts.morning_brief.custom_time = '9:0';
		expect(validateSettingsForSave(badTime)).toMatch(/HH:MM/);

		const clearedNum = normalizeSettings(makeSettings());
		clearedNum.alerts.warn_5h_pct = null as unknown as number;
		expect(validateSettingsForSave(clearedNum)).toMatch(/5h Warning/);

		const badJitter = normalizeSettings(makeSettings());
		badJitter.polling.jitter_min_minutes = 15;
		badJitter.polling.jitter_max_minutes = 5;
		expect(validateSettingsForSave(badJitter)).toMatch(/Jitter max/);
	});

	it('parses Telegram preview lines into structured rich parts', () => {
		const body = [
			'🔷 Codex Plus',
			'5h [██████████] 100% · resets in 3h32m',
			'↳ Wk plan (<5%): ~5×5h blocks',
			'💡 Ready to code.'
		].join('\n');
		const parts = parseTelegramPreviewLines(body);
		expect(parts[0]).toMatchObject({ kind: 'header', icon: '🔷', bold: 'Codex Plus' });
		expect(parts[1]).toMatchObject({
			kind: 'bar',
			code: '5h [██████████] 100%',
			rest: 'resets in 3h32m'
		});
		expect(parts[2]).toMatchObject({
			kind: 'plan',
			bold: 'Wk plan (<5%):',
			rest: '~5×5h blocks'
		});
		expect(parts[3]).toMatchObject({ kind: 'callout', rest: '💡 Ready to code.' });
	});
});
