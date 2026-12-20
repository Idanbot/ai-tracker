import type {
	ActivityLog,
	BillingSummary,
	DashboardPayload,
	RangeID,
	RuntimeSettings,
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
	dashboard: (range: RangeID) => fetchJSON<DashboardPayload>(`/api/v1/dashboard?range=${range}`),
	timeseries: (range: RangeID) => fetchJSON<TimeseriesPayload>(`/api/v1/timeseries?range=${range}`),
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
