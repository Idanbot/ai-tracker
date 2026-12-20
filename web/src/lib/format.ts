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

export function formatTokens(n: number): string {
	if (!Number.isFinite(n) || n <= 0) return '0';
	if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
	if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
	return Math.round(n).toString();
}

export function formatUSD(n: number, decimals = 2): string {
	if (!Number.isFinite(n)) return '$0.00';
	return `$${n.toFixed(decimals)}`;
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

export function simulateHoursLeft(
	remainingPct: number,
	pctPerHour: number
): number {
	if (!Number.isFinite(remainingPct) || !Number.isFinite(pctPerHour) || remainingPct <= 0 || pctPerHour <= 0) {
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
