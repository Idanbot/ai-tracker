<script lang="ts">
	import {
		Activity,
		BarChart3,
		Bell,
		CalendarRange,
		Check,
		Clock,
		ExternalLink,
		Monitor,
		Moon,
		RefreshCw,
		Save,
		Settings as SettingsIcon,
		Sun
	} from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import { formatTimeAgo } from '$lib/format';
	import type { LogCounts, RangeID, TabID, ThemePreference } from '$lib/types';

	interface Props {
		activeTab: TabID;
		rangeDays: RangeID;
		connected: boolean;
		syncing: boolean;
		lastSyncedAt: string;
		nowMs: number;
		logCounts?: LogCounts;
		theme: ThemePreference;
		onSelectTab: (tab: TabID) => void;
		onSelectRange: (range: RangeID) => void;
		onRefresh: () => void;
		onCycleTheme: () => void;
		onOpenHistory?: () => void;
		settingsLoaded?: boolean;
		settingsDirty?: boolean;
		settingsSaving?: boolean;
		settingsSaveState?: 'idle' | 'dirty' | 'saving' | 'saved' | 'error';
		settingsSavedAt?: string;
		onSaveSettings?: () => void;
		onDiscardSettings?: () => void;
	}

	let {
		activeTab,
		rangeDays,
		connected,
		syncing,
		lastSyncedAt,
		nowMs,
		logCounts,
		theme,
		onSelectTab,
		onSelectRange,
		onRefresh,
		onCycleTheme,
		onOpenHistory,
		settingsLoaded = false,
		settingsDirty = false,
		settingsSaving = false,
		settingsSaveState = 'idle',
		settingsSavedAt = '',
		onSaveSettings,
		onDiscardSettings
	}: Props = $props();

	const ranges: RangeID[] = ['7d', '14d', '30d', '90d', 'all'];
	const themeLabel = $derived(
		theme === 'dark' ? 'Dark' : theme === 'light' ? 'Light' : 'Auto'
	);
	const savedTimeLabel = $derived(
		settingsSavedAt
			? new Date(settingsSavedAt).toLocaleTimeString([], {
					hour: '2-digit',
					minute: '2-digit',
					second: '2-digit'
				})
			: ''
	);
</script>

