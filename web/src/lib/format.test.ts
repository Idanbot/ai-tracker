import { describe, expect, it } from 'vitest';
import {
	clampPercent,
	formatCompact,
	formatCompactUSD,
	formatCountdown,
	formatDateKeyInTZ,
	formatHours,
	formatIntRange,
	formatPct,
	formatRange,
	formatTimeTickInTZ,
	formatTokens,
	formatUSD,
	hoursElapsedInTZ,
	simulateHoursLeft,
	stepDecimalValue
} from './format';

describe('format utilities', () => {
	it('normalizes tokens across K, M, B, T, P with rollover protection', () => {
		expect(formatTokens(0)).toBe('0');
		expect(formatTokens(999)).toBe('999');
		expect(formatTokens(1_000)).toBe('1.0K');
		expect(formatTokens(12_345)).toBe('12.3K');
		expect(formatTokens(999_950)).toBe('1.00M');
		expect(formatTokens(128_400_000)).toBe('128.4M');
		expect(formatTokens(999_999_999)).toBe('1.00B');
		expect(formatTokens(1_000_000_000)).toBe('1.00B');
		expect(formatTokens(9_727_270_017)).toBe('9.73B');
		expect(formatTokens(999_999_999_999)).toBe('1.00T');
		expect(formatTokens(1_500_000_000_000)).toBe('1.50T');
		expect(formatCompact(2_500_000_000_000_000)).toBe('2.50P');
		expect(formatCompact(-1_500)).toBe('-1.5K');
	});

	it('formats USD and compact USD', () => {
		expect(formatUSD(12.345)).toBe('$12.35');
		expect(formatUSD(15_400)).toBe('$15.4K');
		expect(formatCompactUSD(1_250)).toBe('$1.3K');
		expect(formatCompactUSD(42.5)).toBe('$42.50');
	});

	it('formats percentages, countdowns, and hours', () => {
		expect(formatPct(125)).toBe('100.0%');
		expect(formatPct(-5)).toBe('0.0%');
		expect(clampPercent(150)).toBe(100);
		expect(formatHours(0.5)).toBe('30m');
		expect(formatHours(3.25)).toBe('3.3h');
		expect(formatHours(0)).toBe('—');
		const now = Date.UTC(2026, 11, 20, 12, 0, 0);
		expect(formatCountdown(new Date(now + 2 * 3600_000 + 15 * 60_000).toISOString(), now)).toBe(
			'2h 15m'
		);
		expect(formatCountdown(undefined, now)).toBe('Not started');
	});

	it('simulates hours remaining safely', () => {
		expect(simulateHoursLeft(50, 25)).toBe(2);
		expect(simulateHoursLeft(50, 0)).toBe(0);
		expect(simulateHoursLeft(-10, 5)).toBe(0);
	});

	it('steps decimal values accurately without floating point drift', () => {
		expect(stepDecimalValue('5.70', 1, '0.01', '0')).toBe(5.71);
		expect(stepDecimalValue('5.70', -1, '0.01', '0')).toBe(5.69);
		expect(stepDecimalValue(0.1, 1, 0.1, 0)).toBe(0.2);
		expect(stepDecimalValue(0, -1, 0.01, 0)).toBe(0);
		expect(stepDecimalValue(100, 1, 1, 0, 100)).toBe(100);
		expect(stepDecimalValue('', 1, '0.01', '0')).toBe(0.01);
	});

	it('formats ranges and timezone-aware dates and ticks', () => {
		expect(formatRange(16.5, 24.0, 1, '%')).toBe('16.5–24.0%');
		expect(formatRange(20, 20, 1, '%')).toBe('20.0%');
		expect(formatIntRange(2, 4)).toBe('2–4');
		expect(formatIntRange(3, 3)).toBe('3');

		const d = new Date('2026-12-28T23:30:00Z');
		expect(formatDateKeyInTZ(d, 'UTC')).toBe('2026-12-28');
		expect(formatDateKeyInTZ(d, 'Europe/Helsinki')).toBe('2026-12-29');
		expect(hoursElapsedInTZ(d, 'Europe/Helsinki')).toBeCloseTo(1.5, 1);
		expect(formatTimeTickInTZ(d, true, 'UTC')).toBe('23:30');
		expect(formatTimeTickInTZ(d, false, 'UTC')).toBe('12-28');
	});
});
