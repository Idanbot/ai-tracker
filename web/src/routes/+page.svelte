<script lang="ts">
	import { onMount } from 'svelte';
	import {
		Activity,
		AlertTriangle,
		BarChart3,
		Bell,
		CheckCircle2,
		Clock,
		ExternalLink,
		Plus,
		RefreshCw,
		Settings as SettingsIcon,
		ShieldAlert,
		SlidersHorizontal,
		Trash2
	} from 'lucide-svelte';

	import Button from '$lib/components/ui/button/Button.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Progress from '$lib/components/ui/progress/Progress.svelte';
	import Input from '$lib/components/ui/input/Input.svelte';
	import Label from '$lib/components/ui/label/Label.svelte';
	import Switch from '$lib/components/ui/switch/Switch.svelte';
	import {
		formatCountdown,
		formatHours,
		formatPct,
		formatTimeAgo,
		formatTokens,
		formatUSD,
		simulateHoursLeft
	} from '$lib/format';
	import {
		effortsForFilter,
		effortsForModel,
		filterModelRows,
		findModelRow,
		uniqueModels
	} from '$lib/selectors';
	import type {
		ActivityLog,
		AlertRecord,
		BucketView,
		ConnectedClient,
		DashboardPayload,
		RuntimeSettings
	} from '$lib/types';

	type TabID = 'overview' | 'models' | 'alerts' | 'settings';
	type RangeID = '7d' | '14d' | '30d' | '90d' | 'all';

	let activeTab = $state<TabID>('overview');
	let rangeDays = $state<RangeID>('30d');
	let costMode = $state<'adjusted' | 'raw'>('adjusted');
	let providerFilter = $state<string>('all');
	let tableModelFilter = $state<string>('all');
	let tableEffortFilter = $state<string>('all');
	let dashboard = $state<DashboardPayload | null>(null);
	let settings = $state<RuntimeSettings | null>(null);
	let loading = $state<boolean>(true);
	let statusNotice = $state<string>('');
	let errorNotice = $state<string>('');
	let nowMs = $state<number>(Date.now());
	let savingSettings = $state<boolean>(false);
	let pollingProvider = $state<string>('');
	let simModel = $state<string>('');
	let simEffort = $state<string>('');
	let syncing = $state<boolean>(false);
	let connected = $state<boolean>(true);
	let lastSyncedAt = $state<string>('');

	// Add-model pricing row state
	let newPriceProvider = $state<string>('opencode');
	let newPriceModel = $state<string>('');
	let newPriceIn = $state<string>('0.5');
	let newPriceCached = $state<string>('0.1');
	let newPriceOut = $state<string>('2.0');
	let newPriceReason = $state<string>('2.0');

	// Show-more Logs / Errors / Alert details modal state
	let detailsDialog = $state<HTMLDialogElement | null>(null);
	let detailsMode = $state<'list' | 'log' | 'alert'>('list');
	let selectedLog = $state<ActivityLog | null>(null);
	let selectedAlert = $state<AlertRecord | null>(null);
	let modalLogs = $state<ActivityLog[]>([]);
	let modalLogsLoading = $state<boolean>(false);
	let logLevelFilter = $state<string>('all');
	let logProviderFilter = $state<string>('all');

	// Calibration dialog state
	let calDialog = $state<HTMLDialogElement | null>(null);
	let calProvider = $state<string>('opencode');
	let calBucket = $state<string>('opencode-go');
	let cal5h = $state<string>('25');
	let calWeekly = $state<string>('40');
	let calMonthly = $state<string>('55');
	let calSubmitting = $state<boolean>(false);

	const tableModelOptions = $derived(uniqueModels(dashboard?.models ?? [], providerFilter));
	const tableEffortOptions = $derived(
		effortsForFilter(dashboard?.models ?? [], providerFilter, tableModelFilter)
	);
	const filteredModels = $derived(
		filterModelRows(dashboard?.models ?? [], providerFilter, tableModelFilter, tableEffortFilter)
	);

	const topModels = $derived((dashboard?.models ?? []).slice(0, 3));

	const totalMonthlyPlanUSD = $derived(
		(dashboard?.roi ?? []).reduce((sum, r) => sum + r.monthly_price_usd, 0)
	);

	const totalAPIEquivUSD = $derived(
		(dashboard?.roi ?? []).reduce((sum, r) => sum + r.tracked_api_equiv_usd, 0)
	);

	const simModelOptions = $derived(uniqueModels(dashboard?.models ?? []));
	const simEffortOptions = $derived.by(() => {
		if (!simModel || !dashboard) return [];
		const sep = simModel.indexOf('|');
		if (sep < 0) return [];
		return effortsForModel(dashboard.models, simModel.slice(0, sep), simModel.slice(sep + 1));
	});

	const selectedSimModel = $derived(findModelRow(dashboard?.models ?? [], simModel, simEffort));

	function syncSimSelection(rows = dashboard?.models ?? []) {
		const opts = uniqueModels(rows);
		if (opts.length === 0) {
			simModel = '';
			simEffort = '';
			return;
		}
		if (!opts.some((o) => o.key === simModel)) {
			simModel = opts[0].key;
		}
		const sep = simModel.indexOf('|');
		const efforts = sep >= 0 ? effortsForModel(rows, simModel.slice(0, sep), simModel.slice(sep + 1)) : [];
		if (efforts.length === 0) {
			simEffort = '';
		} else if (!efforts.includes(simEffort)) {
			simEffort = efforts[0];
		}
	}

	function syncTableFilters(rows = dashboard?.models ?? []) {
		const modelsForProv = uniqueModels(rows, providerFilter);
		if (tableModelFilter !== 'all' && !modelsForProv.some((m) => m.key === tableModelFilter)) {
			tableModelFilter = 'all';
		}
		const effs = effortsForFilter(rows, providerFilter, tableModelFilter);
		if (tableEffortFilter !== 'all' && !effs.includes(tableEffortFilter)) {
			tableEffortFilter = 'all';
		}
	}

	const simBucket = $derived.by(() => {
		if (!selectedSimModel || !dashboard) return null;
		return dashboard.buckets.find((b) => b.provider === selectedSimModel.provider) ?? null;
	});

	const simHours5h = $derived(
		selectedSimModel && simBucket?.has_5h_window
			? simulateHoursLeft(100 - simBucket.estimated_5h_pct, selectedSimModel.pct_5h_per_hour)
			: 0
	);

	const simHoursWeekly = $derived(
		selectedSimModel && simBucket?.has_weekly_window
			? simulateHoursLeft(100 - simBucket.estimated_weekly_pct, selectedSimModel.pct_weekly_per_hour)
			: 0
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

	async function loadDashboard() {
		syncing = true;
		try {
			const res = await fetch(`/api/v1/dashboard?range=${rangeDays}`);
			if (!res.ok) throw new Error(`HTTP ${res.status}`);
			const data = (await res.json()) as DashboardPayload;
			dashboard = data;
			connected = true;
			lastSyncedAt = new Date().toISOString();
			syncSimSelection(data.models);
			syncTableFilters(data.models);
		} catch (e) {
			connected = false;
			flash(`Failed to load dashboard: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			syncing = false;
			loading = false;
		}
	}

	async function loadModalLogs() {
		modalLogsLoading = true;
		try {
			const params = new URLSearchParams({
				limit: '100',
				level: logLevelFilter,
				provider: logProviderFilter
			});
			const res = await fetch(`/api/v1/logs?${params.toString()}`);
			if (!res.ok) throw new Error(`HTTP ${res.status}`);
			const body = (await res.json()) as { logs: ActivityLog[] };
			modalLogs = body.logs ?? [];
		} catch (e) {
			flash(`Failed to load logs: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			modalLogsLoading = false;
		}
	}

	function openLogsModal(provider = 'all', level = 'all') {
		detailsMode = 'list';
		selectedLog = null;
		selectedAlert = null;
		logProviderFilter = provider;
		logLevelFilter = level;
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

	function addPricingRow(provider?: string, model?: string) {
		if (!settings) return;
		const prov = (provider ?? newPriceProvider).trim().toLowerCase();
		const mod = (model ?? newPriceModel).trim();
		if (!prov || !mod) return;
		const exists = settings.model_pricing.some(
			(r) => r.provider.toLowerCase() === prov && r.model.toLowerCase() === mod.toLowerCase()
		);
		if (exists) {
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
				reasoning_per_1m: Number(newPriceReason) || 0
			}
		];
		if (!model) newPriceModel = '';
		flash(`Added ${prov}/${mod} — click Save Settings to persist.`);
	}

	function removePricingRow(idx: number) {
		if (!settings) return;
		settings.model_pricing = settings.model_pricing.filter((_, i) => i !== idx);
	}

	function clientsFor(provider: string): ConnectedClient[] {
		return (dashboard?.connected_clients ?? []).filter((c) => c.provider === provider);
	}

	function providerLogIssues(provider: string): { errors: number; warns: number } {
		let errors = 0;
		let warns = 0;
		for (const lg of dashboard?.logs ?? []) {
			if (lg.provider !== provider) continue;
			if (lg.level === 'error') errors++;
			else if (lg.level === 'warn') warns++;
		}
		return { errors, warns };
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

	async function loadSettings() {
		try {
			const res = await fetch('/api/v1/settings');
			if (!res.ok) throw new Error(`HTTP ${res.status}`);
			settings = (await res.json()) as RuntimeSettings;
		} catch (e) {
			flash(`Failed to load settings: ${e instanceof Error ? e.message : String(e)}`, true);
		}
	}

	async function refreshAll() {
		await Promise.all([loadDashboard(), loadSettings()]);
	}

	async function triggerPoll(provider: string) {
		pollingProvider = provider;
		try {
			const res = await fetch(`/api/v1/providers/${encodeURIComponent(provider)}/poll`, {
				method: 'POST'
			});
			const body = (await res.json()) as { error?: string };
			if (!res.ok) throw new Error(body.error ?? `HTTP ${res.status}`);
			flash(`Polled ${provider} successfully.`);
			await loadDashboard();
		} catch (e) {
			flash(`Poll failed for ${provider}: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			pollingProvider = '';
		}
	}

	async function retryAuth(provider: string) {
		pollingProvider = provider;
		try {
			const res = await fetch(`/api/v1/providers/${encodeURIComponent(provider)}/retry-auth`, {
				method: 'POST'
			});
			const body = (await res.json()) as { error?: string };
			if (!res.ok) throw new Error(body.error ?? `HTTP ${res.status}`);
			flash(`Auth circuit breaker cleared for ${provider}.`);
			await loadDashboard();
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
			const payload: Record<string, unknown> = {
				provider: calProvider,
				bucket_group: calBucket
			};
			if (cal5h.trim() !== '') payload.used_5h_pct = Number(cal5h);
			if (calWeekly.trim() !== '') payload.used_weekly_pct = Number(calWeekly);
			if (calProvider === 'opencode' && calMonthly.trim() !== '') {
				payload.used_monthly_pct = Number(calMonthly);
			}
			const res = await fetch('/api/v1/calibrate', {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(payload)
			});
			if (!res.ok) throw new Error(`HTTP ${res.status}`);
			calDialog?.close();
			flash(`Calibrated ${calProvider} (${calBucket}).`);
			await loadDashboard();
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
			const res = await fetch('/api/v1/settings', {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(settings)
			});
			const body = (await res.json()) as RuntimeSettings & { error?: string };
			if (!res.ok) throw new Error(body.error ?? `HTTP ${res.status}`);
			settings = body;
			flash('Settings saved and persisted.');
			await loadDashboard();
		} catch (e) {
			flash(`Failed to save settings: ${e instanceof Error ? e.message : String(e)}`, true);
		} finally {
			savingSettings = false;
		}
	}

	async function sendTestAlert() {
		try {
			const res = await fetch('/api/v1/alerts/test', { method: 'POST' });
			const body = (await res.json()) as { status?: string; error?: string };
			if (!res.ok) throw new Error(body.error ?? `HTTP ${res.status}`);
			flash(`Test alert status: ${body.status ?? 'ok'}.`);
			await loadDashboard();
		} catch (e) {
			flash(`Test alert error: ${e instanceof Error ? e.message : String(e)}`, true);
		}
	}

	function healthFor(provider: string) {
		return dashboard?.health.find((h) => h.provider === provider) ?? null;
	}

	function sourceLabel(src: string): string {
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

	function selectTab(tab: TabID) {
		activeTab = tab;
		if (tab === 'settings' && !settings) {
			void loadSettings();
		}
	}

	onMount(() => {
		void loadDashboard();
		const tick = window.setInterval(() => {
			nowMs = Date.now();
		}, 1000);
		const poll = window.setInterval(() => {
			void loadDashboard();
		}, 60_000);
		return () => {
			window.clearInterval(tick);
			window.clearInterval(poll);
		};
	});
</script>

<a href="#main-content" class="skip-link">Skip to main content</a>

<div class="min-h-screen bg-background text-foreground">
	<header class="border-b border-border bg-[#0d0d11]">
		<div class="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-4 px-4 py-4 sm:px-6">
			<div class="flex items-center gap-3">
				<div
					class="flex h-10 w-10 items-center justify-center rounded-lg border border-[#0369a1] bg-[#082f49] text-[#7dd3fc]"
					aria-hidden="true"
				>
					<Activity class="h-5 w-5" aria-hidden="true" />
				</div>
				<div>
					<h1 class="text-xl font-semibold tracking-tight text-foreground">AI Tracker</h1>
					<p class="text-xs text-muted-foreground">
						ToS-safe quota reset planner, model cost &amp; 1-hour work hub
					</p>
				</div>
			</div>

			<div class="flex flex-wrap items-center gap-2">
				<div
					class={`inline-flex min-h-8 min-w-[13rem] items-center justify-center gap-2 rounded-full border px-3 text-xs font-medium whitespace-nowrap ${
						!connected
							? 'border-[#b91c1c] bg-[#3b0d0c] text-[#fca5a5]'
							: syncing
								? 'border-[#0369a1] bg-[#082f49] text-[#bae6fd]'
								: 'border-[#15803d] bg-[#052e16] text-[#86efac]'
					}`}
				>
					{#if syncing}
						<RefreshCw class="h-3.5 w-3.5 shrink-0 spin-sync" aria-hidden="true" />
						<span>Syncing…</span>
					{:else if !connected}
						<span class="live-dot" aria-hidden="true">
							<span class="live-dot-ring bg-[#f87171]"></span>
							<span class="live-dot-core bg-[#f87171]"></span>
						</span>
						<span>Disconnected</span>
					{:else}
						<span class="live-dot" aria-hidden="true">
							<span class="live-dot-ring bg-[#4ade80]"></span>
							<span class="live-dot-core bg-[#4ade80]"></span>
						</span>
						<span>Live · Connected</span>
						{#if lastSyncedAt}
							<span class="text-[#bbf7d0] tabular-nums" aria-live="off">
								· {formatTimeAgo(lastSyncedAt, nowMs)}
							</span>
						{/if}
					{/if}
				</div>

				<div class="flex items-center gap-1 rounded-md border border-border bg-card p-1" role="group" aria-label="Time range">
					{#each ['7d', '14d', '30d', '90d', 'all'] as r}
						<button
							type="button"
							aria-pressed={rangeDays === r}
							onclick={() => {
								rangeDays = r as RangeID;
								void loadDashboard();
							}}
							class={`min-h-7 cursor-pointer rounded px-2.5 text-xs font-medium transition-colors ${
								rangeDays === r
									? 'bg-primary text-primary-foreground'
									: 'text-muted-foreground hover:text-foreground'
							}`}
						>
							{r === 'all' ? 'All' : r}
						</button>
					{/each}
				</div>

				<Button variant="secondary" size="sm" onclick={() => void refreshAll()}>
					<RefreshCw class="h-3.5 w-3.5" aria-hidden="true" />
					Refresh
				</Button>

				<a
					href="/grafana/"
					rel="external"
					data-sveltekit-reload
					class="inline-flex min-h-8 items-center gap-1.5 rounded-md border border-border bg-secondary px-3 text-xs font-medium text-secondary-foreground transition-colors hover:bg-[#2c2c36]"
				>
					Grafana
					<ExternalLink class="h-3.5 w-3.5" aria-hidden="true" />
				</a>
			</div>
		</div>

		<nav aria-label="Primary" class="mx-auto max-w-7xl px-4 sm:px-6">
			<div class="flex gap-1 overflow-x-auto" role="tablist" aria-label="Dashboard sections">
				<button
					type="button"
					role="tab"
					aria-selected={activeTab === 'overview'}
					onclick={() => selectTab('overview')}
					class={`inline-flex min-h-10 cursor-pointer items-center gap-2 border-b-2 px-4 text-sm font-medium whitespace-nowrap transition-colors ${
						activeTab === 'overview'
							? 'border-primary text-foreground'
							: 'border-transparent text-muted-foreground hover:text-foreground'
					}`}
				>
					<Clock class="h-4 w-4" aria-hidden="true" />
					Overview &amp; Quotas
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={activeTab === 'models'}
					onclick={() => selectTab('models')}
					class={`inline-flex min-h-10 cursor-pointer items-center gap-2 border-b-2 px-4 text-sm font-medium whitespace-nowrap transition-colors ${
						activeTab === 'models'
							? 'border-primary text-foreground'
							: 'border-transparent text-muted-foreground hover:text-foreground'
					}`}
				>
					<BarChart3 class="h-4 w-4" aria-hidden="true" />
					Models, Cost &amp; 1h Work
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={activeTab === 'alerts'}
					onclick={() => selectTab('alerts')}
					class={`inline-flex min-h-10 cursor-pointer items-center gap-2 border-b-2 px-4 text-sm font-medium whitespace-nowrap transition-colors ${
						activeTab === 'alerts'
							? 'border-primary text-foreground'
							: 'border-transparent text-muted-foreground hover:text-foreground'
					}`}
				>
					<Bell class="h-4 w-4" aria-hidden="true" />
					Health, Logs &amp; Alerts
					{#if (dashboard?.log_counts?.errors_24h ?? 0) > 0}
						<Badge variant="danger">{dashboard?.log_counts.errors_24h} err</Badge>
					{/if}
					{#if (dashboard?.log_counts?.warnings_24h ?? 0) > 0}
						<Badge variant="warning">{dashboard?.log_counts.warnings_24h} warn</Badge>
					{/if}
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={activeTab === 'settings'}
					onclick={() => selectTab('settings')}
					class={`inline-flex min-h-10 cursor-pointer items-center gap-2 border-b-2 px-4 text-sm font-medium whitespace-nowrap transition-colors ${
						activeTab === 'settings'
							? 'border-primary text-foreground'
							: 'border-transparent text-muted-foreground hover:text-foreground'
					}`}
				>
					<SettingsIcon class="h-4 w-4" aria-hidden="true" />
					Settings
				</button>
			</div>
		</nav>
	</header>

	<main id="main-content" tabindex="-1" class="mx-auto min-h-[70vh] max-w-7xl space-y-6 px-4 py-6 sm:px-6">
		{#if statusNotice}
			<div
				role="status"
				aria-live="polite"
				class="flex items-center gap-2 rounded-lg border border-[#15803d] bg-[#052e16] px-4 py-2.5 text-sm text-[#86efac]"
			>
				<CheckCircle2 class="h-4 w-4 shrink-0" aria-hidden="true" />
				{statusNotice}
			</div>
		{/if}
		{#if errorNotice}
			<div
				role="alert"
				class="flex items-center gap-2 rounded-lg border border-[#b91c1c] bg-[#3b0d0c] px-4 py-2.5 text-sm text-[#fca5a5]"
			>
				<AlertTriangle class="h-4 w-4 shrink-0" aria-hidden="true" />
				{errorNotice}
			</div>
		{/if}

		{#if activeTab === 'overview'}
			<section aria-labelledby="quotas-heading" class="space-y-4">
				<div class="flex flex-wrap items-end justify-between gap-3">
					<div>
						<h2 id="quotas-heading" class="text-lg font-semibold text-foreground">Live Quotas &amp; Reset Timers</h2>
						<p class="min-h-[1.25rem] text-sm text-muted-foreground">
							Official hourly snapshots with jittered polling, forward token estimates, and external drift separation.
							{#if dashboard}
								Active hours: <span class="tabular-nums font-medium text-foreground">{String(dashboard.active_hours.start_hour).padStart(2, '0')}:00–{dashboard.active_hours.end_hour === 24 ? '00:00' : `${String(dashboard.active_hours.end_hour).padStart(2, '0')}:00`}</span> ({dashboard.timezone}).
							{/if}
						</p>
					</div>
				</div>

				{#if loading}
					<div class="grid gap-4 md:grid-cols-2">
						{#each [1, 2, 3, 4] as _}
							<Card class="min-h-[20.5rem] animate-pulse p-5">
								<div class="h-5 w-40 rounded bg-muted"></div>
								<div class="mt-6 h-3 w-full rounded bg-muted"></div>
								<div class="mt-8 h-3 w-full rounded bg-muted"></div>
								<div class="mt-10 h-14 w-full rounded-lg bg-muted"></div>
							</Card>
						{/each}
					</div>
				{:else if dashboard && dashboard.buckets.length === 0}
					<Card class="min-h-[20.5rem] p-6">
						<p class="text-sm text-muted-foreground">
							No quota snapshots recorded yet. Run an official poll, connect your laptop agent, or calibrate OpenCode Go manually.
						</p>
					</Card>
				{:else if dashboard}
					<div class="grid gap-4 md:grid-cols-2">
						{#each dashboard.buckets as b (`${b.provider}:${b.bucket_group}`)}
							<Card class="flex min-h-[20.5rem] flex-col justify-between gap-4 p-5">
								<div class="space-y-4">
									<div class="flex flex-wrap items-start justify-between gap-2">
										<div>
											<div class="flex flex-wrap items-center gap-2">
												{#if providerLiveState(b.provider) === 'polling'}
													<span class="inline-flex items-center gap-1 text-xs font-medium text-[#7dd3fc]">
														<RefreshCw class="h-3.5 w-3.5 spin-sync" aria-hidden="true" />
														Polling
													</span>
												{:else if providerLiveState(b.provider) === 'error'}
													<span class="inline-flex items-center gap-1.5 text-xs font-medium text-[#fca5a5]">
														<span class="live-dot" aria-hidden="true">
															<span class="live-dot-ring bg-[#f87171]"></span>
															<span class="live-dot-core bg-[#f87171]"></span>
														</span>
														Issue
													</span>
												{:else if providerLiveState(b.provider) === 'stale'}
													<span class="inline-flex items-center gap-1.5 text-xs font-medium text-[#fde68a]">
														<span class="live-dot" aria-hidden="true">
															<span class="live-dot-core bg-[#fbbf24]"></span>
														</span>
														Idle
													</span>
												{:else}
													<span class="inline-flex items-center gap-1.5 text-xs font-medium text-[#86efac]">
														<span class="live-dot" aria-hidden="true">
															<span class="live-dot-ring bg-[#4ade80]"></span>
															<span class="live-dot-core bg-[#4ade80]"></span>
														</span>
														Live
													</span>
												{/if}
												<h3 class="text-base font-semibold text-foreground">
													{b.display_name}
													<span class="ml-1 text-xs font-normal text-muted-foreground">({b.bucket_group})</span>
												</h3>
											</div>
											<div class="mt-1.5 flex flex-wrap items-center gap-1.5">
												<Badge variant="info">{sourceLabel(b.source)}</Badge>
												{#if b.external_weekly_pct > 0 || b.external_5h_pct > 0}
													<Badge variant="warning">
														External: {formatPct(Math.max(b.external_weekly_pct, b.external_5h_pct))} untracked
													</Badge>
												{/if}
												{#if healthFor(b.provider)?.update_available}
													<Badge variant="info">
														Update {healthFor(b.provider)?.installed_cli_version} → {healthFor(b.provider)?.latest_cli_version}
													</Badge>
												{/if}
												{#if b.planner.underutilization_risk}
													<Badge variant="warning">Underuse risk</Badge>
												{/if}
												{#if (b.reset_credits_count ?? 0) > 0}
													<Badge variant="success">
														{b.reset_credits_count} free reset credit{b.reset_credits_count === 1 ? '' : 's'}{b.reset_credits_summary ? ` · ${b.reset_credits_summary}` : ''}
													</Badge>
												{/if}
												{#if providerLogIssues(b.provider).errors > 0}
													<button
														type="button"
														onclick={() => openLogsModal(b.provider, 'error')}
														class="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[#b91c1c] bg-[#3b0d0c] px-2.5 py-0.5 text-xs font-medium text-[#fca5a5] hover:bg-[#4c1211]"
													>
														{providerLogIssues(b.provider).errors} error(s) · Show more
													</button>
												{:else if providerLogIssues(b.provider).warns > 0}
													<button
														type="button"
														onclick={() => openLogsModal(b.provider, 'warn')}
														class="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[#a16207] bg-[#291a03] px-2.5 py-0.5 text-xs font-medium text-[#fde68a] hover:bg-[#3a2505]"
													>
														{providerLogIssues(b.provider).warns} warn(s) · Show more
													</button>
												{/if}
											</div>
											{#if clientsFor(b.provider).length > 0}
												<div class="mt-2 flex flex-wrap items-center gap-1.5">
													{#each clientsFor(b.provider) as cl (`${cl.provider}:${cl.client_app}:${cl.host_id}`)}
														<span class="inline-flex items-center gap-1.5 rounded-full border border-border bg-[#0e0e13] px-2 py-0.5 text-[11px] text-muted-foreground">
															<span class="live-dot" aria-hidden="true">
																{#if cl.active}
																	<span class="live-dot-ring bg-[#4ade80]"></span>
																	<span class="live-dot-core bg-[#4ade80]"></span>
																{:else}
																	<span class="live-dot-core bg-[#71717a]"></span>
																{/if}
															</span>
															<span>{cl.client_app} · {cl.host_id}</span>
														</span>
													{/each}
												</div>
											{/if}
										</div>
										<div class="flex items-center gap-1.5">
											<Button variant="outline" size="sm" onclick={() => openCalibrate(b)}>
												<SlidersHorizontal class="h-3.5 w-3.5" aria-hidden="true" />
												Calibrate
											</Button>
											<Button
												variant="secondary"
												size="sm"
												disabled={pollingProvider === b.provider}
												onclick={() => void triggerPoll(b.provider)}
											>
												<RefreshCw class="h-3.5 w-3.5" aria-hidden="true" />
												Poll
											</Button>
										</div>
									</div>

									{#if healthFor(b.provider)?.circuit_open && !healthFor(b.provider)?.auth_ok}
										<div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[#b91c1c] bg-[#3b0d0c] px-3 py-2 text-xs text-[#fca5a5]">
											<span class="flex items-center gap-1.5">
												<ShieldAlert class="h-4 w-4 shrink-0" aria-hidden="true" />
												Auth paused to protect account. Re-login via SSH, then retry.
											</span>
											<Button variant="destructive" size="sm" onclick={() => void retryAuth(b.provider)}>
												Retry Auth
											</Button>
										</div>
									{/if}

									{#if b.has_5h_window}
										<div class="space-y-1.5">
											<div class="flex items-center justify-between text-xs">
												<span class="font-medium text-foreground">5-Hour Rolling Window</span>
												<span class="tabular-nums text-muted-foreground">
													<strong class="text-foreground">{formatPct(b.estimated_5h_pct)}</strong> used
													· resets <span aria-live="off">{formatCountdown(b.reset_5h_at, nowMs)}</span>
												</span>
											</div>
											<Progress
												value={b.estimated_5h_pct}
												official={b.used_5h_pct}
												label={`${b.display_name} ${b.bucket_group} 5-hour quota used`}
											/>
										</div>
									{:else}
										<div class="rounded-md border border-border bg-muted px-3 py-2 text-xs text-muted-foreground">
											No 5-hour cap detected on this plan — weekly limit only.
										</div>
									{/if}

									{#if b.has_weekly_window}
										<div class="space-y-1.5">
											<div class="flex items-center justify-between text-xs">
												<span class="font-medium text-foreground">Weekly Window</span>
												<span class="tabular-nums text-muted-foreground">
													<strong class="text-foreground">{formatPct(b.estimated_weekly_pct)}</strong> used
													({formatPct(100 - b.estimated_weekly_pct)} left)
													· resets <span aria-live="off">{formatCountdown(b.reset_weekly_at, nowMs)}</span>
												</span>
											</div>
											<Progress
												value={b.estimated_weekly_pct}
												official={b.used_weekly_pct}
												label={`${b.display_name} ${b.bucket_group} weekly quota used`}
											/>
										</div>
									{/if}

									{#if b.has_monthly_window}
										<div class="space-y-1.5">
											<div class="flex items-center justify-between text-xs">
												<span class="font-medium text-foreground">Monthly Billing Window</span>
												<span class="tabular-nums text-muted-foreground">
													<strong class="text-foreground">{formatPct(b.used_monthly_pct)}</strong> used
													· resets <span aria-live="off">{formatCountdown(b.reset_monthly_at, nowMs)}</span>
												</span>
											</div>
											<Progress
												value={b.used_monthly_pct}
												label={`${b.display_name} ${b.bucket_group} monthly quota used`}
											/>
										</div>
									{/if}
								</div>

								<div class="rounded-lg border border-border bg-[#0e0e13] p-3 text-xs">
									{#if b.planner.has_5h_planner}
										<div class="flex flex-wrap items-center justify-between gap-2">
											<span class="font-medium text-foreground">
												Goal (&lt;{b.planner.target_remaining_pct}% weekly left):
												<strong class="tabular-nums text-[#7dd3fc]">{b.planner.full_5h_resets_needed} full 5h reset(s)</strong>
												needed
											</span>
											<span class="tabular-nums text-muted-foreground">
												{b.planner.realistic_5h_blocks_fit} waking block(s) fit
											</span>
										</div>
										<p class="mt-1 text-muted-foreground">
											Learned pace: {b.planner.learned_weekly_pct_per_5h.toFixed(1)}% weekly / 5h block ({b.planner.confidence_label}). {b.planner.status_message}
										</p>
									{:else}
										<p class="text-muted-foreground">{b.planner.status_message}</p>
									{/if}
								</div>
							</Card>
						{/each}
					</div>
				{/if}
			</section>

			<section aria-labelledby="simulator-heading">
				<Card class="min-h-[11rem] p-5">
					<h2 id="simulator-heading" class="text-lg font-semibold text-foreground">What-If Model &amp; Effort Simulator</h2>
					<p class="mt-1 text-sm text-muted-foreground">
						Uses only models observed in your real ingested usage to estimate active coding hours remaining.
					</p>
					{#if dashboard && dashboard.models.length > 0}
						<div class="mt-4 grid gap-4 md:grid-cols-12 md:items-end">
							<div class="md:col-span-4">
								<Label for="sim-model-select">Model</Label>
								<select
									id="sim-model-select"
									bind:value={simModel}
									onchange={() => syncSimSelection()}
									class="mt-1.5 min-h-9 w-full rounded-md border border-border bg-[#0d0d11] px-3 py-1.5 text-sm text-foreground"
								>
									{#each simModelOptions as opt (opt.key)}
										<option value={opt.key}>
											{opt.provider} · {opt.model}
										</option>
									{/each}
								</select>
							</div>
							<div class="md:col-span-2">
								<Label for="sim-effort-select">Effort</Label>
								<select
									id="sim-effort-select"
									bind:value={simEffort}
									class="mt-1.5 min-h-9 w-full rounded-md border border-border bg-[#0d0d11] px-3 py-1.5 text-sm text-foreground"
								>
									{#each simEffortOptions as eff (eff)}
										<option value={eff}>{eff}</option>
									{/each}
								</select>
							</div>
							<div class="rounded-lg border border-border bg-[#0e0e13] p-3 md:col-span-3">
								<div class="text-xs text-muted-foreground">Left in current 5h</div>
								<div class="mt-0.5 text-xl font-semibold tabular-nums text-foreground">
									{simBucket?.has_5h_window ? formatHours(simHours5h) : 'No 5h cap'}
								</div>
							</div>
							<div class="rounded-lg border border-border bg-[#0e0e13] p-3 md:col-span-3">
								<div class="text-xs text-muted-foreground">Left in weekly pool</div>
								<div class="mt-0.5 text-xl font-semibold tabular-nums text-[#7dd3fc]">
									{formatHours(simHoursWeekly)}
								</div>
							</div>
						</div>
					{:else}
						<p class="mt-3 text-sm text-muted-foreground">
							Model names and 1-hour estimates fill up automatically once usage events are ingested from your agents.
						</p>
					{/if}
				</Card>
			</section>
		{/if}

		{#if activeTab === 'models'}
			<section aria-labelledby="roi-heading" class="space-y-4">
				<div class="flex flex-wrap items-center justify-between gap-3">
					<div>
						<h2 id="roi-heading" class="text-lg font-semibold text-foreground">Subscription ROI &amp; Real Cost</h2>
						<p class="text-sm text-muted-foreground">
							Compare plan prices against API list-price value and inspect effective $/1M input &amp; output costs.
						</p>
					</div>
					<div class="flex items-center gap-1 rounded-md border border-border bg-card p-1" role="group" aria-label="Effective cost calculation mode">
						<button
							type="button"
							aria-pressed={costMode === 'adjusted'}
							onclick={() => (costMode = 'adjusted')}
							class={`min-h-8 cursor-pointer rounded px-3 text-xs font-medium transition-colors ${
								costMode === 'adjusted' ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Quota-Adjusted $/1M
						</button>
						<button
							type="button"
							aria-pressed={costMode === 'raw'}
							onclick={() => (costMode = 'raw')}
							class={`min-h-8 cursor-pointer rounded px-3 text-xs font-medium transition-colors ${
								costMode === 'raw' ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Raw Tracked $/1M
						</button>
					</div>
				</div>

				<div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
					<Card class="p-4">
						<div class="text-xs text-muted-foreground">Monthly Subscriptions</div>
						<div class="mt-1 text-2xl font-semibold tabular-nums text-foreground">{formatUSD(totalMonthlyPlanUSD)}</div>
					</Card>
					<Card class="p-4">
						<div class="text-xs text-muted-foreground">API-Equiv Value ({rangeDays === 'all' ? 'All' : rangeDays})</div>
						<div class="mt-1 text-2xl font-semibold tabular-nums text-[#86efac]">{formatUSD(totalAPIEquivUSD)}</div>
					</Card>
					{#each topModels.slice(0, 2) as tm (`top-${tm.provider}-${tm.model}-${tm.effort}`)}
						<Card class="p-4">
							<div class="text-xs text-muted-foreground">Top Model · {tm.provider}</div>
							<div class="mt-1 truncate text-base font-semibold text-foreground">{tm.model} ({tm.effort})</div>
							<div class="mt-0.5 text-xs tabular-nums text-muted-foreground">
								{formatUSD(tm.api_equiv_usd)} API value · {formatHours(tm.active_hours)} active
							</div>
						</Card>
					{/each}
				</div>

				{#if dashboard && dashboard.roi.length > 0}
					<div class="grid gap-4 md:grid-cols-3">
						{#each dashboard.roi as r (r.provider)}
							<Card class="p-4 space-y-1.5">
								<div class="flex items-center justify-between">
									<h3 class="text-sm font-semibold capitalize text-foreground">{r.provider}</h3>
									<Badge variant={r.savings_pct >= 0 ? 'success' : 'warning'}>
										{r.savings_pct >= 0 ? `${r.savings_pct.toFixed(0)}% saved` : `${Math.abs(r.savings_pct).toFixed(0)}% underused`}
									</Badge>
								</div>
								<div class="flex justify-between text-xs text-muted-foreground tabular-nums">
									<span>Plan ({rangeDays === 'all' ? 'All' : rangeDays}): {formatUSD(r.period_plan_cost_usd)}</span>
									<span>API value: {formatUSD(r.tracked_api_equiv_usd)}</span>
								</div>
								<div class="text-xs text-muted-foreground tabular-nums">
									Tracked quota share: <strong class="text-foreground">{formatPct(r.tracked_quota_share * 100)}</strong>
									{#if r.external_weekly_pct > 0}
										({formatPct(r.external_weekly_pct)} external)
									{/if}
								</div>
							</Card>
						{/each}
					</div>
				{/if}
				{#if (dashboard?.account_history ?? []).length > 0}
					<div class="space-y-3 pt-2">
						<h3 class="text-sm font-semibold text-foreground">Account-Wide Historic Coverage</h3>
						<p class="text-xs text-muted-foreground">
							Official account-wide daily totals stored separately so local per-model/effort counts are never double-counted.
						</p>
						<div class="grid gap-4 md:grid-cols-2">
							{#each dashboard?.account_history ?? [] as ah (ah.provider)}
								<Card class="space-y-3 p-4">
									<div class="flex flex-wrap items-center justify-between gap-2">
										<h4 class="text-sm font-semibold text-foreground">{ah.display_name}</h4>
										<Badge variant="info">{ah.earliest_date || '—'} → {ah.latest_date || '—'}</Badge>
									</div>
									<div class="grid gap-3 sm:grid-cols-3 text-xs tabular-nums">
										<div class="rounded-md border border-border bg-[#0e0e13] p-2.5">
											<div class="text-muted-foreground">Lifetime tokens</div>
											<div class="mt-0.5 text-base font-semibold text-foreground">{formatTokens(ah.lifetime_tokens)}</div>
										</div>
										<div class="rounded-md border border-border bg-[#0e0e13] p-2.5">
											<div class="text-muted-foreground">Peak day</div>
											<div class="mt-0.5 text-base font-semibold text-[#7dd3fc]">{formatTokens(ah.peak_daily_tokens)}</div>
										</div>
										<div class="rounded-md border border-border bg-[#0e0e13] p-2.5">
											<div class="text-muted-foreground">Streak / Active</div>
											<div class="mt-0.5 text-base font-semibold text-foreground">
												{ah.current_streak_days}d <span class="text-xs font-normal text-muted-foreground">(best {ah.longest_streak_days}d · {ah.active_days}d)</span>
											</div>
										</div>
									</div>
									<div class="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground tabular-nums">
										<span>
											Period ({rangeDays === 'all' ? 'All' : rangeDays}):
											<strong class="text-foreground">{formatTokens(ah.period_local_tokens)}</strong> local vs
											<strong class="text-foreground">{formatTokens(ah.period_account_tokens)}</strong> account-wide
										</span>
										{#if ah.period_untracked_tokens > 0}
											<Badge variant="warning">{formatTokens(ah.period_untracked_tokens)} other devices / web</Badge>
										{/if}
									</div>
								</Card>
							{/each}
						</div>
					</div>
				{/if}
			</section>

			<section aria-labelledby="models-table-heading" class="space-y-3">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<h2 id="models-table-heading" class="text-lg font-semibold text-foreground">Model, Effort &amp; 1-Hour Work Breakdown</h2>
					<div class="flex flex-wrap items-center gap-2">
						<div>
							<Label for="provider-filter" class="sr-only">Filter by provider</Label>
							<select
								id="provider-filter"
								bind:value={providerFilter}
								onchange={() => syncTableFilters()}
								class="min-h-8 rounded-md border border-border bg-card px-3 text-xs text-foreground"
							>
								<option value="all">All providers</option>
								<option value="codex">Codex</option>
								<option value="antigravity">Google AI Pro (Antigravity)</option>
								<option value="opencode">OpenCode Go</option>
							</select>
						</div>
						<div>
							<Label for="table-model-filter" class="sr-only">Filter by model</Label>
							<select
								id="table-model-filter"
								bind:value={tableModelFilter}
								onchange={() => syncTableFilters()}
								class="min-h-8 rounded-md border border-border bg-card px-3 text-xs text-foreground"
							>
								<option value="all">All models</option>
								{#each tableModelOptions as opt (opt.key)}
									<option value={opt.key}>
										{providerFilter === 'all' ? `${opt.provider} · ${opt.model}` : opt.model}
									</option>
								{/each}
							</select>
						</div>
						<div>
							<Label for="table-effort-filter" class="sr-only">Filter by effort</Label>
							<select
								id="table-effort-filter"
								bind:value={tableEffortFilter}
								class="min-h-8 rounded-md border border-border bg-card px-3 text-xs text-foreground"
							>
								<option value="all">All efforts</option>
								{#each tableEffortOptions as eff (eff)}
									<option value={eff}>{eff}</option>
								{/each}
							</select>
						</div>
					</div>
				</div>

				<Card class="overflow-hidden">
					<div class="overflow-x-auto">
						<table class="w-full text-left text-xs">
							<caption class="sr-only">
								Token usage, API list cost, real effective cost per 1M tokens, and 1-hour active coding rates by model and effort.
							</caption>
							<thead class="border-b border-border bg-[#0e0e13] text-muted-foreground">
								<tr>
									<th scope="col" class="px-4 py-3 font-medium">Model / Effort</th>
									<th scope="col" class="px-3 py-3 font-medium">Provider</th>
									<th scope="col" class="px-3 py-3 font-medium">Clients</th>
									<th scope="col" class="px-3 py-3 text-right font-medium">Tokens</th>
									<th scope="col" class="px-3 py-3 text-right font-medium">API Value</th>
									<th scope="col" class="px-3 py-3 text-right font-medium">List In / Out</th>
									<th scope="col" class="px-3 py-3 text-right font-medium">
										Real In / Out ({costMode === 'adjusted' ? 'Adj' : 'Raw'})
									</th>
									<th scope="col" class="px-3 py-3 text-right font-medium">1h Rate</th>
									<th scope="col" class="px-4 py-3 text-right font-medium">Active Hrs</th>
								</tr>
							</thead>
							<tbody class="divide-y divide-border">
								{#each filteredModels as m (`${m.provider}:${m.model}:${m.effort}`)}
									<tr class="hover:bg-[#17171d]">
										<td class="px-4 py-3 font-medium text-foreground">
											{m.model}
											<Badge variant="outline" class="ml-1.5">{m.effort}</Badge>
										</td>
										<td class="px-3 py-3 capitalize text-muted-foreground">{m.provider}</td>
										<td class="px-3 py-3 text-muted-foreground">{(m.clients ?? []).join(', ') || '—'}</td>
										<td class="px-3 py-3 text-right tabular-nums text-foreground">{formatTokens(m.total_tokens)}</td>
										<td class="px-3 py-3 text-right tabular-nums text-[#86efac]">{formatUSD(m.api_equiv_usd)}</td>
										<td class="px-3 py-3 text-right tabular-nums text-muted-foreground">
											{formatUSD(m.list_price_in_per_1m)} / {formatUSD(m.list_price_out_per_1m)}
										</td>
										<td class="px-3 py-3 text-right tabular-nums font-medium text-[#7dd3fc]">
											{#if costMode === 'adjusted'}
												{formatUSD(m.real_adj_in_per_1m, 3)} / {formatUSD(m.real_adj_out_per_1m, 3)}
											{:else}
												{formatUSD(m.real_raw_in_per_1m, 3)} / {formatUSD(m.real_raw_out_per_1m, 3)}
											{/if}
										</td>
										<td class="px-3 py-3 text-right tabular-nums text-foreground">
											{formatTokens(m.tokens_per_hour)}/h
											<div class="text-[11px] text-muted-foreground">
												{m.pct_5h_per_hour.toFixed(1)}% 5h · {formatUSD(m.real_usd_per_hour)}/h
											</div>
										</td>
										<td class="px-4 py-3 text-right tabular-nums text-muted-foreground">{formatHours(m.active_hours)}</td>
									</tr>
								{:else}
									<tr>
										<td colspan="9" class="px-4 py-6 text-center text-muted-foreground">
											No observed models in this window yet — names, costs, and 1h estimates populate automatically as your real usage is ingested.
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				</Card>
			</section>
		{/if}

		{#if activeTab === 'alerts'}
			<section aria-labelledby="health-heading" class="space-y-4">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<div>
						<h2 id="health-heading" class="text-lg font-semibold text-foreground">Provider Health &amp; CLI Updates</h2>
						<p class="text-sm text-muted-foreground">Auth circuit breakers, schema drift checks, and daily CLI version status.</p>
					</div>
					<Button variant="secondary" size="sm" onclick={() => void sendTestAlert()}>
						<Bell class="h-3.5 w-3.5" aria-hidden="true" />
						Send Test Telegram Alert
					</Button>
				</div>

				<Card class="overflow-hidden">
					<div class="overflow-x-auto">
						<table class="w-full text-left text-xs">
							<caption class="sr-only">Health status and installed CLI versions for enabled providers.</caption>
							<thead class="border-b border-border bg-[#0e0e13] text-muted-foreground">
								<tr>
									<th scope="col" class="px-4 py-3 font-medium">Provider</th>
									<th scope="col" class="px-3 py-3 font-medium">Auth</th>
									<th scope="col" class="px-3 py-3 font-medium">Schema</th>
									<th scope="col" class="px-3 py-3 font-medium">CLI Version</th>
									<th scope="col" class="px-4 py-3 text-right font-medium">Action</th>
								</tr>
							</thead>
							<tbody class="divide-y divide-border">
								{#each dashboard?.health ?? [] as h (h.provider)}
									<tr>
										<td class="px-4 py-3 font-medium capitalize text-foreground">{h.provider}</td>
										<td class="px-3 py-3">
											{#if h.circuit_open || !h.auth_ok}
												<Badge variant="danger">Re-login required</Badge>
											{:else}
												<Badge variant="success">Healthy</Badge>
											{/if}
										</td>
										<td class="px-3 py-3">
											{#if h.schema_drift_detected}
												<Badge variant="warning">Drift detected</Badge>
											{:else}
												<Badge variant="outline">OK</Badge>
											{/if}
										</td>
										<td class="px-3 py-3 tabular-nums text-muted-foreground">
											{h.installed_cli_version || '—'}
											{#if h.update_available && h.latest_cli_version}
												<Badge variant="info" class="ml-1.5">Latest {h.latest_cli_version}</Badge>
											{/if}
										</td>
										<td class="px-4 py-3 text-right">
											{#if h.circuit_open || !h.auth_ok}
												<Button variant="destructive" size="sm" onclick={() => void retryAuth(h.provider)}>
													Retry Auth
												</Button>
											{:else}
												<Button variant="outline" size="sm" onclick={() => void triggerPoll(h.provider)}>
													Poll Now
												</Button>
											{/if}
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				</Card>
			</section>

			<section aria-labelledby="logs-heading" class="space-y-3">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<div>
						<h2 id="logs-heading" class="text-lg font-semibold text-foreground">Logs &amp; Errors</h2>
						<p class="text-sm text-muted-foreground">
							Structured runtime logs across pollers, Hermes ingest, calibration, and alert delivery.
						</p>
					</div>
					<Button variant="outline" size="sm" onclick={() => openLogsModal('all', 'all')}>
						Show all logs &amp; errors
					</Button>
				</div>
				<Card class="overflow-hidden">
					<div class="overflow-x-auto">
						<table class="w-full text-left text-xs">
							<caption class="sr-only">Recent runtime logs, warnings, and errors.</caption>
							<thead class="border-b border-border bg-[#0e0e13] text-muted-foreground">
								<tr>
									<th scope="col" class="px-4 py-3 font-medium">Level</th>
									<th scope="col" class="px-3 py-3 font-medium">Source</th>
									<th scope="col" class="px-3 py-3 font-medium">Summary</th>
									<th scope="col" class="px-3 py-3 text-right font-medium">Time</th>
									<th scope="col" class="px-4 py-3 text-right font-medium">Details</th>
								</tr>
							</thead>
							<tbody class="divide-y divide-border">
								{#each dashboard?.logs ?? [] as lg (lg.id)}
									<tr>
										<td class="px-4 py-3">
											<Badge
												variant={lg.level === 'error'
													? 'danger'
													: lg.level === 'warn'
														? 'warning'
														: 'info'}
											>
												{lg.level.toUpperCase()}
											</Badge>
										</td>
										<td class="px-3 py-3 text-muted-foreground">
											<span class="capitalize text-foreground">{lg.provider}</span> · {lg.source}
										</td>
										<td class="px-3 py-3 font-medium text-foreground">{lg.summary}</td>
										<td class="px-3 py-3 text-right tabular-nums text-muted-foreground" aria-live="off">
											{formatTimeAgo(lg.ts, nowMs)}
										</td>
										<td class="px-4 py-3 text-right">
											<Button variant="outline" size="sm" onclick={() => openLogDetails(lg)}>
												Show more
											</Button>
										</td>
									</tr>
								{:else}
									<tr>
										<td colspan="5" class="px-4 py-6 text-center text-muted-foreground">
											No activity logs recorded yet.
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				</Card>
			</section>

			<section aria-labelledby="alerts-log-heading" class="space-y-3">
				<h2 id="alerts-log-heading" class="text-lg font-semibold text-foreground">Recent Alerts</h2>
				<Card class="overflow-hidden">
					<div class="overflow-x-auto">
						<table class="w-full text-left text-xs">
							<caption class="sr-only">Recent sent, queued, and suppressed alerts.</caption>
							<thead class="border-b border-border bg-[#0e0e13] text-muted-foreground">
								<tr>
									<th scope="col" class="px-4 py-3 font-medium">Alert</th>
									<th scope="col" class="px-3 py-3 font-medium">Rule</th>
									<th scope="col" class="px-3 py-3 font-medium">Status</th>
									<th scope="col" class="px-3 py-3 text-right font-medium">Time</th>
									<th scope="col" class="px-4 py-3 text-right font-medium">Details</th>
								</tr>
							</thead>
							<tbody class="divide-y divide-border">
								{#each dashboard?.alerts ?? [] as a (a.id)}
									<tr>
										<td class="px-4 py-3">
											<div class="font-medium text-foreground">{a.title}</div>
											<div class="text-muted-foreground">{a.body}</div>
										</td>
										<td class="px-3 py-3 text-muted-foreground">{a.rule}</td>
										<td class="px-3 py-3">
											<Badge
												variant={a.status === 'sent'
													? 'success'
													: a.status === 'queued_quiet'
														? 'warning'
														: 'outline'}
											>
												{a.status}
											</Badge>
										</td>
										<td class="px-3 py-3 text-right tabular-nums text-muted-foreground">
											{new Date(a.ts).toLocaleString()}
										</td>
										<td class="px-4 py-3 text-right">
											<Button variant="outline" size="sm" onclick={() => openAlertDetails(a)}>
												Show more
											</Button>
										</td>
									</tr>
								{:else}
									<tr>
										<td colspan="5" class="px-4 py-6 text-center text-muted-foreground">No alerts recorded yet.</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				</Card>
			</section>
		{/if}

		{#if activeTab === 'settings'}
			<section aria-labelledby="settings-heading" class="space-y-4">
				<h2 id="settings-heading" class="text-lg font-semibold text-foreground">Hub Settings</h2>
				{#if settings}
					<form class="space-y-6" onsubmit={saveSettings}>
						<Card class="p-5 space-y-4">
							<h3 class="text-sm font-semibold text-foreground">Schedule, Timezone &amp; Polling Jitter</h3>
							<div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
								<div>
									<Label for="set-tz">Timezone (IANA)</Label>
									<Input id="set-tz" bind:value={settings.timezone} class="mt-1" />
								</div>
								<div>
									<Label for="set-active-start">Active start hour</Label>
									<Input id="set-active-start" type="number" min="0" max="23" bind:value={settings.active_hours.start_hour} class="mt-1" />
								</div>
								<div>
									<Label for="set-active-end">Active end hour (24 = midnight)</Label>
									<Input id="set-active-end" type="number" min="1" max="24" bind:value={settings.active_hours.end_hour} class="mt-1" />
								</div>
								<div class="flex items-end gap-3 pb-1">
									<Switch id="set-waking" bind:checked={settings.polling.waking_hours_only} label="Poll during waking hours only" />
									<Label for="set-waking">Waking-hours-only polling</Label>
								</div>
								<div>
									<Label for="set-jitter-min">Jitter min (minutes)</Label>
									<Input id="set-jitter-min" type="number" min="0" max="30" bind:value={settings.polling.jitter_min_minutes} class="mt-1" />
								</div>
								<div>
									<Label for="set-jitter-max">Jitter max (minutes)</Label>
									<Input id="set-jitter-max" type="number" min="0" max="59" bind:value={settings.polling.jitter_max_minutes} class="mt-1" />
								</div>
								<div>
									<Label for="set-tg-chat">Telegram Chat ID</Label>
									<Input id="set-tg-chat" bind:value={settings.telegram.chat_id} class="mt-1" />
								</div>
								<div class="flex items-end gap-3 pb-1">
									<Switch id="set-tg-enabled" bind:checked={settings.telegram.enabled} label="Enable Telegram outbound alerts" />
									<Label for="set-tg-enabled">Telegram enabled</Label>
								</div>
							</div>
						</Card>

						<Card class="p-5 space-y-4">
							<h3 class="text-sm font-semibold text-foreground">Alert Thresholds &amp; Planner Goals</h3>
							<div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
								<div>
									<Label for="set-warn5">5h Warning (%)</Label>
									<Input id="set-warn5" type="number" min="1" max="100" bind:value={settings.alerts.warn_5h_pct} class="mt-1" />
								</div>
								<div>
									<Label for="set-crit5">5h Critical (%)</Label>
									<Input id="set-crit5" type="number" min="1" max="100" bind:value={settings.alerts.crit_5h_pct} class="mt-1" />
								</div>
								<div>
									<Label for="set-warnw">Weekly Warning (%)</Label>
									<Input id="set-warnw" type="number" min="1" max="100" bind:value={settings.alerts.warn_weekly_pct} class="mt-1" />
								</div>
								<div>
									<Label for="set-lead">Weekly underuse lead (hours)</Label>
									<Input id="set-lead" type="number" min="1" max="168" bind:value={settings.alerts.weekly_underuse_lead_hours} class="mt-1" />
								</div>
								<div>
									<Label for="set-target">Target weekly remaining (%)</Label>
									<Input id="set-target" type="number" min="0" max="50" bind:value={settings.alerts.weekly_target_remaining_pct} class="mt-1" />
								</div>
								<div>
									<Label for="set-minrem">Min remaining for alert (%)</Label>
									<Input id="set-minrem" type="number" min="0" max="100" bind:value={settings.alerts.weekly_underuse_min_remaining_pct} class="mt-1" />
								</div>
							</div>
							<div class="grid gap-3 pt-2 sm:grid-cols-2 lg:grid-cols-4">
								<div class="flex items-center gap-2.5">
									<Switch id="tog-wm" bind:checked={settings.alerts.enable_weekly_monthly_reset_alerts} label="Weekly and monthly reset alerts" />
									<Label for="tog-wm">Weekly/monthly resets</Label>
								</div>
								<div class="flex items-center gap-2.5">
									<Switch id="tog-5h" bind:checked={settings.alerts.enable_5h_reset_alerts} label="5-hour reset alerts" />
									<Label for="tog-5h">5-hour resets</Label>
								</div>
								<div class="flex items-center gap-2.5">
									<Switch id="tog-clock" bind:checked={settings.alerts.enable_start_clock_nudge} label="Start-the-clock nudge" />
									<Label for="tog-clock">Start-the-clock nudge</Label>
								</div>
								<div class="flex items-center gap-2.5">
									<Switch id="tog-upd" bind:checked={settings.alerts.enable_cli_update_alerts} label="Daily CLI update alerts" />
									<Label for="tog-upd">Daily CLI update alerts</Label>
								</div>
							</div>
						</Card>

						<Card class="p-5 space-y-4">
							<h3 class="text-sm font-semibold text-foreground">Providers &amp; Monthly Plans</h3>
							<div class="grid gap-4 md:grid-cols-2">
								{#each Object.keys(settings.providers) as key (key)}
									<div class="rounded-lg border border-border bg-[#0e0e13] p-4 space-y-3">
										<div class="flex items-center justify-between">
											<span class="font-medium capitalize text-foreground">{settings.providers[key].display_name || key}</span>
											<Switch
												id={`prov-en-${key}`}
												bind:checked={settings.providers[key].enabled}
												label={`Enable ${key} provider`}
											/>
										</div>
										<div class="grid gap-3 sm:grid-cols-3">
											<div>
												<Label for={`prov-price-${key}`}>Monthly ($)</Label>
												<Input
													id={`prov-price-${key}`}
													type="number"
													step="0.5"
													bind:value={settings.providers[key].monthly_price_usd}
													class="mt-1"
												/>
											</div>
											<div>
												<Label for={`prov-day-${key}`}>Billing day</Label>
												<Input
													id={`prov-day-${key}`}
													type="number"
													min="1"
													max="28"
													bind:value={settings.providers[key].billing_reset_day}
													class="mt-1"
												/>
											</div>
											<div>
												<Label for={`prov-5h-${key}`}>5h cap</Label>
												<select
													id={`prov-5h-${key}`}
													bind:value={settings.providers[key].has_5h_limit_override}
													class="mt-1 min-h-9 w-full rounded-md border border-border bg-[#0d0d11] px-2 text-xs text-foreground"
												>
													<option value="auto">Auto</option>
													<option value="true">Has 5h cap</option>
													<option value="false">No 5h cap</option>
												</select>
											</div>
										</div>
									</div>
								{/each}
							</div>
						</Card>

						<Card class="p-5 space-y-4">
							<div>
								<h3 class="text-sm font-semibold text-foreground">Model API List Pricing ($ per 1M tokens)</h3>
								<p class="mt-1 text-xs text-muted-foreground">
									Unlisted observed models automatically fall back to their provider's <code>default</code> row.
								</p>
							</div>
							{#if (dashboard?.unpriced_observed_models ?? []).length > 0}
								<div class="flex flex-wrap items-center gap-2 rounded-lg border border-[#a16207] bg-[#291a03] px-3 py-2 text-xs text-[#fde68a]">
									<span>Observed models using default pricing:</span>
									{#each dashboard?.unpriced_observed_models ?? [] as um (`${um.provider}:${um.model}`)}
										<button
											type="button"
											onclick={() => addPricingRow(um.provider, um.model)}
											class="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[#ca8a04] bg-[#3a2505] px-2.5 py-0.5 font-medium text-[#fef08a] hover:bg-[#4d3207]"
										>
											<Plus class="h-3 w-3" aria-hidden="true" />
											Add {um.provider}/{um.model}
										</button>
									{/each}
								</div>
							{/if}
							<div class="overflow-x-auto">
								<table class="w-full text-left text-xs">
									<caption class="sr-only">
										Editable reference API list pricing per 1M tokens for each provider and model.
									</caption>
									<thead class="border-b border-border bg-[#0e0e13] text-muted-foreground">
										<tr>
											<th scope="col" class="px-3 py-2 font-medium">Provider</th>
											<th scope="col" class="px-3 py-2 font-medium">Model</th>
											<th scope="col" class="px-3 py-2 font-medium">Input ($/1M)</th>
											<th scope="col" class="px-3 py-2 font-medium">Cached In ($/1M)</th>
											<th scope="col" class="px-3 py-2 font-medium">Output ($/1M)</th>
											<th scope="col" class="px-3 py-2 font-medium">Reasoning ($/1M)</th>
											<th scope="col" class="px-3 py-2 text-right font-medium">Action</th>
										</tr>
									</thead>
									<tbody class="divide-y divide-border">
										{#each settings.model_pricing as row, i (`${row.provider}:${row.model}:${i}`)}
											<tr>
												<td class="px-3 py-2 capitalize text-muted-foreground">{row.provider}</td>
												<td class="px-3 py-2 font-medium text-foreground">{row.model}</td>
												<td class="px-3 py-2">
													<Input
														type="number"
														step="0.001"
														min="0"
														aria-label={`${row.provider} ${row.model} input price per 1M`}
														bind:value={row.input_per_1m}
														class="min-w-20"
													/>
												</td>
												<td class="px-3 py-2">
													<Input
														type="number"
														step="0.001"
														min="0"
														aria-label={`${row.provider} ${row.model} cached input price per 1M`}
														bind:value={row.cached_input_per_1m}
														class="min-w-20"
													/>
												</td>
												<td class="px-3 py-2">
													<Input
														type="number"
														step="0.001"
														min="0"
														aria-label={`${row.provider} ${row.model} output price per 1M`}
														bind:value={row.output_per_1m}
														class="min-w-20"
													/>
												</td>
												<td class="px-3 py-2">
													<Input
														type="number"
														step="0.001"
														min="0"
														aria-label={`${row.provider} ${row.model} reasoning price per 1M`}
														bind:value={row.reasoning_per_1m}
														class="min-w-20"
													/>
												</td>
												<td class="px-3 py-2 text-right">
													{#if row.model !== 'default'}
														<Button
															variant="ghost"
															size="icon"
															aria-label={`Remove ${row.provider} ${row.model} pricing row`}
															onclick={() => removePricingRow(i)}
														>
															<Trash2 class="h-3.5 w-3.5 text-[#fca5a5]" aria-hidden="true" />
														</Button>
													{:else}
														<span class="text-[11px] text-muted-foreground">fallback</span>
													{/if}
												</td>
											</tr>
										{/each}
									</tbody>
								</table>
							</div>
							<div class="grid gap-3 rounded-lg border border-border bg-[#0e0e13] p-3 sm:grid-cols-6 sm:items-end">
								<div>
									<Label for="new-price-prov">Provider</Label>
									<select
										id="new-price-prov"
										bind:value={newPriceProvider}
										class="mt-1 min-h-9 w-full rounded-md border border-border bg-[#0d0d11] px-2 text-xs text-foreground"
									>
										<option value="codex">codex</option>
										<option value="antigravity">antigravity</option>
										<option value="opencode">opencode</option>
										<option value="claude">claude</option>
									</select>
								</div>
								<div>
									<Label for="new-price-model">Model ID</Label>
									<Input id="new-price-model" placeholder="e.g. model-name" bind:value={newPriceModel} class="mt-1" />
								</div>
								<div>
									<Label for="new-price-in">In ($/1M)</Label>
									<Input id="new-price-in" type="number" step="0.001" min="0" bind:value={newPriceIn} class="mt-1" />
								</div>
								<div>
									<Label for="new-price-cached">Cached ($/1M)</Label>
									<Input id="new-price-cached" type="number" step="0.001" min="0" bind:value={newPriceCached} class="mt-1" />
								</div>
								<div>
									<Label for="new-price-out">Out ($/1M)</Label>
									<Input id="new-price-out" type="number" step="0.001" min="0" bind:value={newPriceOut} class="mt-1" />
								</div>
								<div>
									<Button variant="secondary" class="w-full" onclick={() => addPricingRow()}>
										<Plus class="h-3.5 w-3.5" aria-hidden="true" />
										Add model
									</Button>
								</div>
							</div>
						</Card>

						<div class="flex justify-end">
							<Button type="submit" disabled={savingSettings}>
								{savingSettings ? 'Saving...' : 'Save Settings'}
							</Button>
						</div>
					</form>
				{:else}
					<Card class="p-6">
						<p class="text-sm text-muted-foreground">Loading settings...</p>
					</Card>
				{/if}
			</section>
		{/if}
	</main>

	<footer class="border-t border-border bg-[#0d0d11] px-4 py-4 text-center text-xs text-muted-foreground">
		AI Tracker · Local-first, zero prompt storage, ToS-safe official CLI polling ·
		<a href="/metrics" rel="external" data-sveltekit-reload class="underline hover:text-foreground">Prometheus metrics</a>
	</footer>
</div>

<dialog
	bind:this={calDialog}
	aria-labelledby="cal-dialog-title"
	class="m-auto w-full max-w-md rounded-xl border border-border bg-card p-6 text-card-foreground shadow-2xl"
>
	<form onsubmit={submitCalibration} class="space-y-4">
		<div>
			<h2 id="cal-dialog-title" class="text-lg font-semibold text-foreground">
				Calibrate {calProvider} ({calBucket})
			</h2>
			<p class="mt-1 text-xs text-muted-foreground">
				Enter the used percentages shown in your provider console. Leaves zero scraper footprint.
			</p>
		</div>
		<div class="grid gap-3 sm:grid-cols-2">
			<div>
				<Label for="cal-5h">5-Hour Used (%)</Label>
				<Input id="cal-5h" type="number" min="0" max="100" step="0.1" bind:value={cal5h} class="mt-1" />
			</div>
			<div>
				<Label for="cal-weekly">Weekly Used (%)</Label>
				<Input id="cal-weekly" type="number" min="0" max="100" step="0.1" bind:value={calWeekly} class="mt-1" />
			</div>
			{#if calProvider === 'opencode'}
				<div class="sm:col-span-2">
					<Label for="cal-monthly">Monthly Used (%)</Label>
					<Input id="cal-monthly" type="number" min="0" max="100" step="0.1" bind:value={calMonthly} class="mt-1" />
				</div>
			{/if}
		</div>
		<div class="flex justify-end gap-2 pt-2">
			<Button variant="outline" onclick={() => calDialog?.close()}>Cancel</Button>
			<Button type="submit" disabled={calSubmitting}>
				{calSubmitting ? 'Saving...' : 'Apply Calibration'}
			</Button>
		</div>
	</form>
</dialog>

<dialog
	bind:this={detailsDialog}
	aria-labelledby="details-dialog-title"
	class="m-auto w-full max-w-3xl rounded-xl border border-border bg-card p-6 text-card-foreground shadow-2xl"
>
	<div class="space-y-4">
		<div class="flex items-start justify-between gap-3">
			<div>
				<h2 id="details-dialog-title" class="text-lg font-semibold text-foreground">
					{#if detailsMode === 'log' && selectedLog}
						Log Details
					{:else if detailsMode === 'alert' && selectedAlert}
						Alert Details
					{:else}
						Activity Logs &amp; Errors
					{/if}
				</h2>
				<p class="mt-0.5 text-xs text-muted-foreground">
					{#if detailsMode === 'list'}
						Filter full runtime history across pollers, ingest pipelines, calibration, and alerts.
					{:else}
						Full diagnostic metadata captured locally without storing prompt or source-code content.
					{/if}
				</p>
			</div>
			<Button variant="outline" size="sm" onclick={() => detailsDialog?.close()}>Close</Button>
		</div>

		{#if detailsMode === 'log' && selectedLog}
			<div class="space-y-3 rounded-lg border border-border bg-[#0e0e13] p-4 text-xs">
				<div class="flex flex-wrap items-center gap-2">
					<Badge
						variant={selectedLog.level === 'error'
							? 'danger'
							: selectedLog.level === 'warn'
								? 'warning'
								: 'info'}
					>
						{selectedLog.level.toUpperCase()}
					</Badge>
					<Badge variant="outline">{selectedLog.provider}</Badge>
					<Badge variant="outline">{selectedLog.source}</Badge>
					<span class="tabular-nums text-muted-foreground">{new Date(selectedLog.ts).toLocaleString()}</span>
				</div>
				<div class="text-sm font-medium text-foreground">{selectedLog.summary}</div>
				<pre class="overflow-x-auto rounded-md border border-border bg-[#09090b] p-3 font-mono text-xs whitespace-pre-wrap text-foreground">{selectedLog.details || 'No extra diagnostic details.'}</pre>
			</div>
			<div class="flex justify-end">
				<Button variant="secondary" size="sm" onclick={() => openLogsModal('all', 'all')}>
					View all logs
				</Button>
			</div>
		{:else if detailsMode === 'alert' && selectedAlert}
			<div class="space-y-3 rounded-lg border border-border bg-[#0e0e13] p-4 text-xs">
				<div class="flex flex-wrap items-center gap-2">
					<Badge
						variant={selectedAlert.severity === 'critical'
							? 'danger'
							: selectedAlert.severity === 'warning'
								? 'warning'
								: 'info'}
					>
						{selectedAlert.severity.toUpperCase()}
					</Badge>
					<Badge variant="outline">{selectedAlert.provider}</Badge>
					<Badge variant="outline">{selectedAlert.rule}</Badge>
					<Badge
						variant={selectedAlert.status === 'sent'
							? 'success'
							: selectedAlert.status === 'queued_quiet'
								? 'warning'
								: 'outline'}
					>
						{selectedAlert.status}
					</Badge>
					<span class="tabular-nums text-muted-foreground">{new Date(selectedAlert.ts).toLocaleString()}</span>
				</div>
				<div class="text-sm font-medium text-foreground">{selectedAlert.title}</div>
				<pre class="overflow-x-auto rounded-md border border-border bg-[#09090b] p-3 font-mono text-xs whitespace-pre-wrap text-foreground">{selectedAlert.body || 'No alert message body.'}</pre>
			</div>
		{:else}
			<div class="flex flex-wrap items-end gap-3">
				<div>
					<Label for="modal-log-level">Severity</Label>
					<select
						id="modal-log-level"
						bind:value={logLevelFilter}
						onchange={() => void loadModalLogs()}
						class="mt-1 min-h-9 rounded-md border border-border bg-[#0d0d11] px-3 text-xs text-foreground"
					>
						<option value="all">All levels</option>
						<option value="error">Errors</option>
						<option value="warn">Warnings</option>
						<option value="info">Info</option>
					</select>
				</div>
				<div>
					<Label for="modal-log-provider">Provider</Label>
					<select
						id="modal-log-provider"
						bind:value={logProviderFilter}
						onchange={() => void loadModalLogs()}
						class="mt-1 min-h-9 rounded-md border border-border bg-[#0d0d11] px-3 text-xs text-foreground"
					>
						<option value="all">All providers</option>
						<option value="codex">codex</option>
						<option value="antigravity">antigravity</option>
						<option value="opencode">opencode</option>
						<option value="claude">claude</option>
						<option value="system">system</option>
					</select>
				</div>
				<Button variant="secondary" size="sm" onclick={() => void loadModalLogs()}>
					<RefreshCw class={`h-3.5 w-3.5 ${modalLogsLoading ? 'spin-sync' : ''}`} aria-hidden="true" />
					Refresh
				</Button>
			</div>

			<div class="max-h-[55vh] overflow-y-auto rounded-lg border border-border bg-[#0e0e13]">
				{#if modalLogsLoading}
					<p class="p-4 text-xs text-muted-foreground">Loading logs…</p>
				{:else if modalLogs.length === 0}
					<p class="p-4 text-xs text-muted-foreground">No logs match the selected filter.</p>
				{:else}
					<ul class="divide-y divide-border text-xs">
						{#each modalLogs as item (item.id)}
							<li class="space-y-1.5 p-3">
								<div class="flex flex-wrap items-center justify-between gap-2">
									<div class="flex flex-wrap items-center gap-1.5">
										<Badge
											variant={item.level === 'error'
												? 'danger'
												: item.level === 'warn'
													? 'warning'
													: 'info'}
										>
											{item.level.toUpperCase()}
										</Badge>
										<span class="font-medium capitalize text-foreground">{item.provider}</span>
										<span class="text-muted-foreground">· {item.source}</span>
									</div>
									<span class="tabular-nums text-muted-foreground">{new Date(item.ts).toLocaleString()}</span>
								</div>
								<div class="font-medium text-foreground">{item.summary}</div>
								{#if item.details}
									<pre class="overflow-x-auto rounded bg-[#09090b] p-2 font-mono text-[11px] whitespace-pre-wrap text-muted-foreground">{item.details}</pre>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
			</div>
		{/if}
	</div>
</dialog>
