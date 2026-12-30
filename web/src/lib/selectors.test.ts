import { describe, expect, it } from 'vitest';
import {
	countProviderLogIssues,
	effortsForFilter,
	effortsForModel,
	eventMatchesBucket,
	filterModelRows,
	findBucketForModel,
	findModelRow,
	isIssueLog,
	isUnackedIssueLog,
	modelKey,
	paginateRows,
	sortModelRows,
	uniqueModels,
	uniqueProviders
} from './selectors';
import type { ActivityLog, BucketView, ModelRow } from './types';

function makeRow(
	provider: string,
	model: string,
	effort: string,
	usd = 1,
	tokens = 1200,
	pct5h = 10
): ModelRow {
	return {
		provider,
		model,
		effort,
		clients: [`${provider}-cli`],
		input_tokens: tokens - 200,
		cached_input_tokens: 0,
		output_tokens: 200,
		reasoning_tokens: 0,
		total_tokens: tokens,
		api_equiv_usd: usd,
		list_price_in_per_1m: 1,
		list_price_out_per_1m: 2,
		real_raw_in_per_1m: 1,
		real_raw_out_per_1m: 2,
		real_raw_blended_per_1m: 1.5,
		real_adj_in_per_1m: 1,
		real_adj_out_per_1m: 2,
		real_adj_blended_per_1m: 1.5,
		savings_pct: 0,
		active_hours: 1,
		events_count: 1,
		tokens_per_hour: tokens,
		pct_5h_per_hour: pct5h,
		pct_weekly_per_hour: 2,
		api_usd_per_hour: usd,
		real_usd_per_hour: usd,
		est_hours_left_5h: 5,
		est_hours_left_weekly: 20
	};
}

const sample: ModelRow[] = [
	makeRow('codex', 'gpt-6.2-sol', 'high', 20, 50_000, 15),
	makeRow('codex', 'gpt-6.2-sol', 'medium', 12, 30_000, 9),
	makeRow('codex', 'gpt-6.2-sol', 'low', 4, 10_000, 3),
	makeRow('antigravity', 'gemini-4-neon', 'xhigh', 35, 80_000, 22),
	makeRow('antigravity', 'gemini-4-neon', 'medium', 15, 40_000, 11),
	makeRow('opencode', 'deepseek-v4.1-flash', 'default', 5, 100_000, 2)
];

describe('model and effort selectors', () => {
	it('deduplicates providers and models globally and per provider', () => {
		expect(uniqueProviders(sample)).toEqual(['antigravity', 'codex', 'opencode']);
		expect(uniqueModels(sample).map((m) => m.key)).toEqual([
			'codex|gpt-6.2-sol',
			'antigravity|gemini-4-neon',
			'opencode|deepseek-v4.1-flash'
		]);
		expect(uniqueModels(sample, 'antigravity').map((m) => m.model)).toEqual(['gemini-4-neon']);
	});

	it('returns distinct ordered observed efforts strictly for the chosen model', () => {
		expect(effortsForModel(sample, 'codex', 'gpt-6.2-sol')).toEqual(['low', 'medium', 'high']);
		expect(effortsForModel(sample, 'antigravity', 'gemini-4-neon')).toEqual(['medium', 'xhigh']);
		expect(effortsForModel(sample, 'opencode', 'deepseek-v4.1-flash')).toEqual(['default']);
	});

	it('cascades filters and supports text search', () => {
		expect(effortsForFilter(sample, 'all', 'all')).toEqual([
			'low',
			'medium',
			'high',
			'xhigh',
			'default'
		]);
		expect(effortsForFilter(sample, 'antigravity', 'all')).toEqual(['medium', 'xhigh']);
		expect(filterModelRows(sample, 'codex', modelKey('codex', 'gpt-6.2-sol'), 'medium')).toHaveLength(1);
		expect(filterModelRows(sample, 'codex', 'all', 'xhigh')).toHaveLength(0);
		expect(filterModelRows(sample, 'all', 'all', 'all', 'deepseek')).toHaveLength(1);
		expect(filterModelRows(sample, 'all', 'all', 'all', 'agy-cli')).toHaveLength(0);
	});

	it('sorts and paginates rows accurately', () => {
		const byTokens = sortModelRows(sample, 'total_tokens', 'desc');
		expect(byTokens[0].model).toBe('deepseek-v4.1-flash');
		const byName = sortModelRows(sample, 'model', 'asc');
		expect(byName[0].model).toBe('deepseek-v4.1-flash');

		expect(paginateRows(sample, false, 5)).toHaveLength(5);
		expect(paginateRows(sample, true, 5)).toHaveLength(6);
	});

	it('finds exact model+effort row with safe fallback', () => {
		const exact = findModelRow(sample, 'antigravity|gemini-4-neon', 'xhigh');
		expect(exact?.model).toBe('gemini-4-neon');
		expect(exact?.effort).toBe('xhigh');
		const fallback = findModelRow(sample, 'codex|gpt-6.2-sol', 'xhigh');
		expect(fallback?.model).toBe('gpt-6.2-sol');
		expect(findModelRow([], '', '')).toBeNull();
	});
});

