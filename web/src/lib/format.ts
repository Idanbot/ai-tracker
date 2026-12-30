const COMPACT_UNITS = ['', 'K', 'M', 'B', 'T', 'P', 'E'] as const;

export function formatCompact(n: number): string {
	if (!Number.isFinite(n) || n === 0) return '0';
	const neg = n < 0;
	let val = Math.abs(n);
	if (val < 1000) {
		const s = Math.round(val).toString();
		return neg && s !== '0' ? `-${s}` : s;
	}
	let unitIdx = 0;
	while (val >= 1000 && unitIdx < COMPACT_UNITS.length - 1) {
		val /= 1000;
		unitIdx++;
	}
	let decimals = unitIdx === 1 || val >= 100 ? 1 : 2;
	const factor = Math.pow(10, decimals);
	const rounded = Math.round(val * factor) / factor;
	if (rounded >= 1000 && unitIdx < COMPACT_UNITS.length - 1) {
		val = rounded / 1000;
		unitIdx++;
		decimals = 2;
	}
	const out = `${val.toFixed(decimals)}${COMPACT_UNITS[unitIdx]}`;
	return neg ? `-${out}` : out;
}

export function formatTokens(n: number): string {
	if (!Number.isFinite(n) || n <= 0) return '0';
	return formatCompact(n);
}

export function formatUSD(n: number, decimals = 2): string {
	if (!Number.isFinite(n)) return '$0.00';
	if (Math.abs(n) >= 10_000) {
		return n < 0 ? `-$${formatCompact(-n)}` : `$${formatCompact(n)}`;
	}
	return n < 0 ? `-$${(-n).toFixed(decimals)}` : `$${n.toFixed(decimals)}`;
}

export function formatCompactUSD(n: number): string {
	if (!Number.isFinite(n)) return '$0.00';
	if (Math.abs(n) >= 1000) {
		return n < 0 ? `-$${formatCompact(-n)}` : `$${formatCompact(n)}`;
	}
	return formatUSD(n);
}

export function formatCountdown(isoTarget: string | undefined, nowMs: number): string {
	if (!isoTarget) return 'Not started';
	const target = Date.parse(isoTarget);
	if (!Number.isFinite(target) || target < Date.UTC(1972, 0, 1)) return 'Idle (full)';
	const diffSec = Math.floor((target - nowMs) / 1000);
	if (diffSec <= 0) return 'Resetting soon';
	const days = Math.floor(diffSec / 86400);
	const hours = Math.floor((diffSec % 86400) / 3600);
	const mins = Math.floor((diffSec % 3600) / 60);
	const secs = diffSec % 60;
	if (days > 0) return `${days}d ${hours}h ${mins}m`;
	if (hours > 0) return `${hours}h ${mins}m`;
	return `${mins}m ${String(secs).padStart(2, '0')}s`;
}

export function formatPct(n: number, decimals = 1): string {
	if (!Number.isFinite(n)) return '0.0%';
	return `${Math.max(0, Math.min(100, n)).toFixed(decimals)}%`;
}

export function formatHours(h: number): string {
	if (!Number.isFinite(h) || h <= 0) return '—';
	if (h < 1) return `${Math.round(h * 60)}m`;
	return `${h.toFixed(1)}h`;
}

export function simulateHoursLeft(remainingPct: number, pctPerHour: number): number {
	if (
		!Number.isFinite(remainingPct) ||
		!Number.isFinite(pctPerHour) ||
		remainingPct <= 0 ||
		pctPerHour <= 0
	) {
		return 0;
	}
	return remainingPct / pctPerHour;
}

export function clampPercent(v: number): number {
	if (!Number.isFinite(v)) return 0;
	return Math.max(0, Math.min(100, v));
}

export function formatTimeAgo(iso: string | undefined, nowMs: number): string {
	if (!iso) return 'never';
	const ts = Date.parse(iso);
	if (!Number.isFinite(ts)) return 'unknown';
	const diffSec = Math.max(0, Math.floor((nowMs - ts) / 1000));
	if (diffSec < 10) return 'just now';
	if (diffSec < 60) return `${diffSec}s ago`;
	const mins = Math.floor(diffSec / 60);
	if (mins < 60) return `${mins}m ago`;
	const hours = Math.floor(mins / 60);
	if (hours < 24) return `${hours}h ago`;
	const days = Math.floor(hours / 24);
	return `${days}d ago`;
}

