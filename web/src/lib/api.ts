import type {
	ActivityLog,
	BillingSummary,
	DashboardPayload,
	MorningBriefConfig,
	MorningBriefPreview,
	RangeID,
	RuntimeSettings,
	StaticChartsPayload,
	SubscriptionPlan,
	TimeseriesPayload
} from './types';

async function fetchJSON<T>(url: string, init?: RequestInit): Promise<T> {
	const res = await fetch(url, init);
	const data = (await res.json()) as T & { error?: string };
	if (!res.ok) {
		throw new Error(data?.error ?? `HTTP ${res.status}`);
	}
	return data;
}

export const api = {
	dashboard: (range: RangeID, signal?: AbortSignal) =>
		fetchJSON<DashboardPayload>(`/api/v1/dashboard?range=${range}`, { signal }),
	timeseries: (range: RangeID, opts?: { skipStatic?: boolean; signal?: AbortSignal }) => {
		const params = new URLSearchParams({ range });
		if (opts?.skipStatic) params.set('skip_static', '1');
		return fetchJSON<TimeseriesPayload>(`/api/v1/timeseries?${params.toString()}`, {
			signal: opts?.signal
		});
	},
	staticCharts: (signal?: AbortSignal) =>
		fetchJSON<StaticChartsPayload>('/api/v1/static-charts', { signal }),
	logs: (level: string, provider: string, limit = 100) => {
		const params = new URLSearchParams({ limit: String(limit), level, provider });
		return fetchJSON<{ logs: ActivityLog[] }>(`/api/v1/logs?${params.toString()}`);
	},
	getSettings: () => fetchJSON<RuntimeSettings>('/api/v1/settings'),
	saveSettings: (settings: RuntimeSettings) =>
		fetchJSON<RuntimeSettings>('/api/v1/settings', {
			method: 'PUT',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(settings)
		}),
	calibrate: (payload: Record<string, unknown>) =>
		fetchJSON<unknown>('/api/v1/calibrate', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(payload)
		}),
	pollProvider: (provider: string) =>
		fetchJSON<unknown>(`/api/v1/providers/${encodeURIComponent(provider)}/poll`, { method: 'POST' }),
	retryAuth: (provider: string) =>
		fetchJSON<unknown>(`/api/v1/providers/${encodeURIComponent(provider)}/retry-auth`, {
			method: 'POST'
		}),
	testAlert: () => fetchJSON<{ status?: string }>('/api/v1/alerts/test', { method: 'POST' }),
	previewMorningBrief: (cfg?: MorningBriefConfig) =>
		fetchJSON<MorningBriefPreview>('/api/v1/alerts/morning-brief/preview', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(cfg ?? {})
		}),
	sendMorningBrief: () =>
		fetchJSON<{ status?: string }>('/api/v1/alerts/morning-brief', { method: 'POST' }),
	createBillingPlan: (plan: Omit<SubscriptionPlan, 'id' | 'updated_at'>) =>
		fetchJSON<{ plan: SubscriptionPlan; plans: SubscriptionPlan[]; summary: BillingSummary }>(
			'/api/v1/billing/plans',
			{
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(plan)
			}
		),
	updateBillingPlan: (plan: SubscriptionPlan) =>
		fetchJSON<{ plans: SubscriptionPlan[]; summary: BillingSummary }>(
			`/api/v1/billing/plans/${plan.id}`,
			{
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(plan)
			}
		),
	deleteBillingPlan: (id: number) =>
		fetchJSON<{ plans: SubscriptionPlan[]; summary: BillingSummary }>(
			`/api/v1/billing/plans/${id}`,
			{ method: 'DELETE' }
		)
};
