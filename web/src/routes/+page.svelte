<script lang="ts">
	import { AlertTriangle, CheckCircle2 } from '@lucide/svelte';
	import type { Component } from 'svelte';
	import { onMount, tick } from 'svelte';

	import { api } from '$lib/api';
	import Header from '$lib/components/Header.svelte';
	import QuotaCard from '$lib/components/QuotaCard.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import UtilizationScoreCard from '$lib/components/UtilizationScoreCard.svelte';
	import WhatIfSimulator from '$lib/components/WhatIfSimulator.svelte';
	import { countProviderLogIssues } from '$lib/selectors';
	import { normalizeSettings, serializeSettings, validateSettingsForSave } from '$lib/settings';
	import { createThemeState, runViewTransition } from '$lib/theme.svelte';
	import type {
		ActivityLog,
		AlertRecord,
		BucketUtilization,
		BucketView,
		ConnectedClient,
		DashboardPayload,
		LogCounts,
		PeriodHistoryPayload,
		ProbabilisticAnalyticsResponse,
		ProviderHealth,
		RangeID,
		RuntimeSettings,
		SpecialResetEvent,
		StaticChartsPayload,
		SubscriptionPlan,
		TabID,
		TimeseriesPayload
	} from '$lib/types';

	type ModelsTabCmp = typeof import('$lib/components/ModelsTab.svelte').default;
	type AlertsHealthTabCmp = typeof import('$lib/components/AlertsHealthTab.svelte').default;
	type SettingsTabCmp = typeof import('$lib/components/SettingsTab.svelte').default;
	type BillingModalCmp = typeof import('$lib/components/BillingModal.svelte').default;
	type CalibrateModalCmp = typeof import('$lib/components/CalibrateModal.svelte').default;
	type DetailsModalCmp = typeof import('$lib/components/DetailsModal.svelte').default;
	type QuotaHistoryModalCmp = typeof import('$lib/components/QuotaHistoryModal.svelte').default;
	type ProviderInfoModalCmp = typeof import('$lib/components/ProviderInfoModal.svelte').default;

	type ChartsProps = {
		data: TimeseriesPayload | null;
		staticData: StaticChartsPayload | null;
		probabilistic?: ProbabilisticAnalyticsResponse | null;
		probRefreshing?: boolean;
		nowMs?: number;
		loading: boolean;
		staticLoading: boolean;
		models: DashboardPayload['models'];
		roi: DashboardPayload['roi'];
		buckets: DashboardPayload['buckets'];
		rangeDays: RangeID;
		onRefreshProbabilistic?: () => void;
	};

	const themeState = createThemeState();

	let activeTab = $state<TabID>('overview');
	let rangeDays = $state<RangeID>('30d');
	let dashboard = $state<DashboardPayload | null>(null);
	let timeseries = $state<TimeseriesPayload | null>(null);
	let staticCharts = $state<StaticChartsPayload | null>(null);
	let probabilistic = $state<ProbabilisticAnalyticsResponse | null>(null);
	let probRefreshing = $state<boolean>(false);
	let tsLoading = $state<boolean>(false);
	let staticLoading = $state<boolean>(false);
	let ChartsComponent = $state<Component<ChartsProps> | null>(null);
	let ModelsTabComponent = $state<ModelsTabCmp | null>(null);
	let AlertsHealthTabComponent = $state<AlertsHealthTabCmp | null>(null);
	let SettingsTabComponent = $state<SettingsTabCmp | null>(null);
	let BillingModalComponent = $state<BillingModalCmp | null>(null);
	let CalibrateModalComponent = $state<CalibrateModalCmp | null>(null);
	let DetailsModalComponent = $state<DetailsModalCmp | null>(null);
	let QuotaHistoryModalComponent = $state<QuotaHistoryModalCmp | null>(null);
	let ProviderInfoModalComponent = $state<ProviderInfoModalCmp | null>(null);
	let chartsHostEl = $state<HTMLDivElement | null>(null);
	let chartsStarted = false;
	let settings = $state<RuntimeSettings | null>(null);
	let loading = $state<boolean>(true);
	let syncing = $state<boolean>(false);
	let connected = $state<boolean>(true);
	let lastSyncedAt = $state<string>('');
	let statusNotice = $state<string>('');
	let errorNotice = $state<string>('');
	let nowMs = $state<number>(Date.now());
	let savingSettings = $state<boolean>(false);
	let savedSettingsJSON = $state<string>('');
	let settingsSaveState = $state<'idle' | 'dirty' | 'saving' | 'saved' | 'error'>('idle');
	let settingsSaveError = $state<string>('');
	let settingsSavedAt = $state<string>('');
	let settingsSaveSeq = 0;
	let autoSaveTimer: number | null = null;
	let pollingProvider = $state<string>('');

	const settingsDirty = $derived(
		settings !== null && savedSettingsJSON !== '' && serializeSettings(settings) !== savedSettingsJSON
	);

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

	let historyDialog = $state<HTMLDialogElement | null>(null);
	let historyData = $state<PeriodHistoryPayload | null>(null);
	let historyLoading = $state<boolean>(false);
	let historyBucketKey = $state<string>('all');
	let historyPeriodMode = $state<'weekly' | 'monthly'>('weekly');

	let providerInfoDialog = $state<HTMLDialogElement | null>(null);
	let selectedHealthProvider = $state<string>('');
	let checkingVersionProvider = $state<string>('');

	const selectedProviderHealth = $derived<ProviderHealth | null>(
		selectedHealthProvider
			? (dashboard?.health.find((h) => h.provider === selectedHealthProvider) ?? null)
			: null
	);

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

	async function loadProbabilisticAnalytics() {
		try {
			probabilistic = await api.probabilisticAnalytics();
		} catch {
			// Sidecar is optional; keep existing snapshot if any.
		}
	}

	async function refreshProbabilisticAnalytics() {
		probRefreshing = true;
		try {
			probabilistic = await api.refreshProbabilisticAnalytics();
			flash('Recomputed Polars 7×24 burn profile & Monte Carlo forecasts.');
		} catch (e) {
			flash(
				`Polars analytics refresh failed: ${e instanceof Error ? e.message : String(e)}`,
				true
			);
		} finally {
			probRefreshing = false;
		}
	}

	async function loadStaticCharts() {
		const reqId = ++staticReqId;
		staticLoading = true;
		try {
			await ensureChartsComponent();
			const [res] = await Promise.all([api.staticCharts(), loadProbabilisticAnalytics()]);
			if (reqId !== staticReqId) return;
			staticCharts = res;
		} catch {
			// Keep previous static snapshots visible.
		} finally {
			if (reqId === staticReqId) staticLoading = false;
		}
	}

	async function loadSettings() {
		try {
			const loaded = normalizeSettings(await api.getSettings());
			settings = loaded;
			savedSettingsJSON = serializeSettings(loaded);
			settingsSaveState = 'idle';
			settingsSaveError = '';
		} catch (e) {
			flash(`Failed to load settings: ${e instanceof Error ? e.message : String(e)}`, true);
		}
	}

	async function refreshAll() {
		await Promise.all([
			loadDashboard(rangeDays),
			loadTimeseries(rangeDays),
			loadStaticCharts(),
			activeTab === 'settings' && !settingsDirty ? loadSettings() : Promise.resolve()
		]);
	}

	function selectTab(tab: TabID) {
		if (activeTab === 'settings' && tab !== 'settings' && settingsDirty) {
			void persistSettings({ silent: true });
		}
		runViewTransition(() => {
			activeTab = tab;
		});
		if (tab === 'models' && !ModelsTabComponent) {
			void import('$lib/components/ModelsTab.svelte').then((m) => {
				ModelsTabComponent = m.default;
			});
		}
		if (tab === 'alerts' && !AlertsHealthTabComponent) {
			void import('$lib/components/AlertsHealthTab.svelte').then((m) => {
				AlertsHealthTabComponent = m.default;
			});
		}
		if (tab === 'settings') {
			if (!SettingsTabComponent) {
				void import('$lib/components/SettingsTab.svelte').then((m) => {
					SettingsTabComponent = m.default;
				});
			}
			if (!settings) void loadSettings();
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

	function utilizationFor(provider: string, bucketGroup: string): BucketUtilization | null {
		return (
			dashboard?.utilization?.by_bucket.find(
				(u) => u.provider === provider && u.bucket_group === bucketGroup
			) ?? null
		);
	}

	async function loadPeriodHistory() {
		historyLoading = true;
		try {
			historyData = await api.periodHistory({ limit: 24 });
		} catch (e) {
			flash(`Failed to load period history: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			historyLoading = false;
		}
	}

	async function openHistoryModal(
		provider?: string,
		bucketGroup?: string,
		mode?: 'weekly' | 'monthly'
	) {
		if (provider === '__special__') {
			historyBucketKey = '__special__';
		} else if (provider && bucketGroup) {
			historyBucketKey = `${provider}|${bucketGroup}`;
		} else if (provider) {
			historyBucketKey = provider;
		} else {
			historyBucketKey = 'all';
		}
		if (mode) {
			historyPeriodMode = mode;
		}
		if (!QuotaHistoryModalComponent) {
			QuotaHistoryModalComponent = (await import('$lib/components/QuotaHistoryModal.svelte'))
				.default;
			await tick();
		}
		historyDialog?.showModal();
		void loadPeriodHistory();
	}

	function recentSpecialResetFor(provider: string, bucketGroup: string): SpecialResetEvent | null {
		const cutoff = nowMs - 7 * 86400_000;
		return (
			(dashboard?.special_resets ?? []).find(
				(sr) =>
					sr.provider === provider &&
					sr.bucket_group === bucketGroup &&
					Date.parse(sr.ts) >= cutoff
			) ?? null
		);
	}

	async function reclassifySpecialReset(
		id: number,
		kind: 'goodwill' | 'user_credit' | 'early_unscheduled',
		note = ''
	) {
		try {
			await api.updateSpecialReset(id, kind, note);
			flash(`Updated reset #${id} classification to ${kind.replace('_', ' ')}.`);
			await Promise.all([loadPeriodHistory(), loadDashboard(rangeDays)]);
		} catch (e) {
			flash(
				`Failed to reclassify reset: ${e instanceof Error ? e.message : String(e)}`,
				true
			);
		}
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

	async function openProviderInfoModal(providerOrHealth: string | ProviderHealth) {
		selectedHealthProvider =
			typeof providerOrHealth === 'string' ? providerOrHealth : providerOrHealth.provider;
		if (!ProviderInfoModalComponent) {
			ProviderInfoModalComponent = (await import('$lib/components/ProviderInfoModal.svelte'))
				.default;
			await tick();
		}
		providerInfoDialog?.showModal();
	}

	async function checkProviderVersion(provider: string) {
		checkingVersionProvider = provider;
		try {
			await api.checkProviderVersion(provider);
			flash(`Checked CLI version for ${provider}.`);
			await loadDashboard(rangeDays);
		} catch (e) {
			flash(
				`CLI version check failed for ${provider}: ${e instanceof Error ? e.message : String(e)}`,
				true
			);
		} finally {
			checkingVersionProvider = '';
		}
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

	async function openCalibrate(b: BucketView) {
		calProvider = b.provider;
		calBucket = b.bucket_group;
		cal5h = String(Math.round(b.estimated_5h_pct));
		calWeekly = String(Math.round(b.estimated_weekly_pct));
		calMonthly = String(Math.round(b.used_monthly_pct));
		if (!CalibrateModalComponent) {
			CalibrateModalComponent = (await import('$lib/components/CalibrateModal.svelte')).default;
			await tick();
		}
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

	async function persistSettings(opts?: { silent?: boolean; force?: boolean }): Promise<boolean> {
		if (!settings) return false;
		if (autoSaveTimer !== null) {
			window.clearTimeout(autoSaveTimer);
			autoSaveTimer = null;
		}
		const payloadJSON = serializeSettings(settings);
		if (!opts?.force && payloadJSON === savedSettingsJSON) {
			if (settingsSaveState === 'dirty') settingsSaveState = 'saved';
			return true;
		}
		const validationErr = validateSettingsForSave(settings);
		if (validationErr) {
			settingsSaveState = 'error';
			settingsSaveError = validationErr;
			if (!opts?.silent) {
				flash(validationErr, true);
			}
			return false;
		}

		const seq = ++settingsSaveSeq;
		const snapshot = JSON.parse(payloadJSON) as RuntimeSettings;
		savingSettings = true;
		settingsSaveState = 'saving';
		settingsSaveError = '';
		try {
			const saved = normalizeSettings(await api.saveSettings(snapshot));
			const normalizedJSON = serializeSettings(saved);
			savedSettingsJSON = normalizedJSON;
			if (seq === settingsSaveSeq) {
				settingsSavedAt = new Date().toISOString();
				// Only overwrite local reactive state if the user didn't continue editing mid-request.
				if (serializeSettings(settings) === payloadJSON) {
					settings = saved;
					settingsSaveState = 'saved';
				} else {
					settingsSaveState = 'dirty';
				}
			}
			if (!opts?.silent) {
				flash('Settings saved and persisted.');
			}
			void loadDashboard(rangeDays);
			return true;
		} catch (e) {
			const msg = e instanceof Error ? e.message : String(e);
			if (seq === settingsSaveSeq) {
				settingsSaveState = 'error';
				settingsSaveError = msg;
			}
			if (!opts?.silent) {
				flash(`Failed to save settings: ${msg}`, true);
			}
			return false;
		} finally {
			if (seq === settingsSaveSeq) {
				savingSettings = false;
			}
		}
	}

	async function saveSettings(event: SubmitEvent) {
		event.preventDefault();
		await persistSettings({ silent: false, force: true });
	}

	function discardSettings() {
		if (!savedSettingsJSON) return;
		if (autoSaveTimer !== null) {
			window.clearTimeout(autoSaveTimer);
			autoSaveTimer = null;
		}
		settings = normalizeSettings(JSON.parse(savedSettingsJSON) as RuntimeSettings);
		settingsSaveState = 'idle';
		settingsSaveError = '';
	}

	// Automatically persist valid settings changes after a brief pause so edits never get lost.
	$effect(() => {
		if (!settings || savedSettingsJSON === '') return;
		const currentJSON = serializeSettings(settings);
		if (currentJSON === savedSettingsJSON) {
			if (settingsSaveState === 'dirty' || settingsSaveState === 'error') {
				settingsSaveState = settingsSavedAt ? 'saved' : 'idle';
				settingsSaveError = '';
			}
			return;
		}
		const validationErr = validateSettingsForSave(settings);
		if (validationErr) {
			settingsSaveState = 'error';
			settingsSaveError = validationErr;
			return;
		}
		settingsSaveError = '';
		if (!savingSettings) {
			settingsSaveState = 'dirty';
		}
		const timer = window.setTimeout(() => {
			autoSaveTimer = null;
			void persistSettings({ silent: true });
		}, 650);
		autoSaveTimer = timer;
		return () => {
			window.clearTimeout(timer);
			if (autoSaveTimer === timer) autoSaveTimer = null;
		};
	});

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
		flash(`Added ${prov}/${mod} — saving settings…`);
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

	async function ensureDetailsModal() {
		if (!DetailsModalComponent) {
			DetailsModalComponent = (await import('$lib/components/DetailsModal.svelte')).default;
			await tick();
		}
	}

	async function openLogsModal(provider = 'all', level = 'all') {
		detailsMode = 'list';
		selectedLog = null;
		selectedAlert = null;
		logProviderFilter = provider;
		logLevelFilter = level;
		logStatusFilter = 'all';
		await ensureDetailsModal();
		detailsDialog?.showModal();
		void loadModalLogs();
	}

	async function openLogDetails(entry: ActivityLog) {
		detailsMode = 'log';
		selectedLog = entry;
		selectedAlert = null;
		await ensureDetailsModal();
		detailsDialog?.showModal();
	}

	async function openAlertDetails(entry: AlertRecord) {
		detailsMode = 'alert';
		selectedAlert = entry;
		selectedLog = null;
		await ensureDetailsModal();
		detailsDialog?.showModal();
	}

	async function openBillingModal() {
		if (!BillingModalComponent) {
			BillingModalComponent = (await import('$lib/components/BillingModal.svelte')).default;
			await tick();
		}
		billingDialog?.showModal();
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

	async function sendMorningBrief(fromSettings = false) {
		try {
			let briefOverride = undefined;
			if (fromSettings && settings?.alerts?.morning_brief) {
				if (settingsDirty) {
					const ok = await persistSettings({ silent: true });
					if (!ok) {
						flash(settingsSaveError || 'Fix invalid settings before sending.', true);
						return;
					}
				}
				briefOverride = settings.alerts.morning_brief;
			}
			const body = await api.sendMorningBrief(briefOverride);
			flash(
				`Morning brief sent (${briefOverride?.format ?? settings?.alerts?.morning_brief?.format ?? 'saved'} layout · status: ${body.status ?? 'ok'}).`
			);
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

	function startChartsIfNeeded() {
		if (chartsStarted) return;
		chartsStarted = true;
		void (async () => {
			await ensureChartsComponent();
			await Promise.all([loadTimeseries(rangeDays), loadStaticCharts()]);
		})();
	}

	onMount(() => {
		const cleanupTheme = themeState.init();
		void loadDashboard(rangeDays);
		// Load LayerChart + static panels when the charts container nears the viewport
		// or on first user interaction so offscreen mobile charts never inflate initial TBT.
		let observer: IntersectionObserver | null = null;
		const cleanupTriggers = () => {
			window.removeEventListener('scroll', onInteract);
			window.removeEventListener('pointerdown', onInteract);
			window.removeEventListener('keydown', onInteract);
			observer?.disconnect();
			observer = null;
		};
		const onInteract = () => {
			cleanupTriggers();
			startChartsIfNeeded();
		};
		window.addEventListener('scroll', onInteract, { passive: true, once: true });
		window.addEventListener('pointerdown', onInteract, { passive: true, once: true });
		window.addEventListener('keydown', onInteract, { once: true });
		if (typeof IntersectionObserver !== 'undefined' && chartsHostEl) {
			observer = new IntersectionObserver(
				(entries) => {
					if (entries.some((e) => e.isIntersecting)) {
						cleanupTriggers();
						startChartsIfNeeded();
					}
				},
				{ rootMargin: '0px', threshold: 0.1 }
			);
			observer.observe(chartsHostEl);
		}
		const handleBeforeUnload = () => {
			if (settingsDirty && settings && validateSettingsForSave(settings) === null) {
				void api.saveSettings(settings, { keepalive: true }).catch(() => {});
			}
		};
		window.addEventListener('beforeunload', handleBeforeUnload);
		const tick = window.setInterval(() => {
			nowMs = Date.now();
		}, 1000);
		const poll = window.setInterval(() => {
			void loadDashboard(rangeDays);
		}, 60_000);
		return () => {
			cleanupTheme();
			cleanupTriggers();
			window.removeEventListener('beforeunload', handleBeforeUnload);
			if (autoSaveTimer !== null) window.clearTimeout(autoSaveTimer);
			dashAbort?.abort();
			tsAbort?.abort();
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
		onOpenHistory={() => openHistoryModal()}
	/>

	<main id="main-content" tabindex="-1" class="mx-auto min-h-[70vh] max-w-[90rem] space-y-4 px-4 py-4 sm:px-6">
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
			<section aria-labelledby="quotas-heading" class="space-y-3">
				<div class="flex flex-wrap items-baseline justify-between gap-2">
					<h2 id="quotas-heading" class="text-base font-semibold text-foreground">
						Live Quotas &amp; Reset Timers
					</h2>
					{#if dashboard}
						<span class="text-xs text-muted-foreground">
							Active hours:
							<span class="tabular-nums font-medium text-foreground">
								{String(dashboard.active_hours.start_hour).padStart(2, '0')}:00–{dashboard.active_hours.end_hour === 24 ? '00:00' : `${String(dashboard.active_hours.end_hour).padStart(2, '0')}:00`}
							</span>
							({dashboard.timezone})
						</span>
					{/if}
				</div>

				{#if dashboard?.utilization && dashboard.utilization.by_provider.length > 0}
					<UtilizationScoreCard
						report={dashboard.utilization}
						onOpenHistory={(prov, bucket) => openHistoryModal(prov, bucket)}
						onOpenSpecialResets={() => openHistoryModal('__special__')}
					/>
				{/if}

				{#if loading}
					<Card class="px-3.5 py-2.5 sm:px-4">
						<div class="flex items-center justify-between gap-3">
							<div class="flex items-center gap-3">
								<div class="loading-shimmer h-12 w-12 rounded-full"></div>
								<div class="space-y-1.5">
									<div class="loading-shimmer h-4 w-36 rounded"></div>
									<div class="loading-shimmer h-3 w-48 rounded"></div>
								</div>
							</div>
							<div class="hidden gap-2 sm:flex">
								<div class="loading-shimmer h-10 w-32 rounded-lg"></div>
								<div class="loading-shimmer h-10 w-32 rounded-lg"></div>
							</div>
						</div>
					</Card>
					<div class="grid gap-4 md:grid-cols-2">
						{#each [1, 2, 3, 4] as idx (idx)}
							<Card class="min-h-[19rem] p-4">
								<div class="loading-shimmer h-5 w-40 rounded"></div>
								<div class="loading-shimmer mt-5 h-3 w-full rounded"></div>
								<div class="loading-shimmer mt-6 h-3 w-full rounded"></div>
								<div class="loading-shimmer mt-8 h-12 w-full rounded-lg"></div>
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
								utilization={utilizationFor(b.provider, b.bucket_group)}
								recentSpecialReset={recentSpecialResetFor(b.provider, b.bucket_group)}
								clients={clientsFor(b.provider)}
								liveState={providerLiveState(b.provider)}
								logErrors={providerLogIssues(b.provider).errors}
								logWarns={providerLogIssues(b.provider).warns}
								{nowMs}
								polling={pollingProvider === b.provider}
								onCalibrate={openCalibrate}
								onOpenHistory={(bk) => openHistoryModal(bk.provider, bk.bucket_group)}
								onOpenSpecialResets={() => openHistoryModal('__special__')}
								onOpenProviderInfo={(p) => openProviderInfoModal(p)}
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

			<div bind:this={chartsHostEl}>
				{#if ChartsComponent}
					<ChartsComponent
						data={timeseries}
						staticData={staticCharts}
						{probabilistic}
						{probRefreshing}
						{nowMs}
						loading={tsLoading}
						{staticLoading}
						models={dashboard?.models ?? []}
						roi={dashboard?.roi ?? []}
						buckets={dashboard?.buckets ?? []}
						{rangeDays}
						onRefreshProbabilistic={() => void refreshProbabilisticAnalytics()}
					/>
				{:else}
					<Card class="flex min-h-[14rem] flex-col items-center justify-center gap-2.5 p-6 text-sm text-muted-foreground">
						<div class="flex items-center gap-2">
							<span class="buffer-ring" aria-hidden="true"></span>
							<span>Interactive charts &amp; Monte Carlo forecasts ready</span>
						</div>
						<button
							type="button"
							onclick={startChartsIfNeeded}
							class="cursor-pointer rounded-lg border border-border bg-surface px-3 py-1.5 text-xs font-medium text-foreground transition-colors hover:bg-muted"
						>
							Load interactive charts
						</button>
					</Card>
				{/if}
			</div>
		{/if}

		{#if activeTab === 'models'}
			{#if ModelsTabComponent}
				<ModelsTabComponent
					{rangeDays}
					models={dashboard?.models ?? []}
					roi={dashboard?.roi ?? []}
					accountHistory={dashboard?.account_history ?? []}
					billingSummary={dashboard?.billing_summary}
					staticData={staticCharts}
					onManageBilling={() => void openBillingModal()}
				/>
			{:else}
				<Card class="flex min-h-[12rem] items-center justify-center gap-2 p-6 text-xs text-muted-foreground">
					<span class="buffer-ring !h-4 !w-4" aria-hidden="true"></span>
					Loading ROI &amp; model metrics…
				</Card>
			{/if}
		{/if}

		{#if activeTab === 'alerts'}
			{#if AlertsHealthTabComponent}
				<AlertsHealthTabComponent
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
					onOpenProviderInfo={(h) => void openProviderInfoModal(h)}
					onOpenAllLogs={() => void openLogsModal('all', 'all')}
					onOpenLog={(lg) => void openLogDetails(lg)}
					onOpenAlert={(al) => void openAlertDetails(al)}
					onAcknowledgeLog={(lg) => void acknowledgeLog(lg)}
					onAcknowledgeAllLogs={() => void acknowledgeAllLogs()}
					onClearWarningsErrors={() => void clearWarningsErrors()}
				/>
			{:else}
				<Card class="flex min-h-[12rem] items-center justify-center gap-2 p-6 text-xs text-muted-foreground">
					<span class="buffer-ring !h-4 !w-4" aria-hidden="true"></span>
					Loading provider health &amp; logs…
				</Card>
			{/if}
		{/if}

		{#if activeTab === 'settings'}
			{#if SettingsTabComponent}
				<SettingsTabComponent
					bind:settings
					unpricedModels={dashboard?.unpriced_observed_models ?? []}
					saving={savingSettings}
					dirty={settingsDirty}
					saveState={settingsSaveState}
					saveError={settingsSaveError}
					savedAt={settingsSavedAt}
					onSave={saveSettings}
					onDiscard={discardSettings}
					onSendMorningBrief={() => void sendMorningBrief(true)}
					onAddPricingRow={addPricingRow}
					onRemovePricingRow={removePricingRow}
					onRatiosMutated={() => void Promise.all([loadDashboard(rangeDays), loadStaticCharts()])}
					bind:newPriceProvider
					bind:newPriceModel
					bind:newPriceIn
					bind:newPriceCached
					bind:newPriceOut
				/>
			{:else}
				<Card class="flex min-h-[12rem] items-center justify-center gap-2 p-6 text-xs text-muted-foreground">
					<span class="buffer-ring !h-4 !w-4" aria-hidden="true"></span>
					Loading settings…
				</Card>
			{/if}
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

{#if BillingModalComponent}
	<BillingModalComponent
		bind:dialog={billingDialog}
		plans={dashboard?.billing_plans ?? []}
		summary={dashboard?.billing_summary}
		onCreate={createBillingPlan}
		onUpdate={updateBillingPlan}
		onTogglePresent={toggleBillingPresent}
		onDelete={deleteBillingPlan}
	/>
{/if}

{#if CalibrateModalComponent}
	<CalibrateModalComponent
		bind:dialog={calDialog}
		provider={calProvider}
		bucket={calBucket}
		bind:val5h={cal5h}
		bind:valWeekly={calWeekly}
		bind:valMonthly={calMonthly}
		submitting={calSubmitting}
		onSubmit={submitCalibration}
	/>
{/if}

{#if DetailsModalComponent}
	<DetailsModalComponent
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
		onViewAll={() => void openLogsModal('all', 'all')}
		onAcknowledgeLog={(lg) => void acknowledgeLog(lg)}
		onDeleteLog={(lg) => void deleteLog(lg)}
		onAcknowledgeFiltered={() => void acknowledgeFilteredLogs()}
		onClearFiltered={() => void clearFilteredLogs()}
	/>
{/if}

{#if QuotaHistoryModalComponent}
	<QuotaHistoryModalComponent
		bind:dialog={historyDialog}
		data={historyData}
		loading={historyLoading}
		bind:selectedBucketKey={historyBucketKey}
		bind:periodMode={historyPeriodMode}
		onReload={() => void loadPeriodHistory()}
		onReclassifySpecialReset={reclassifySpecialReset}
	/>
{/if}

{#if ProviderInfoModalComponent}
	<ProviderInfoModalComponent
		bind:dialog={providerInfoDialog}
		health={selectedProviderHealth}
		clients={dashboard?.connected_clients ?? []}
		hubHostId={dashboard?.hub_host_id}
		{nowMs}
		checkingVersion={checkingVersionProvider !== '' && checkingVersionProvider === selectedHealthProvider}
		polling={pollingProvider !== '' && pollingProvider === selectedHealthProvider}
		onCheckVersion={(p) => void checkProviderVersion(p)}
		onPoll={(p) => void triggerPoll(p)}
		onRetryAuth={(p) => void retryAuth(p)}
	/>
{/if}
