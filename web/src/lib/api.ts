import type {
	ActivityLog,
	BillingSummary,
	DashboardPayload,
	LogCounts,
	MorningBriefConfig,
	MorningBriefPreview,
	PeriodHistoryPayload,
	ProbabilisticAnalyticsResponse,
	RangeID,
	RatiosPayload,
	RuntimeSettings,
	SpecialResetEvent,
	SpecialResetsSummary,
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
	probabilisticAnalytics: (signal?: AbortSignal) =>
		fetchJSON<ProbabilisticAnalyticsResponse>('/api/v1/analytics/probabilistic', { signal }),
	refreshProbabilisticAnalytics: () =>
		fetchJSON<ProbabilisticAnalyticsResponse>('/api/v1/analytics/refresh', { method: 'POST' }),
	periodHistory: (opts?: { provider?: string; bucket?: string; limit?: number }) => {
		const params = new URLSearchParams();
		if (opts?.provider && opts.provider !== 'all') params.set('provider', opts.provider);
		if (opts?.bucket && opts.bucket !== 'all') params.set('bucket', opts.bucket);
		if (opts?.limit) params.set('limit', String(opts.limit));
		const qs = params.toString();
		return fetchJSON<PeriodHistoryPayload>(`/api/v1/history/periods${qs ? `?${qs}` : ''}`);
	},
	specialResets: (opts?: { provider?: string; bucket?: string; limit?: number }) => {
		const params = new URLSearchParams();
		if (opts?.provider && opts.provider !== 'all') params.set('provider', opts.provider);
		if (opts?.bucket && opts.bucket !== 'all') params.set('bucket', opts.bucket);
		if (opts?.limit) params.set('limit', String(opts.limit));
		const qs = params.toString();
		return fetchJSON<{ resets: SpecialResetEvent[]; summary: SpecialResetsSummary }>(
			`/api/v1/resets/special${qs ? `?${qs}` : ''}`
		);
	},
	updateSpecialReset: (
		id: number,
		reset_kind: 'goodwill' | 'user_credit' | 'early_unscheduled',
		note = ''
	) =>
		fetchJSON<{ reset: SpecialResetEvent; summary: SpecialResetsSummary }>(
			`/api/v1/resets/special/${id}`,
			{
				method: 'PATCH',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ reset_kind, note })
			}
		),
	logs: (level: string, provider: string, limit = 100, status = 'all') => {
		const params = new URLSearchParams({ limit: String(limit), level, provider });
		if (status && status !== 'all') params.set('status', status);
		return fetchJSON<{ logs: ActivityLog[]; log_counts?: LogCounts }>(
			`/api/v1/logs?${params.toString()}`
		);
	},
	acknowledgeLog: (id: number) =>
		fetchJSON<{ acknowledged: number; log_counts?: LogCounts }>(`/api/v1/logs/${id}/acknowledge`, {
			method: 'POST'
		}),
	acknowledgeLogs: (opts?: { level?: string; provider?: string }) =>
		fetchJSON<{ acknowledged: number; log_counts?: LogCounts }>('/api/v1/logs/acknowledge', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(opts ?? {})
		}),
	deleteLog: (id: number) =>
		fetchJSON<{ deleted: number; log_counts?: LogCounts }>(`/api/v1/logs/${id}`, {
			method: 'DELETE'
		}),
	clearLogs: (opts?: { level?: string; provider?: string }) => {
		const params = new URLSearchParams();
		if (opts?.level && opts.level !== 'all' && opts.level !== 'issues') {
			params.set('level', opts.level);
		}
		if (opts?.provider && opts.provider !== 'all') {
			params.set('provider', opts.provider);
		}
		const qs = params.toString();
		return fetchJSON<{ deleted: number; log_counts?: LogCounts }>(
			`/api/v1/logs${qs ? `?${qs}` : ''}`,
			{ method: 'DELETE' }
		);
	},
	getSettings: () => fetchJSON<RuntimeSettings>('/api/v1/settings'),
	saveSettings: (settings: RuntimeSettings, opts?: { keepalive?: boolean }) =>
		fetchJSON<RuntimeSettings>('/api/v1/settings', {
			method: 'PUT',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(settings),
			keepalive: opts?.keepalive
		}),
	ratios: () => fetchJSON<RatiosPayload>('/api/v1/ratios'),
	resetBucketRatios: (provider: string, bucket: string) =>
		fetchJSON<RatiosPayload>(
			`/api/v1/ratios/${encodeURIComponent(provider)}/${encodeURIComponent(bucket)}`,
			{ method: 'DELETE' }
		),
	calibrate: (payload: Record<string, unknown>) =>
		fetchJSON<unknown>('/api/v1/calibrate', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(payload)
		}),
	pollProvider: (provider: string) =>
		fetchJSON<unknown>(`/api/v1/providers/${encodeURIComponent(provider)}/poll`, { method: 'POST' }),
	checkProviderVersion: (provider: string) =>
		fetchJSON<{ health?: unknown }>(
			`/api/v1/providers/${encodeURIComponent(provider)}/check-version`,
			{ method: 'POST' }
		),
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
	sendMorningBrief: (cfg?: MorningBriefConfig) =>
		fetchJSON<{ status?: string }>('/api/v1/alerts/morning-brief', {
			method: 'POST',
			...(cfg
				? {
						headers: { 'Content-Type': 'application/json' },
						body: JSON.stringify(cfg)
					}
				: {})
		}),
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
