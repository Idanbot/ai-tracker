<script lang="ts">
	import {
		Activity,
		BarChart3,
		Bell,
		Clock,
		ExternalLink,
		Monitor,
		Moon,
		RefreshCw,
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
		onCycleTheme
	}: Props = $props();

	const ranges: RangeID[] = ['7d', '14d', '30d', '90d', 'all'];
	const themeLabel = $derived(
		theme === 'dark' ? 'Dark' : theme === 'light' ? 'Light' : 'Auto'
	);
</script>

<header class="sticky top-0 z-30 border-b border-border bg-header backdrop-blur-xl">
	<div
		class="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-3 px-4 py-3.5 sm:px-6"
	>
		<div class="flex items-center gap-3">
			<div
				class="semantic-info flex h-10 w-10 items-center justify-center rounded-xl border"
				aria-hidden="true"
			>
				<Activity class="h-5 w-5" aria-hidden="true" />
			</div>
			<div>
				<h1 class="text-lg font-semibold tracking-tight text-foreground sm:text-xl">AI Tracker</h1>
				<p class="text-xs text-muted-foreground">
					Quota reset planner, model ROI &amp; 1-hour work hub
				</p>
			</div>
		</div>

		<div class="flex flex-wrap items-center gap-2">
			<div
				class={`inline-flex min-h-8 min-w-[13rem] items-center justify-center gap-2 rounded-full border px-3 text-xs font-medium whitespace-nowrap ${
					!connected
						? 'semantic-danger'
						: syncing
							? 'semantic-info'
							: 'semantic-success'
				}`}
			>
				{#if syncing}
					<span class="buffer-ring !h-3.5 !w-3.5" aria-hidden="true"></span>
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
						<span class="tabular-nums opacity-90" aria-live="off">
							· {formatTimeAgo(lastSyncedAt, nowMs)}
						</span>
					{/if}
				{/if}
			</div>

			<div
				class="flex items-center gap-0.5 rounded-full border border-border bg-surface p-1 shadow-xs"
				role="group"
				aria-label="Time range"
			>
				{#each ranges as r (r)}
					<button
						type="button"
						aria-pressed={rangeDays === r}
						onclick={() => onSelectRange(r)}
						class={`min-h-7 cursor-pointer rounded-full px-3 text-xs font-medium transition-[background-color,color,transform] duration-150 active:scale-[0.96] ${
							rangeDays === r
								? 'bg-primary text-primary-foreground shadow-xs'
								: 'text-muted-foreground hover:text-foreground'
						}`}
					>
						{r === 'all' ? 'All' : r}
					</button>
				{/each}
			</div>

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
				<span class="hidden sm:inline">{themeLabel}</span>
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
				class="inline-flex min-h-8 items-center gap-1.5 rounded-md border border-border bg-secondary px-3 text-xs font-medium text-secondary-foreground transition-colors hover:bg-muted"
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
				onclick={() => onSelectTab('overview')}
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
				onclick={() => onSelectTab('models')}
				class={`inline-flex min-h-10 cursor-pointer items-center gap-2 border-b-2 px-4 text-sm font-medium whitespace-nowrap transition-colors ${
					activeTab === 'models'
						? 'border-primary text-foreground'
						: 'border-transparent text-muted-foreground hover:text-foreground'
				}`}
			>
				<BarChart3 class="h-4 w-4" aria-hidden="true" />
				ROI, Models &amp; 1h Work
			</button>
			<button
				type="button"
				role="tab"
				aria-selected={activeTab === 'alerts'}
				onclick={() => onSelectTab('alerts')}
				class={`inline-flex min-h-10 cursor-pointer items-center gap-2 border-b-2 px-4 text-sm font-medium whitespace-nowrap transition-colors ${
					activeTab === 'alerts'
						? 'border-primary text-foreground'
						: 'border-transparent text-muted-foreground hover:text-foreground'
				}`}
			>
				<Bell class="h-4 w-4" aria-hidden="true" />
				Health, Logs &amp; Alerts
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