<header class="sticky top-0 z-30 border-b border-border bg-header backdrop-blur-md">
	<div
		class="mx-auto flex max-w-[90rem] flex-wrap items-center justify-between gap-2 px-4 py-2 sm:px-6"
	>
		<div class="flex items-center gap-2.5">
			<div
				class="semantic-info flex h-8 w-8 items-center justify-center rounded-lg border"
				aria-hidden="true"
			>
				<Activity class="h-4 w-4" aria-hidden="true" />
			</div>
			<div class="flex flex-wrap items-baseline gap-2">
				<h1 class="text-base font-semibold tracking-tight text-foreground sm:text-lg">AI Tracker</h1>
				<p class="hidden text-xs text-muted-foreground xl:inline">
					Quota reset planner, model ROI &amp; Monte Carlo forecasts
				</p>
			</div>
		</div>

		<div class="flex flex-wrap items-center gap-1.5">
			<div
				class={`inline-flex min-h-7 items-center justify-center gap-1.5 rounded-full border px-2.5 text-[11px] font-medium whitespace-nowrap ${
					!connected
						? 'semantic-danger'
						: syncing
							? 'semantic-info'
							: 'semantic-success'
				}`}
			>
				{#if syncing}
					<span class="buffer-ring !h-3 !w-3" aria-hidden="true"></span>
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
					<span>Live</span>
					{#if lastSyncedAt}
						<span class="tabular-nums opacity-90" aria-live="off">
							· {formatTimeAgo(lastSyncedAt, nowMs)}
						</span>
					{/if}
				{/if}
			</div>

			<div
				class="flex items-center gap-0.5 rounded-full border border-border bg-surface p-0.5 shadow-xs"
				role="group"
				aria-label="Time range"
			>
				{#each ranges as r (r)}
					<button
						type="button"
						aria-pressed={rangeDays === r}
						onclick={() => onSelectRange(r)}
						class={`min-h-6 cursor-pointer rounded-full px-2.5 text-[11px] font-medium transition-[background-color,color,transform] duration-150 active:scale-[0.96] ${
							rangeDays === r
								? 'bg-primary text-primary-foreground shadow-xs'
								: 'text-muted-foreground hover:text-foreground'
						}`}
					>
						{r === 'all' ? 'All' : r}
					</button>
				{/each}
			</div>

			{#if onOpenHistory}
				<Button
					variant="outline"
					size="sm"
					aria-label="History: weekly and monthly usage"
					title="Open historical weekly & monthly usage"
					onclick={onOpenHistory}
				>
					<CalendarRange class="h-3.5 w-3.5" aria-hidden="true" />
					<span class="hidden md:inline">History</span>
				</Button>
			{/if}

			<Button
				variant="outline"
				size="sm"
				aria-label={`Color theme: ${themeLabel}. Click to cycle theme.`}
				title={`Theme: ${themeLabel}`}
				onclick={onCycleTheme}
			>
				{#if theme === 'dark'}
					<Moon class="h-3.5 w-3.5" aria-hidden="true" />
				{:else if theme === 'light'}
					<Sun class="h-3.5 w-3.5" aria-hidden="true" />
				{:else}
					<Monitor class="h-3.5 w-3.5" aria-hidden="true" />
				{/if}
				<span class="hidden lg:inline">{themeLabel}</span>
			</Button>

			<Button
				variant="secondary"
				size="sm"
				aria-label="Refresh dashboard"
				disabled={syncing}
				onclick={onRefresh}
			>
				<RefreshCw class={`h-3.5 w-3.5 ${syncing ? 'spin-sync' : ''}`} aria-hidden="true" />
				<span class="hidden sm:inline">Refresh</span>
			</Button>

			<a
				href="/grafana/"
				rel="external"
				data-sveltekit-reload
				aria-label="Grafana dashboards"
				title="Open Grafana"
				class="inline-flex min-h-8 items-center gap-1 rounded-md border border-border bg-secondary px-2.5 text-xs font-medium text-secondary-foreground transition-colors hover:bg-muted"
			>
				<span class="hidden sm:inline">Grafana</span>
				<ExternalLink class="h-3.5 w-3.5" aria-hidden="true" />
			</a>
		</div>
	</div>

	<nav aria-label="Primary" class="mx-auto max-w-[90rem] px-4 sm:px-6">
		<div class="flex flex-wrap items-center justify-between gap-2">
			<div class="flex gap-1 overflow-x-auto" role="tablist" aria-label="Dashboard sections">
				<button
					type="button"
					role="tab"
					aria-selected={activeTab === 'overview'}
					onclick={() => onSelectTab('overview')}
					class={`inline-flex min-h-9 cursor-pointer items-center gap-1.5 border-b-2 px-3.5 text-xs font-medium whitespace-nowrap transition-colors sm:text-sm ${
						activeTab === 'overview'
							? 'border-primary text-foreground'
							: 'border-transparent text-muted-foreground hover:text-foreground'
					}`}
				>
					<Clock class="h-3.5 w-3.5" aria-hidden="true" />
					Overview &amp; Quotas
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={activeTab === 'models'}
					onclick={() => onSelectTab('models')}
					class={`inline-flex min-h-9 cursor-pointer items-center gap-1.5 border-b-2 px-3.5 text-xs font-medium whitespace-nowrap transition-colors sm:text-sm ${
						activeTab === 'models'
							? 'border-primary text-foreground'
							: 'border-transparent text-muted-foreground hover:text-foreground'
					}`}
				>
					<BarChart3 class="h-3.5 w-3.5" aria-hidden="true" />
					ROI &amp; Models
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={activeTab === 'alerts'}
					onclick={() => onSelectTab('alerts')}
					class={`inline-flex min-h-9 cursor-pointer items-center gap-1.5 border-b-2 px-3.5 text-xs font-medium whitespace-nowrap transition-colors sm:text-sm ${
						activeTab === 'alerts'
							? 'border-primary text-foreground'
							: 'border-transparent text-muted-foreground hover:text-foreground'
					}`}
				>
					<Bell class="h-3.5 w-3.5" aria-hidden="true" />
					Health &amp; Logs
					{#if (logCounts?.errors_24h ?? 0) > 0}
						<Badge variant="danger">{logCounts?.errors_24h} err</Badge>
					{/if}
					{#if (logCounts?.warnings_24h ?? 0) > 0}
						<Badge variant="warning">{logCounts?.warnings_24h} warn</Badge>
					{/if}
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={activeTab === 'settings'}
					onclick={() => onSelectTab('settings')}
					class={`inline-flex min-h-9 cursor-pointer items-center gap-1.5 border-b-2 px-3.5 text-xs font-medium whitespace-nowrap transition-colors sm:text-sm ${
						activeTab === 'settings'
							? 'border-primary text-foreground'
							: 'border-transparent text-muted-foreground hover:text-foreground'
					}`}
				>
					<SettingsIcon class="h-3.5 w-3.5" aria-hidden="true" />
					Settings
					{#if settingsDirty && activeTab !== 'settings'}
						<Badge variant="warning">unsaved</Badge>
					{/if}
				</button>
			</div>

			{#if activeTab === 'settings' && settingsLoaded && onSaveSettings}
				<div class="flex flex-wrap items-center gap-2 py-1">
					{#if settingsSaveState === 'saving' || settingsSaving}
						<Badge variant="info">Saving…</Badge>
					{:else if settingsSaveState === 'error'}
						<Badge variant="danger">Save failed</Badge>
					{:else if settingsDirty}
						<Badge variant="warning">Unsaved changes</Badge>
					{:else if settingsSaveState === 'saved'}
						<Badge variant="success">
							<Check class="mr-0.5 inline h-3 w-3" aria-hidden="true" />
							Saved{savedTimeLabel ? ` · ${savedTimeLabel}` : ''}
						</Badge>
					{/if}
					{#if settingsDirty && onDiscardSettings}
						<Button variant="ghost" size="sm" onclick={onDiscardSettings} disabled={settingsSaving}>
							Discard
						</Button>
					{/if}
					<Button
						size="sm"
						variant={settingsDirty ? 'default' : 'secondary'}
						disabled={settingsSaving}
						onclick={onSaveSettings}
					>
						<Save class="h-3.5 w-3.5" aria-hidden="true" />
						{settingsSaving ? 'Saving…' : 'Save Settings'}
					</Button>
				</div>
			{/if}
		</div>
	</nav>
</header>
