import { describe, expect, it } from 'vitest';
import {
	effortsForFilter,
	effortsForModel,
	filterModelRows,
	findModelRow,
	modelKey,
	uniqueModels
} from './selectors';
import type { ModelRow } from './types';

function makeRow(provider: string, model: string, effort: string): ModelRow {
	return {
		provider,
		model,
		effort,
		input_tokens: 1000,
		cached_input_tokens: 0,
		output_tokens: 200,
		reasoning_tokens: 0,
		total_tokens: 1200,
		api_equiv_usd: 1,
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
		tokens_per_hour: 1200,
		pct_5h_per_hour: 10,
		pct_weekly_per_hour: 2,
		api_usd_per_hour: 1,
		real_usd_per_hour: 1,
		est_hours_left_5h: 5,
		est_hours_left_weekly: 20
	};
}

const sample: ModelRow[] = [
	makeRow('codex', 'gpt-6.2-sol', 'high'),
	makeRow('codex', 'gpt-6.2-sol', 'medium'),
	makeRow('codex', 'gpt-6.2-sol', 'low'),
	makeRow('antigravity', 'gemini-4-neon', 'xhigh'),
	makeRow('antigravity', 'gemini-4-neon', 'medium'),
	makeRow('opencode', 'deepseek-v4.1-flash', 'default')
];

describe('model and effort selectors', () => {
	it('deduplicates models globally and per provider', () => {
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

	it('cascades filter options across provider, model, and effort', () => {
		expect(effortsForFilter(sample, 'all', 'all')).toEqual([
			'low',
			'medium',
			'high',
			'xhigh',
			'default'
		]);
		expect(effortsForFilter(sample, 'antigravity', 'all')).toEqual(['medium', 'xhigh']);
		expect(effortsForFilter(sample, 'codex', modelKey('codex', 'gpt-6.2-sol'))).toEqual([
			'low',
			'medium',
			'high'
		]);
		expect(filterModelRows(sample, 'codex', modelKey('codex', 'gpt-6.2-sol'), 'medium')).toHaveLength(1);
		expect(filterModelRows(sample, 'codex', 'all', 'xhigh')).toHaveLength(0);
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
