import { describe, expect, it } from 'vitest';
import {
	clampPercent,
	formatCountdown,
	formatHours,
	formatPct,
	formatTimeAgo,
	formatTokens,
	formatUSD,
	simulateHoursLeft
} from './format';

describe('format helpers', () => {
	it('formats countdowns including epoch idle and days', () => {
		const now = Date.UTC(2026, 11, 20, 12, 0, 0);
		expect(formatCountdown(undefined, now)).toBe('Not started');
		expect(formatCountdown('1970-01-01T00:00:00Z', now)).toBe('Idle (full)');
		expect(formatCountdown(new Date(now - 5000).toISOString(), now)).toBe('Resetting soon');
		expect(formatCountdown(new Date(now + 2 * 86400_000 + 3 * 3600_000 + 15 * 60_000).toISOString(), now)).toBe(
			'2d 3h 15m'
		);
		expect(formatCountdown(new Date(now + 4 * 3600_000 + 22 * 60_000).toISOString(), now)).toBe('4h 22m');
		expect(formatCountdown(new Date(now + 125_000).toISOString(), now)).toBe('2m 05s');
	});

	it('formats tokens, currency, percentages, and hours', () => {
		expect(formatTokens(2_540_000)).toBe('2.54M');
		expect(formatTokens(18_400)).toBe('18.4K');
		expect(formatTokens(420)).toBe('420');
		expect(formatUSD(12.3456)).toBe('$12.35');
		expect(formatUSD(0.625, 3)).toBe('$0.625');
		expect(formatPct(44.24)).toBe('44.2%');
		expect(formatPct(120)).toBe('100.0%');
		expect(formatHours(0.5)).toBe('30m');
		expect(formatHours(2.34)).toBe('2.3h');
		expect(formatHours(0)).toBe('—');
	});

	it('computes what-if simulated coding hours and clamps percent', () => {
		expect(simulateHoursLeft(60, 20)).toBe(3);
		expect(simulateHoursLeft(60, 0)).toBe(0);
		expect(clampPercent(-5)).toBe(0);
		expect(clampPercent(150)).toBe(100);
	});

	it('formats relative time ago strings cleanly', () => {
		const now = Date.UTC(2026, 11, 20, 12, 0, 0);
		expect(formatTimeAgo(undefined, now)).toBe('never');
		expect(formatTimeAgo(new Date(now - 3_000).toISOString(), now)).toBe('just now');
		expect(formatTimeAgo(new Date(now - 42_000).toISOString(), now)).toBe('42s ago');
		expect(formatTimeAgo(new Date(now - 15 * 60_000).toISOString(), now)).toBe('15m ago');
		expect(formatTimeAgo(new Date(now - 5 * 3600_000).toISOString(), now)).toBe('5h ago');
		expect(formatTimeAgo(new Date(now - 3 * 86400_000).toISOString(), now)).toBe('3d ago');
	});
});