describe('activity log issue selectors', () => {
	const logs: ActivityLog[] = [
		{
			id: 1,
			ts: '2026-12-21T10:00:00Z',
			level: 'info',
			provider: 'codex',
			source: 'poller',
			summary: 'ok',
			details: ''
		},
		{
			id: 2,
			ts: '2026-12-21T10:01:00Z',
			level: 'warn',
			provider: 'codex',
			source: 'poller',
			summary: 'drift',
			details: ''
		},
		{
			id: 3,
			ts: '2026-12-21T10:02:00Z',
			level: 'error',
			provider: 'codex',
			source: 'alerts',
			summary: 'old err',
			details: '',
			acknowledged_at: '2026-12-21T10:05:00Z'
		},
		{
			id: 4,
			ts: '2026-12-21T10:03:00Z',
			level: 'error',
			provider: 'opencode',
			source: 'alerts',
			summary: 'reset',
			details: ''
		},
		{
			id: 5,
			ts: '2026-12-21T10:04:00Z',
			level: 'warn',
			provider: 'opencode',
			source: 'hermes',
			summary: 'acked warn',
			details: '',
			acknowledged_at: '2026-12-21T10:06:00Z'
		}
	];

	it('classifies issue logs and excludes acknowledged entries', () => {
		expect(isIssueLog(logs[0])).toBe(false);
		expect(isIssueLog(logs[1])).toBe(true);
		expect(isIssueLog(logs[2])).toBe(true);
		expect(isUnackedIssueLog(logs[1])).toBe(true);
		expect(isUnackedIssueLog(logs[2])).toBe(false);
		expect(isUnackedIssueLog(logs[3])).toBe(true);
	});

	it('counts only unacknowledged errors and warnings per provider', () => {
		expect(countProviderLogIssues(logs, 'codex')).toEqual({ errors: 0, warns: 1 });
		expect(countProviderLogIssues(logs, 'opencode')).toEqual({ errors: 1, warns: 0 });
		expect(countProviderLogIssues(logs, 'antigravity')).toEqual({ errors: 0, warns: 0 });
	});
});

describe('bucket matching for multi-bucket providers', () => {
	const makeBucket = (provider: string, bucket_group: string): BucketView => ({
		provider,
		display_name: provider,
		bucket_group,
		plan_type: 'pro',
		source: 'official_poll',
		last_updated_at: '2026-12-22T10:00:00Z',
		has_5h_window: true,
		used_5h_pct: 10,
		estimated_5h_pct: 10,
		idle_5h: false,
		has_weekly_window: true,
		used_weekly_pct: 20,
		estimated_weekly_pct: 20,
		has_monthly_window: false,
		used_monthly_pct: 0,
		external_5h_pct: 0,
		external_weekly_pct: 0,
		planner: {
			has_5h_planner: true,
			remaining_weekly_pct: 80,
			target_remaining_pct: 5,
			pct_to_burn: 75,
			learned_weekly_pct_per_5h: 20,
			confidence: 0.5,
			confidence_label: 'medium',
			exact_5h_blocks_needed: 3.75,
			full_5h_resets_needed: 4,
			realistic_5h_blocks_fit: 8,
			hours_until_weekly_reset: 72,
			underutilization_risk: false,
			start_clock_nudge: false,
			status_message: 'ok'
		}
	});

	it('isolates Antigravity Gemini models vs Claude/GPT models accurately', () => {
		expect(eventMatchesBucket('antigravity', 'gemini-models', 'gemini-4-neon')).toBe(true);
		expect(eventMatchesBucket('antigravity', 'gemini-models', 'claude-5.5-opus')).toBe(false);
		expect(eventMatchesBucket('antigravity', 'claude-and-gpt-models', 'claude-5.5-opus')).toBe(true);
		expect(eventMatchesBucket('antigravity', 'claude-and-gpt-models', 'gemini-4-neon')).toBe(false);

		const buckets = [
			makeBucket('antigravity', 'gemini-models'),
			makeBucket('antigravity', 'claude-and-gpt-models'),
			makeBucket('codex', 'codex')
		];
		expect(findBucketForModel(buckets, 'antigravity', 'claude-5.5-sonnet')?.bucket_group).toBe(
			'claude-and-gpt-models'
		);
		expect(findBucketForModel(buckets, 'antigravity', 'gemini-4-carbon')?.bucket_group).toBe(
			'gemini-models'
		);
		expect(findBucketForModel(buckets, 'codex', 'gpt-6.3-astra')?.bucket_group).toBe('codex');
	});
});
