import type { ModelRow } from './types';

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
	default: 6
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
	effortFilter: string
): ModelRow[] {
	return rows.filter((r) => {
		if (providerFilter !== 'all' && r.provider !== providerFilter) return false;
		if (modelFilterKey !== 'all' && modelKey(r.provider, r.model) !== modelFilterKey) return false;
		if (effortFilter !== 'all' && r.effort !== effortFilter) return false;
		return true;
	});
}

export function findModelRow(
	rows: ModelRow[],
	modelFilterKey: string,
	effort: string
): ModelRow | null {
	if (!rows.length) return null;
	if (!modelFilterKey) return rows[0];
	const exact = rows.find((r) => modelKey(r.provider, r.model) === modelFilterKey && r.effort === effort);
	if (exact) return exact;
	return rows.find((r) => modelKey(r.provider, r.model) === modelFilterKey) ?? rows[0];
}
