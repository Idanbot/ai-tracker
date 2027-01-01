import { describe, expect, it } from 'vitest';
import {
	normalizeSettings,
	parseTelegramPreviewBlocks,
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
				format: 'executive',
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
		expect(serializeSettings(norm)).toContain('"format":"executive"');
	});

	it('accepts all 5 telegram styles and rejects mid-edit empty/invalid fields cleanly', () => {
		for (const fmt of ['executive', 'color_blocks', 'cards', 'detailed', 'compact'] as const) {
			const valid = normalizeSettings(makeSettings());
			valid.alerts.morning_brief.format = fmt;
			expect(validateSettingsForSave(valid)).toBeNull();
		}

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

	it('parses Telegram preview lines and grouped card/expandable blocks across styles', () => {
		const body = [
			'📊 🔴 1 capped · 🟢 1 ready',
			'',
			'🔴 Codex Plus · 5h 100% (3h32m)',
			'🟩🟩⬜⬜⬜ Wk  27% · 73% left · 6d14h',
			'',
			'┃ 🟢 Google AI Pro',
			'┃ Wk ▰▰▰▰▰▰▱▱▱▱  55% · 45% left',
			'',
			'▸ 📊 Burn Plans & Coding Hours',
			'▸ • Codex Plus: ~5×5h · 21h span'
		].join('\n');

		const blocks = parseTelegramPreviewBlocks(body);
		expect(blocks[0]).toMatchObject({ kind: 'line', line: { kind: 'summary' } });
		expect(blocks[2]).toMatchObject({
			kind: 'line',
			line: { kind: 'header', icon: '🔴', bold: 'Codex Plus', code: '5h 100%', rest: '(3h32m)' }
		});
		expect(blocks[3]).toMatchObject({
			kind: 'line',
			line: { kind: 'color_bar', bars: '🟩🟩⬜⬜⬜', code: 'Wk  27%', rest: '73% left · 6d14h' }
		});
		expect(blocks[5]).toMatchObject({
			kind: 'card',
			lines: [
				{ kind: 'header', icon: '🟢', bold: 'Google AI Pro' },
				{ kind: 'bar', code: 'Wk ▰▰▰▰▰▰▱▱▱▱  55%', rest: '45% left' }
			]
		});
		expect(blocks[7]).toMatchObject({
			kind: 'expandable',
			headerBold: '📊 Burn Plans & Coding Hours',
			lines: [{ kind: 'bullet', bold: 'Codex Plus:', rest: '~5×5h · 21h span' }]
		});

		const classic = parseTelegramPreviewLines('5h [██████████] 100% · resets in 3h32m');
		expect(classic[0]).toMatchObject({
			kind: 'bar',
			code: '5h [██████████] 100%',
			rest: 'resets in 3h32m'
		});
	});
});
