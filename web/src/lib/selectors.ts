import type { ActivityLog, BucketView, ModelRow, ModelSortKey, SortDir } from './types';

export interface ModelOption {
	key: string;
	provider: string;
	model: string;
}

const EFFORT_RANK: Record<string, number> = {
	low: 1,
	medium: 2,
	high: 3,
	xhigh: 4,
	max: 5,
	ultra: 6,
	default: 7
};

export function modelKey(provider: string, model: string): string {
	return `${provider}|${model}`;
}

function compareEfforts(a: string, b: string): number {
	const ra = EFFORT_RANK[a.toLowerCase()] ?? 99;
	const rb = EFFORT_RANK[b.toLowerCase()] ?? 99;
	if (ra !== rb) return ra - rb;
	return a.localeCompare(b);
}

export function uniqueProviders(rows: ModelRow[]): string[] {
	const seen = new Set<string>();
	for (const r of rows) {
		if (r.provider) seen.add(r.provider);
	}
	return Array.from(seen).sort((a, b) => a.localeCompare(b));
}

export function uniqueModels(rows: ModelRow[], providerFilter = 'all'): ModelOption[] {
	const seen = new Set<string>();
	const out: ModelOption[] = [];
	for (const r of rows) {
		if (providerFilter !== 'all' && r.provider !== providerFilter) continue;
		const key = modelKey(r.provider, r.model);
		if (seen.has(key)) continue;
		seen.add(key);
		out.push({ key, provider: r.provider, model: r.model });
	}
	return out;
}

export function effortsForModel(rows: ModelRow[], provider: string, model: string): string[] {
	const seen = new Set<string>();
	for (const r of rows) {
		if (r.provider === provider && r.model === model) {
			seen.add(r.effort);
		}
	}
	return Array.from(seen).sort(compareEfforts);
}

export function effortsForFilter(
	rows: ModelRow[],
	providerFilter: string,
	modelFilterKey: string
): string[] {
	const seen = new Set<string>();
	for (const r of rows) {
		if (providerFilter !== 'all' && r.provider !== providerFilter) continue;
		if (modelFilterKey !== 'all' && modelKey(r.provider, r.model) !== modelFilterKey) continue;
		seen.add(r.effort);
	}
	return Array.from(seen).sort(compareEfforts);
}

export function filterModelRows(
	rows: ModelRow[],
	providerFilter: string,
	modelFilterKey: string,
	effortFilter: string,
	query = ''
): ModelRow[] {
	const q = query.trim().toLowerCase();
	return rows.filter((r) => {
		if (providerFilter !== 'all' && r.provider !== providerFilter) return false;
		if (modelFilterKey !== 'all' && modelKey(r.provider, r.model) !== modelFilterKey) return false;
		if (effortFilter !== 'all' && r.effort !== effortFilter) return false;
		if (q) {
			const hay = `${r.provider} ${r.model} ${r.effort} ${(r.clients ?? []).join(' ')}`.toLowerCase();
			if (!hay.includes(q)) return false;
		}
		return true;
	});
}

export function sortModelRows(rows: ModelRow[], key: ModelSortKey, dir: SortDir): ModelRow[] {
	const factor = dir === 'asc' ? 1 : -1;
	return [...rows].sort((a, b) => {
		if (key === 'model') {
			return a.model.localeCompare(b.model) * factor;
		}
		return ((a[key] ?? 0) - (b[key] ?? 0)) * factor;
	});
}

export function paginateRows<T>(rows: T[], expanded: boolean, limit = 5): T[] {
	if (expanded || rows.length <= limit) return rows;
	return rows.slice(0, limit);
}

export function findModelRow(
	rows: ModelRow[],
	modelFilterKey: string,
	effort: string
): ModelRow | null {
	if (!rows.length) return null;
	if (!modelFilterKey) return rows[0];
	const exact = rows.find(
		(r) => modelKey(r.provider, r.model) === modelFilterKey && r.effort === effort
	);
	if (exact) return exact;
	return rows.find((r) => modelKey(r.provider, r.model) === modelFilterKey) ?? rows[0];
}

export function isIssueLog(lg: ActivityLog): boolean {
	return lg.level === 'error' || lg.level === 'warn';
}

export function isUnackedIssueLog(lg: ActivityLog): boolean {
	return isIssueLog(lg) && !lg.acknowledged_at;
}

export function countProviderLogIssues(
	logs: ActivityLog[],
	provider: string
): { errors: number; warns: number } {
	let errors = 0;
	let warns = 0;
	for (const lg of logs) {
		if (lg.provider !== provider || lg.acknowledged_at) continue;
		if (lg.level === 'error') errors++;
		else if (lg.level === 'warn') warns++;
	}
	return { errors, warns };
}

/**
 * Mirrors backend analytics.EventMatchesBucket so multi-bucket providers (e.g. Antigravity
 * gemini-models vs claude-and-gpt-models) map models to their exact quota bucket.
 */
export function eventMatchesBucket(provider: string, bucketGroup: string, model: string): boolean {
	if (provider.toLowerCase() !== 'antigravity') return true;
	const m = model.trim().toLowerCase();
	const b = bucketGroup.trim().toLowerCase();
	const isClaudeOrGPT =
		m.includes('claude') ||
		m.includes('gpt') ||
		m.includes('opus') ||
		m.includes('sonnet') ||
		m.includes('haiku') ||
		m.includes('fable') ||
		m.startsWith('o1') ||
		m.startsWith('o3') ||
		m.startsWith('o4');
	if (b.includes('claude') || b.includes('gpt')) return isClaudeOrGPT;
	if (b.includes('gemini')) return !isClaudeOrGPT;
	return true;
}

export function findBucketForModel(
	buckets: BucketView[],
	provider: string,
	model: string
): BucketView | null {
	const exact = buckets.find(
		(b) => b.provider === provider && eventMatchesBucket(provider, b.bucket_group, model)
	);
	if (exact) return exact;
	return buckets.find((b) => b.provider === provider) ?? null;
}
