<script lang="ts">
	import { AlertTriangle, CheckCircle2 } from '@lucide/svelte';
	import type { Component } from 'svelte';
	import { onMount } from 'svelte';

	import { api } from '$lib/api';
	import AlertsHealthTab from '$lib/components/AlertsHealthTab.svelte';
	import BillingModal from '$lib/components/BillingModal.svelte';
	import CalibrateModal from '$lib/components/CalibrateModal.svelte';
	import DetailsModal from '$lib/components/DetailsModal.svelte';
	import Header from '$lib/components/Header.svelte';
	import ModelsTab from '$lib/components/ModelsTab.svelte';
	import QuotaCard from '$lib/components/QuotaCard.svelte';
	import SettingsTab from '$lib/components/SettingsTab.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import WhatIfSimulator from '$lib/components/WhatIfSimulator.svelte';
	import { countProviderLogIssues } from '$lib/selectors';
	import { createThemeState, runViewTransition } from '$lib/theme.svelte';
	import type {
		ActivityLog,
		AlertRecord,
		BucketView,
		ConnectedClient,
		DashboardPayload,
		LogCounts,
		RangeID,
		RuntimeSettings,
		StaticChartsPayload,
		SubscriptionPlan,
		TabID,
		TimeseriesPayload
	} from '$lib/types';

	type ChartsProps = {
		data: TimeseriesPayload | null;
		staticData: StaticChartsPayload | null;
		loading: boolean;
		staticLoading: boolean;
		models: DashboardPayload['models'];
		roi: DashboardPayload['roi'];
		buckets: DashboardPayload['buckets'];
		rangeDays: RangeID;
	};

	const themeState = createThemeState();

	let activeTab = $state<TabID>('overview');
	let rangeDays = $state<RangeID>('30d');
	let dashboard = $state<DashboardPayload | null>(null);
	let timeseries = $state<TimeseriesPayload | null>(null);
	let staticCharts = $state<StaticChartsPayload | null>(null);
	let tsLoading = $state<boolean>(false);
	let staticLoading = $state<boolean>(false);
	let ChartsComponent = $state<Component<ChartsProps> | null>(null);
	let settings = $state<RuntimeSettings | null>(null);
	let loading = $state<boolean>(true);
	let syncing = $state<boolean>(false);
	let connected = $state<boolean>(true);
	let lastSyncedAt = $state<string>('');
	let statusNotice = $state<string>('');
	let errorNotice = $state<string>('');
	let nowMs = $state<number>(Date.now());
	let savingSettings = $state<boolean>(false);
	let pollingProvider = $state<string>('');

	// Request ordering & cancellation to eliminate race conditions on rapid range switches.
	let dashReqId = 0;
	let tsReqId = 0;
	let staticReqId = 0;
	let dashAbort: AbortController | null = null;
	let tsAbort: AbortController | null = null;

	// Pricing row creation state
	let newPriceProvider = $state<string>('opencode');
	let newPriceModel = $state<string>('');
	let newPriceIn = $state<string>('0.5');
	let newPriceCached = $state<string>('0.1');
	let newPriceOut = $state<string>('2.0');

	// Modals
	let billingDialog = $state<HTMLDialogElement | null>(null);
	let calDialog = $state<HTMLDialogElement | null>(null);
	let calProvider = $state<string>('opencode');
	let calBucket = $state<string>('opencode-go');
	let cal5h = $state<string>('25');
	let calWeekly = $state<string>('40');
	let calMonthly = $state<string>('55');
	let calSubmitting = $state<boolean>(false);

	let detailsDialog = $state<HTMLDialogElement | null>(null);
	let detailsMode = $state<'list' | 'log' | 'alert'>('list');
	let selectedLog = $state<ActivityLog | null>(null);
	let selectedAlert = $state<AlertRecord | null>(null);
	let modalLogs = $state<ActivityLog[]>([]);
	let modalLogsLoading = $state<boolean>(false);
	let busyLogAction = $state<boolean>(false);
	let logLevelFilter = $state<string>('all');
	let logProviderFilter = $state<string>('all');
	let logStatusFilter = $state<string>('all');

	function flash(msg: string, isError = false) {
		if (isError) {
			errorNotice = msg;
			statusNotice = '';
		} else {
			statusNotice = msg;
			errorNotice = '';
		}
		window.setTimeout(() => {
			if (statusNotice === msg) statusNotice = '';
			if (errorNotice === msg) errorNotice = '';
		}, 5000);
	}

	function isAbortError(err: unknown): boolean {
		return err instanceof DOMException && err.name === 'AbortError';
	}

	async function ensureChartsComponent() {
		if (!ChartsComponent) {
			const mod = await import('$lib/components/ChartsSection.svelte');
			ChartsComponent = mod.default;
		}
	}

	async function loadDashboard(targetRange: RangeID = rangeDays) {
		const reqId = ++dashReqId;
		dashAbort?.abort();
		const controller = new AbortController();
		dashAbort = controller;
		syncing = true;
		try {
			const data = await api.dashboard(targetRange, controller.signal);
			if (reqId !== dashReqId) return;
			dashboard = data;
			connected = true;
			lastSyncedAt = new Date().toISOString();
		} catch (e) {
			if (isAbortError(e) || reqId !== dashReqId) return;
			connected = false;
			flash(`Failed to load dashboard: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			if (reqId === dashReqId) {
				syncing = false;
				loading = false;
			}
		}
	}

	async function loadTimeseries(targetRange: RangeID = rangeDays) {
		const reqId = ++tsReqId;
		tsAbort?.abort();
		const controller = new AbortController();
		tsAbort = controller;
		tsLoading = true;
		try {
			await ensureChartsComponent();
			const res = await api.timeseries(targetRange, { skipStatic: true, signal: controller.signal });
			if (reqId !== tsReqId) return;
			timeseries = res;
		} catch (e) {
			if (isAbortError(e) || reqId !== tsReqId) return;
			// Leave previous series visible; dashboard cards stay usable.
		} finally {
			if (reqId === tsReqId) tsLoading = false;
		}
	}

	async function loadStaticCharts() {
		const reqId = ++staticReqId;
		staticLoading = true;
		try {
			await ensureChartsComponent();
			const res = await api.staticCharts();
			if (reqId !== staticReqId) return;
			staticCharts = res;
		} catch {
			// Keep previous static snapshots visible.
		} finally {
			if (reqId === staticReqId) staticLoading = false;
		}
	}

	function normalizeSettings(rs: RuntimeSettings): RuntimeSettings {
		for (const key of Object.keys(rs.providers)) {
			if (rs.providers[key].poll_interval_minutes === undefined) {
				rs.providers[key].poll_interval_minutes = 0;
			}
		}
		if (rs.alerts.morning_brief && !Array.isArray(rs.alerts.morning_brief.providers)) {
			rs.alerts.morning_brief.providers = [];
		}
		return rs;
	}

	async function loadSettings() {
		try {
			settings = normalizeSettings(await api.getSettings());
		} catch (e) {
			flash(`Failed to load settings: ${e instanceof Error ? e.message : String(e)}`, true);
		}
	}

	async function refreshAll() {
		await Promise.all([
			loadDashboard(rangeDays),
			loadTimeseries(rangeDays),
			loadStaticCharts(),
			activeTab === 'settings' ? loadSettings() : Promise.resolve()
		]);
	}

	function selectTab(tab: TabID) {
		runViewTransition(() => {
			activeTab = tab;
		});
		if (tab === 'settings' && !settings) {
			void loadSettings();
		}
		if (tab === 'overview' || tab === 'models') {
			if (!timeseries && !tsLoading) void loadTimeseries(rangeDays);
			if (!staticCharts && !staticLoading) void loadStaticCharts();
		}
	}

	function selectRange(next: RangeID) {
		if (next === rangeDays && !syncing) return;
		// Update synchronously BEFORE firing requests so stale clicks/view transitions never lag behind.
		rangeDays = next;
		void loadDashboard(next);
		void loadTimeseries(next);
	}

	function healthFor(provider: string) {
		return dashboard?.health.find((h) => h.provider === provider) ?? null;
	}

	function clientsFor(provider: string): ConnectedClient[] {
		return (dashboard?.connected_clients ?? []).filter((c) => c.provider === provider);
	}

	function providerLogIssues(provider: string): { errors: number; warns: number } {
		return countProviderLogIssues(dashboard?.logs ?? [], provider);
	}

	function providerLiveState(provider: string): 'polling' | 'error' | 'stale' | 'live' {
		if (pollingProvider === provider) return 'polling';
		const h = healthFor(provider);
		if (h && (h.circuit_open || !h.auth_ok)) return 'error';
		const issues = providerLogIssues(provider);
		if (issues.errors > 0 || h?.schema_drift_detected) return 'error';
		if (h?.last_success_at) {
			const ageMs = nowMs - Date.parse(h.last_success_at);
			if (Number.isFinite(ageMs) && ageMs > 2 * 3600_000) return 'stale';
		}
		return 'live';
	}

	async function triggerPoll(provider: string) {
		pollingProvider = provider;
		try {
			await api.pollProvider(provider);
			flash(`Polled ${provider} successfully.`);
			await Promise.all([loadDashboard(rangeDays), loadTimeseries(rangeDays), loadStaticCharts()]);
		} catch (e) {
			flash(`Poll failed for ${provider}: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			pollingProvider = '';
		}
	}

	async function retryAuth(provider: string) {
		pollingProvider = provider;
		try {
			await api.retryAuth(provider);
			flash(`Auth circuit breaker cleared for ${provider}.`);
			await loadDashboard(rangeDays);
		} catch (e) {
			flash(`Auth retry failed for ${provider}: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			pollingProvider = '';
		}
	}

	function openCalibrate(b: BucketView) {
		calProvider = b.provider;
		calBucket = b.bucket_group;
		cal5h = String(Math.round(b.estimated_5h_pct));
		calWeekly = String(Math.round(b.estimated_weekly_pct));
		calMonthly = String(Math.round(b.used_monthly_pct));
		calDialog?.showModal();
	}

	async function submitCalibration(event: SubmitEvent) {
		event.preventDefault();
		calSubmitting = true;
		try {
			const payload: Record<string, unknown> = { provider: calProvider, bucket_group: calBucket };
			if (cal5h.trim() !== '') payload.used_5h_pct = Number(cal5h);
			if (calWeekly.trim() !== '') payload.used_weekly_pct = Number(calWeekly);
			if (calProvider === 'opencode' && calMonthly.trim() !== '') {
				payload.used_monthly_pct = Number(calMonthly);
			}
			await api.calibrate(payload);
			calDialog?.close();
			flash(`Calibrated ${calProvider} (${calBucket}).`);
			await Promise.all([loadDashboard(rangeDays), loadTimeseries(rangeDays), loadStaticCharts()]);
		} catch (e) {
			flash(`Calibration failed: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			calSubmitting = false;
		}
	}

	async function saveSettings(event: SubmitEvent) {
		event.preventDefault();
		if (!settings) return;
		savingSettings = true;
		try {
			settings = normalizeSettings(await api.saveSettings(settings));
			flash('Settings saved and poll schedule updated.');
			await loadDashboard(rangeDays);
		} catch (e) {
			flash(`Failed to save settings: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			savingSettings = false;
		}
	}

	function addPricingRow(provider?: string, model?: string) {
		if (!settings) return;
		const prov = (provider ?? newPriceProvider).trim().toLowerCase();
		const mod = (model ?? newPriceModel).trim();
		if (!prov || !mod) return;
		if (
			settings.model_pricing.some(
				(r) => r.provider.toLowerCase() === prov && r.model.toLowerCase() === mod.toLowerCase()
			)
		) {
			flash(`Pricing row for ${prov}/${mod} already exists.`);
			return;
		}
		settings.model_pricing = [
			...settings.model_pricing,
			{
				provider: prov,
				model: mod,
				input_per_1m: Number(newPriceIn) || 0,
				cached_input_per_1m: Number(newPriceCached) || 0,
				output_per_1m: Number(newPriceOut) || 0,
				reasoning_per_1m: Number(newPriceOut) || 0
			}
		];
		if (!model) newPriceModel = '';
		flash(`Added ${prov}/${mod} — click Save Settings to persist.`);
	}

	function removePricingRow(idx: number) {
		if (!settings) return;
		settings.model_pricing = settings.model_pricing.filter((_, i) => i !== idx);
	}

	function applyLogCounts(next?: LogCounts) {
		if (next && dashboard) {
			dashboard.log_counts = next;
		}
	}

	async function loadModalLogs() {
		modalLogsLoading = true;
		try {
			const res = await api.logs(logLevelFilter, logProviderFilter, 100, logStatusFilter);
			modalLogs = res.logs ?? [];
			applyLogCounts(res.log_counts);
		} catch (e) {
			flash(`Failed to load logs: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			modalLogsLoading = false;
		}
	}

	async function refreshAfterLogMutation() {
		const jobs: Promise<unknown>[] = [loadDashboard(rangeDays)];
		if (detailsDialog?.open && detailsMode === 'list') {
			jobs.push(loadModalLogs());
		}
		await Promise.all(jobs);
	}

	function activeLogMutationFilter(): { level?: string; provider?: string } {
		const opts: { level?: string; provider?: string } = {};
		if (logLevelFilter === 'warn' || logLevelFilter === 'error') {
			opts.level = logLevelFilter;
		}
		if (logProviderFilter !== 'all') {
			opts.provider = logProviderFilter;
		}
		return opts;
	}

	async function acknowledgeLog(entry: ActivityLog) {
		if (busyLogAction) return;
		busyLogAction = true;
		try {
			const res = await api.acknowledgeLog(entry.id);
			applyLogCounts(res.log_counts);
			if (selectedLog?.id === entry.id) {
				selectedLog = { ...selectedLog, acknowledged_at: new Date().toISOString() };
			}
			flash(`Acknowledged ${entry.provider} ${entry.level}.`);
			await refreshAfterLogMutation();
		} catch (e) {
			flash(`Failed to acknowledge log: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			busyLogAction = false;
		}
	}

	async function acknowledgeAllLogs() {
		if (busyLogAction) return;
		busyLogAction = true;
		try {
			const res = await api.acknowledgeLogs();
			applyLogCounts(res.log_counts);
			flash(`Acknowledged ${res.acknowledged} warning(s)/error(s).`);
			await refreshAfterLogMutation();
		} catch (e) {
			flash(`Failed to acknowledge logs: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			busyLogAction = false;
		}
	}

	async function acknowledgeFilteredLogs() {
		if (busyLogAction) return;
		busyLogAction = true;
		try {
			const res = await api.acknowledgeLogs(activeLogMutationFilter());
			applyLogCounts(res.log_counts);
			flash(`Acknowledged ${res.acknowledged} matching warning(s)/error(s).`);
			await refreshAfterLogMutation();
		} catch (e) {
			flash(`Failed to acknowledge logs: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			busyLogAction = false;
		}
	}

	async function deleteLog(entry: ActivityLog) {
		if (busyLogAction) return;
		busyLogAction = true;
		try {
			const res = await api.deleteLog(entry.id);
			applyLogCounts(res.log_counts);
			if (detailsMode === 'log' && selectedLog?.id === entry.id) {
				selectedLog = null;
				detailsDialog?.close();
			}
			flash(`Cleared ${entry.provider} ${entry.level}.`);
			await refreshAfterLogMutation();
		} catch (e) {
			flash(`Failed to clear log: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			busyLogAction = false;
		}
	}

	async function clearWarningsErrors() {
		if (busyLogAction) return;
		busyLogAction = true;
		try {
			const res = await api.clearLogs();
			applyLogCounts(res.log_counts);
			flash(`Cleared ${res.deleted} warning(s)/error(s).`);
			await refreshAfterLogMutation();
		} catch (e) {
			flash(`Failed to clear warnings & errors: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			busyLogAction = false;
		}
	}

	async function clearFilteredLogs() {
		if (busyLogAction) return;
		busyLogAction = true;
		try {
			const res = await api.clearLogs(activeLogMutationFilter());
			applyLogCounts(res.log_counts);
			flash(`Cleared ${res.deleted} matching warning(s)/error(s).`);
			await refreshAfterLogMutation();
		} catch (e) {
			flash(`Failed to clear logs: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			busyLogAction = false;
		}
	}

	function openLogsModal(provider = 'all', level = 'all') {
		detailsMode = 'list';
		selectedLog = null;
		selectedAlert = null;
		logProviderFilter = provider;
		logLevelFilter = level;
		logStatusFilter = 'all';
		detailsDialog?.showModal();
		void loadModalLogs();
	}

	function openLogDetails(entry: ActivityLog) {
		detailsMode = 'log';
		selectedLog = entry;
		selectedAlert = null;
		detailsDialog?.showModal();
	}

	function openAlertDetails(entry: AlertRecord) {
		detailsMode = 'alert';
		selectedAlert = entry;
		selectedLog = null;
		detailsDialog?.showModal();
	}

	async function sendTestAlert() {
		try {
			const body = await api.testAlert();
			flash(`Test alert status: ${body.status ?? 'ok'}.`);
			await loadDashboard(rangeDays);
		} catch (e) {
			flash(`Test alert error: ${e instanceof Error ? e.message : String(e)}`, true);
		}
	}

	async function sendMorningBrief() {
		try {
			const body = await api.sendMorningBrief();
			flash(`Morning brief status: ${body.status ?? 'ok'}.`);
			await loadDashboard(rangeDays);
		} catch (e) {
			flash(`Morning brief error: ${e instanceof Error ? e.message : String(e)}`, true);
		}
	}

	async function createBillingPlan(plan: Omit<SubscriptionPlan, 'id' | 'updated_at'>) {
		try {
			const res = await api.createBillingPlan(plan);
			if (dashboard) {
				dashboard.billing_plans = res.plans;
				dashboard.billing_summary = res.summary;
			}
			flash(`Saved ${plan.provider} (${plan.plan_name}) period.`);
			await Promise.all([loadDashboard(rangeDays), loadStaticCharts()]);
		} catch (e) {
			flash(`Failed to add plan: ${e instanceof Error ? e.message : String(e)}`, true);
		}
	}

	async function updateBillingPlan(plan: SubscriptionPlan) {
		try {
			const res = await api.updateBillingPlan(plan);
			if (dashboard) {
				dashboard.billing_plans = res.plans;
				dashboard.billing_summary = res.summary;
			}
			flash(`Updated ${plan.provider} (${plan.plan_name}).`);
			await Promise.all([loadDashboard(rangeDays), loadStaticCharts()]);
		} catch (e) {
			flash(`Failed to update plan: ${e instanceof Error ? e.message : String(e)}`, true);
		}
	}

	async function toggleBillingPresent(plan: SubscriptionPlan) {
		try {
			const nextPresent = !plan.is_present;
			const updated: SubscriptionPlan = {
				...plan,
				is_present: nextPresent,
				end_month: nextPresent ? '' : new Date().toISOString().slice(0, 7)
			};
			const res = await api.updateBillingPlan(updated);
			if (dashboard) {
				dashboard.billing_plans = res.plans;
				dashboard.billing_summary = res.summary;
			}
			flash(`Updated ${plan.provider} (${plan.plan_name}) status.`);
			await Promise.all([loadDashboard(rangeDays), loadStaticCharts()]);
		} catch (e) {
			flash(`Failed to update plan: ${e instanceof Error ? e.message : String(e)}`, true);
		}
	}

	async function deleteBillingPlan(id: number) {
		try {
			const res = await api.deleteBillingPlan(id);
			if (dashboard) {
				dashboard.billing_plans = res.plans;
				dashboard.billing_summary = res.summary;
			}
			flash('Deleted subscription period.');
			await Promise.all([loadDashboard(rangeDays), loadStaticCharts()]);
		} catch (e) {
			flash(`Failed to delete plan: ${e instanceof Error ? e.message : String(e)}`, true);
		}
	}

	onMount(() => {
		const cleanupTheme = themeState.init();
		void loadDashboard(rangeDays);
		// Load LayerChart + static panels on first scroll/interaction or after initial paint settles
		// so initial hydration and mobile/desktop TBT stay near zero.
		let startedCharts = false;
		const startCharts = () => {
			if (startedCharts) return;
			startedCharts = true;
			window.removeEventListener('scroll', onInteract);
			window.removeEventListener('pointerdown', onInteract);
			window.removeEventListener('keydown', onInteract);
			void (async () => {
				await ensureChartsComponent();
				await Promise.all([loadTimeseries(rangeDays), loadStaticCharts()]);
			})();
		};
		const onInteract = () => startCharts();
		window.addEventListener('scroll', onInteract, { passive: true, once: true });
		window.addEventListener('pointerdown', onInteract, { passive: true, once: true });
		window.addEventListener('keydown', onInteract, { once: true });
		const chartTimer = window.setTimeout(() => startCharts(), 2600);
		const tick = window.setInterval(() => {
			nowMs = Date.now();
		}, 1000);
		const poll = window.setInterval(() => {
			void loadDashboard(rangeDays);
		}, 60_000);
		return () => {
			cleanupTheme();
			window.removeEventListener('scroll', onInteract);
			window.removeEventListener('pointerdown', onInteract);
			window.removeEventListener('keydown', onInteract);
			dashAbort?.abort();
			tsAbort?.abort();
			window.clearTimeout(chartTimer);
			window.clearInterval(tick);
			window.clearInterval(poll);
		};
	});
</script>

<a href="#main-content" class="skip-link">Skip to main content</a>

<div class="min-h-screen bg-background text-foreground">
	<Header
		{activeTab}
		{rangeDays}
		{connected}
		{syncing}
		{lastSyncedAt}
		{nowMs}
		logCounts={dashboard?.log_counts}
		theme={themeState.value}
		onSelectTab={selectTab}
		onSelectRange={selectRange}
		onRefresh={() => void refreshAll()}
		onCycleTheme={() => themeState.cycle()}
	/>

	<main id="main-content" tabindex="-1" class="mx-auto min-h-[70vh] max-w-7xl space-y-6 px-4 py-6 sm:px-6">
		{#if statusNotice}
			<div
				role="status"
				aria-live="polite"
				class="semantic-success flex items-center gap-2 rounded-xl border px-4 py-2.5 text-sm"
			>
				<CheckCircle2 class="h-4 w-4 shrink-0" aria-hidden="true" />
				{statusNotice}
			</div>
		{/if}
		{#if errorNotice}
			<div
				role="alert"
				class="semantic-danger flex items-center gap-2 rounded-xl border px-4 py-2.5 text-sm"
			>
				<AlertTriangle class="h-4 w-4 shrink-0" aria-hidden="true" />
				{errorNotice}
			</div>
		{/if}

		{#if activeTab === 'overview'}
			<section aria-labelledby="quotas-heading" class="space-y-4">
				<div>
					<h2 id="quotas-heading" class="text-lg font-semibold text-foreground">
						Live Quotas &amp; Reset Timers
					</h2>
					<p class="min-h-[1.25rem] text-sm text-muted-foreground">
						Official hourly snapshots with jittered polling, forward token estimates, and external drift separation.
						{#if dashboard}
							Active hours:
							<span class="tabular-nums font-medium text-foreground">
								{String(dashboard.active_hours.start_hour).padStart(2, '0')}:00–{dashboard.active_hours.end_hour === 24 ? '00:00' : `${String(dashboard.active_hours.end_hour).padStart(2, '0')}:00`}
							</span>
							({dashboard.timezone}).
						{/if}
					</p>
				</div>

				{#if loading}
					<div class="grid gap-4 md:grid-cols-2">
						{#each [1, 2, 3, 4] as idx (idx)}
							<Card class="min-h-[20.5rem] p-5">
								<div class="loading-shimmer h-5 w-40 rounded"></div>
								<div class="loading-shimmer mt-6 h-3 w-full rounded"></div>
								<div class="loading-shimmer mt-8 h-3 w-full rounded"></div>
								<div class="loading-shimmer mt-10 h-14 w-full rounded-lg"></div>
							</Card>
						{/each}
					</div>
				{:else if dashboard && dashboard.buckets.length === 0}
					<Card class="min-h-[20.5rem] p-6">
						<p class="text-sm text-muted-foreground">
							No quota snapshots recorded yet. Run an official poll, connect your agent, or calibrate manually.
						</p>
					</Card>
				{:else if dashboard}
					<div class="grid gap-4 md:grid-cols-2">
						{#each dashboard.buckets as b (`${b.provider}:${b.bucket_group}`)}
							<QuotaCard
								bucket={b}
								health={healthFor(b.provider)}
								clients={clientsFor(b.provider)}
								liveState={providerLiveState(b.provider)}
								logErrors={providerLogIssues(b.provider).errors}
								logWarns={providerLogIssues(b.provider).warns}
								{nowMs}
								polling={pollingProvider === b.provider}
								onCalibrate={openCalibrate}
								onPoll={(p) => void triggerPoll(p)}
								onRetryAuth={(p) => void retryAuth(p)}
								onOpenLogs={openLogsModal}
							/>
						{/each}
					</div>
				{/if}
			</section>

			<section aria-labelledby="simulator-heading">
				<WhatIfSimulator models={dashboard?.models ?? []} buckets={dashboard?.buckets ?? []} />
			</section>

			<div>
				{#if ChartsComponent}
					<ChartsComponent
						data={timeseries}
						staticData={staticCharts}
						loading={tsLoading}
						{staticLoading}
						models={dashboard?.models ?? []}
						roi={dashboard?.roi ?? []}
						buckets={dashboard?.buckets ?? []}
						{rangeDays}
					/>
				{:else}
					<Card class="flex min-h-[16rem] items-center justify-center gap-2.5 p-6 text-sm text-muted-foreground">
						<span class="buffer-ring" aria-hidden="true"></span>
						Loading interactive charts…
					</Card>
				{/if}
			</div>
		{/if}

		{#if activeTab === 'models'}
			<ModelsTab
				{rangeDays}
				models={dashboard?.models ?? []}
				roi={dashboard?.roi ?? []}
				accountHistory={dashboard?.account_history ?? []}
				billingSummary={dashboard?.billing_summary}
				staticData={staticCharts}
				onManageBilling={() => billingDialog?.showModal()}
			/>
		{/if}

		{#if activeTab === 'alerts'}
			<AlertsHealthTab
				health={dashboard?.health ?? []}
				logs={dashboard?.logs ?? []}
				alerts={dashboard?.alerts ?? []}
				logCounts={dashboard?.log_counts}
				{busyLogAction}
				{nowMs}
				onSendTestAlert={() => void sendTestAlert()}
				onSendMorningBrief={() => void sendMorningBrief()}
				onRetryAuth={(p) => void retryAuth(p)}
				onPoll={(p) => void triggerPoll(p)}
				onOpenAllLogs={() => openLogsModal('all', 'all')}
				onOpenLog={openLogDetails}
				onOpenAlert={openAlertDetails}
				onAcknowledgeLog={(lg) => void acknowledgeLog(lg)}
				onAcknowledgeAllLogs={() => void acknowledgeAllLogs()}
				onClearWarningsErrors={() => void clearWarningsErrors()}
			/>
		{/if}

		{#if activeTab === 'settings'}
			<SettingsTab
				bind:settings
				unpricedModels={dashboard?.unpriced_observed_models ?? []}
				saving={savingSettings}
				onSave={saveSettings}
				onSendMorningBrief={() => void sendMorningBrief()}
				onAddPricingRow={addPricingRow}
				onRemovePricingRow={removePricingRow}
				bind:newPriceProvider
				bind:newPriceModel
				bind:newPriceIn
				bind:newPriceCached
				bind:newPriceOut
			/>
		{/if}
	</main>

	<footer class="border-t border-border bg-surface px-4 py-4 text-center text-xs text-muted-foreground">
		AI Tracker · Local-first, zero prompt storage, ToS-safe official polling ·
		<a href="/metrics" rel="external" data-sveltekit-reload class="underline hover:text-foreground">
			Prometheus metrics
		</a>
		·
		<a href="/grafana/" rel="external" data-sveltekit-reload class="underline hover:text-foreground">
			Grafana dashboards
		</a>
	</footer>
</div>

<BillingModal
	bind:dialog={billingDialog}
	plans={dashboard?.billing_plans ?? []}
	summary={dashboard?.billing_summary}
	onCreate={createBillingPlan}
	onUpdate={updateBillingPlan}
	onTogglePresent={toggleBillingPresent}
	onDelete={deleteBillingPlan}
/>

<CalibrateModal
	bind:dialog={calDialog}
	provider={calProvider}
	bucket={calBucket}
	bind:val5h={cal5h}
	bind:valWeekly={calWeekly}
	bind:valMonthly={calMonthly}
	submitting={calSubmitting}
	onSubmit={submitCalibration}
/>

<DetailsModal
	bind:dialog={detailsDialog}
	mode={detailsMode}
	{selectedLog}
	{selectedAlert}
	{modalLogs}
	loading={modalLogsLoading}
	{busyLogAction}
	bind:levelFilter={logLevelFilter}
	bind:providerFilter={logProviderFilter}
	bind:statusFilter={logStatusFilter}
	onReload={() => void loadModalLogs()}
	onViewAll={() => openLogsModal('all', 'all')}
	onAcknowledgeLog={(lg) => void acknowledgeLog(lg)}
	onDeleteLog={(lg) => void deleteLog(lg)}
	onAcknowledgeFiltered={() => void acknowledgeFilteredLogs()}
	onClearFiltered={() => void clearFilteredLogs()}
/>