export function sourceLabel(src: string): string {
	switch (src) {
		case 'official_poll':
			return 'Official CLI';
		case 'manual_calibration':
			return 'Calibrated';
		case 'passive_header':
			return 'Passive header';
		case 'local_jsonl':
			return 'Local JSONL';
		default:
			return 'Estimated';
	}
}

export function stepDecimalValue(
	current: string | number,
	delta: 1 | -1,
	stepAttr?: string | number | null,
	minAttr?: string | number | null,
	maxAttr?: string | number | null
): number {
	const parsedStep = stepAttr === 'any' || stepAttr === undefined || stepAttr === null || stepAttr === '' ? 1 : Number(stepAttr);
	const step = Number.isFinite(parsedStep) && parsedStep > 0 ? parsedStep : 1;
	const parsedCur = Number(current);
	const base = Number.isFinite(parsedCur) ? parsedCur : minAttr !== undefined && minAttr !== null && minAttr !== '' && Number.isFinite(Number(minAttr)) ? Number(minAttr) : 0;

	const stepStr = step.toString();
	const decMatch = stepStr.includes('e-')
		? Number(stepStr.split('e-')[1])
		: (stepStr.split('.')[1]?.length ?? 0);
	const scale = Math.pow(10, Math.min(6, decMatch));
	let next = Math.round((base + delta * step) * scale) / scale;

	if (minAttr !== undefined && minAttr !== null && minAttr !== '' && Number.isFinite(Number(minAttr))) {
		next = Math.max(Number(minAttr), next);
	}
	if (maxAttr !== undefined && maxAttr !== null && maxAttr !== '' && Number.isFinite(Number(maxAttr))) {
		next = Math.min(Number(maxAttr), next);
	}
	return next;
}

export function formatRange(low: number, high: number, decimals = 1, suffix = ''): string {
	if (!Number.isFinite(low) || !Number.isFinite(high)) return '—';
	const lo = Math.min(low, high);
	const hi = Math.max(low, high);
	const loStr = lo.toFixed(decimals);
	const hiStr = hi.toFixed(decimals);
	if (loStr === hiStr) return `${loStr}${suffix}`;
	return `${loStr}–${hiStr}${suffix}`;
}

export function formatIntRange(low: number, high: number): string {
	if (!Number.isFinite(low) || !Number.isFinite(high)) return '0';
	const lo = Math.round(Math.min(low, high));
	const hi = Math.round(Math.max(low, high));
	return lo === hi ? String(lo) : `${lo}–${hi}`;
}

export function formatDateKeyInTZ(date: Date, timeZone = 'UTC'): string {
	try {
		const parts = new Intl.DateTimeFormat('en-CA', {
			timeZone,
			year: 'numeric',
			month: '2-digit',
			day: '2-digit'
		}).formatToParts(date);
		const y = parts.find((p) => p.type === 'year')?.value;
		const m = parts.find((p) => p.type === 'month')?.value;
		const d = parts.find((p) => p.type === 'day')?.value;
		if (y && m && d) return `${y}-${m}-${d}`;
	} catch {
		// Fall back to UTC if invalid timezone name.
	}
	return date.toISOString().slice(0, 10);
}

export function hoursElapsedInTZ(date: Date, timeZone = 'UTC'): number {
	try {
		const parts = new Intl.DateTimeFormat('en-GB', {
			timeZone,
			hour: '2-digit',
			minute: '2-digit',
			hour12: false
		}).formatToParts(date);
		const h = Number(parts.find((p) => p.type === 'hour')?.value ?? '0');
		const m = Number(parts.find((p) => p.type === 'minute')?.value ?? '0');
		if (Number.isFinite(h) && Number.isFinite(m)) {
			return Math.max(0.5, (h % 24) + m / 60);
		}
	} catch {
		// Fall back to UTC.
	}
	return Math.max(0.5, date.getUTCHours() + date.getUTCMinutes() / 60);
}

export function formatTimeTickInTZ(date: Date, shortSpan: boolean, timeZone = 'UTC'): string {
	try {
		if (shortSpan) {
			return new Intl.DateTimeFormat('en-GB', {
				timeZone,
				hour: '2-digit',
				minute: '2-digit',
				hour12: false
			}).format(date);
		}
		return new Intl.DateTimeFormat('en-US', {
			timeZone,
			month: '2-digit',
			day: '2-digit'
		})
			.format(date)
			.replace('/', '-');
	} catch {
		if (shortSpan) {
			return `${String(date.getUTCHours()).padStart(2, '0')}:${String(date.getUTCMinutes()).padStart(2, '0')}`;
		}
		return date.toISOString().slice(5, 10);
	}
}
