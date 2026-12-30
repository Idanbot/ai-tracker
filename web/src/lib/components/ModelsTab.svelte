<script lang="ts">
	import {
		ArrowDown,
		ArrowUp,
		Award,
		ChevronDown,
		ChevronUp,
		CreditCard,
		Flame,
		Search,
		Sparkles,
		TrendingUp,
		Trophy,
		Zap
	} from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import Input from '$lib/components/ui/input/Input.svelte';
	import Label from '$lib/components/ui/label/Label.svelte';
	import Select from '$lib/components/ui/select/Select.svelte';
	import { formatHours, formatPct, formatTokens, formatUSD } from '$lib/format';
	import {
		effortsForFilter,
		filterModelRows,
		paginateRows,
		sortModelRows,
		uniqueModels,
		uniqueProviders
	} from '$lib/selectors';
	import type {
		AccountHistoryView,
		AchievementBadge,
		BillingSummary,
		ModelRow,
		ModelSortKey,
		ProviderROISummary,
		RangeID,
		SortDir,
		StaticChartsPayload
	} from '$lib/types';

	interface Props {
		rangeDays: RangeID;
		models: ModelRow[];
		roi: ProviderROISummary[];
		accountHistory: AccountHistoryView[];
		billingSummary?: BillingSummary;
		staticData: StaticChartsPayload | null;
		onManageBilling: () => void;
	}

	let {
		rangeDays,
		models,
		roi,
		accountHistory,
		billingSummary,
		staticData,
		onManageBilling
	}: Props = $props();

	let costMode = $state<'adjusted' | 'raw'>('adjusted');
	let providerFilter = $state<string>('all');
	let tableModelFilter = $state<string>('all');
	let tableEffortFilter = $state<string>('all');
	let searchQuery = $state<string>('');
	let sortKey = $state<ModelSortKey>('api_equiv_usd');
	let sortDir = $state<SortDir>('desc');
	let showAllModels = $state<boolean>(false);
	let subView = $state<'roi_models' | 'insights' | 'history' | 'all'>('roi_models');

	const providerOptions = $derived(uniqueProviders(models));
	const modelOptions = $derived(uniqueModels(models, providerFilter));
	const effortOptions = $derived(effortsForFilter(models, providerFilter, tableModelFilter));

	const filteredSorted = $derived.by(() => {
		const filtered = filterModelRows(
			models,
			providerFilter,
			tableModelFilter,
			tableEffortFilter,
			searchQuery
		);
		return sortModelRows(filtered, sortKey, sortDir);
	});
	const visibleRows = $derived(paginateRows(filteredSorted, showAllModels, 5));
	const hiddenCount = $derived(Math.max(0, filteredSorted.length - 5));

	const topModels = $derived(models.slice(0, 2));
	const totalMonthlyPlanUSD = $derived(
		billingSummary?.current_monthly_usd ?? roi.reduce((sum, r) => sum + r.monthly_price_usd, 0)
	);
	const totalSpentUSD = $derived(billingSummary?.total_spent_usd ?? totalMonthlyPlanUSD);
	const totalAPIEquivUSD = $derived(roi.reduce((sum, r) => sum + r.tracked_api_equiv_usd, 0));
	const rangeLabel = $derived(rangeDays === 'all' ? 'All' : rangeDays);
	const insights = $derived(staticData?.insights ?? null);

	function syncFilters() {
		const mOpts = uniqueModels(models, providerFilter);
		if (tableModelFilter !== 'all' && !mOpts.some((m) => m.key === tableModelFilter)) {
			tableModelFilter = 'all';
		}
		const eOpts = effortsForFilter(models, providerFilter, tableModelFilter);
		if (tableEffortFilter !== 'all' && !eOpts.includes(tableEffortFilter)) {
			tableEffortFilter = 'all';
		}
	}

	function toggleSort(key: ModelSortKey) {
		if (sortKey === key) {
			sortDir = sortDir === 'desc' ? 'asc' : 'desc';
		} else {
			sortKey = key;
			sortDir = key === 'model' ? 'asc' : 'desc';
		}
	}

	function billingFor(provider: string) {
		return billingSummary?.by_provider.find((bp) => bp.provider === provider) ?? null;
	}

	function tierColor(tier: AchievementBadge['tier']): string {
		if (tier === 'platinum') return 'var(--tier-platinum)';
		if (tier === 'gold') return 'var(--tier-gold)';
		if (tier === 'silver') return 'var(--tier-silver)';
		if (tier === 'bronze') return 'var(--tier-bronze)';
		return 'var(--muted-foreground)';
	}

	function formatLongDuration(sec: number): string {
		if (!sec || sec <= 0) return '—';
		const h = Math.floor(sec / 3600);
		const m = Math.round((sec % 3600) / 60);
		if (h > 0) return `${h}h ${m}m`;
		return `${Math.max(1, m)}m`;
	}
</script>

<section aria-labelledby="roi-heading" class="space-y-3">
	<div class="flex flex-wrap items-center justify-between gap-2.5">
		<div class="flex flex-wrap items-center gap-2.5">
			<h2 id="roi-heading" class="text-base font-semibold text-foreground">
				ROI, Models &amp; Value
			</h2>
			<div
				class="flex flex-wrap items-center gap-0.5 rounded-full border border-border bg-surface p-0.5"
				role="tablist"
				aria-label="ROI and Models view"
			>
				<button
					type="button"
					role="tab"
					aria-selected={subView === 'roi_models'}
					onclick={() => (subView = 'roi_models')}
					class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
						subView === 'roi_models'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					ROI &amp; Models
				</button>
				{#if insights}
					<button
						type="button"
						role="tab"
						aria-selected={subView === 'insights'}
						onclick={() => (subView = 'insights')}
						class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
							subView === 'insights'
								? 'bg-primary text-primary-foreground'
								: 'text-muted-foreground hover:text-foreground'
						}`}
					>
						Achievements
					</button>
				{/if}
				{#if accountHistory.length > 0}
					<button
						type="button"
						role="tab"
						aria-selected={subView === 'history'}
						onclick={() => (subView = 'history')}
						class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
							subView === 'history'
								? 'bg-primary text-primary-foreground'
								: 'text-muted-foreground hover:text-foreground'
						}`}
					>
						Account History
					</button>
				{/if}
				<button
					type="button"
					role="tab"
					aria-selected={subView === 'all'}
					onclick={() => (subView = 'all')}
					class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
						subView === 'all'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					All
				</button>
			</div>
		</div>
		<div class="flex flex-wrap items-center gap-2">
			<Button variant="outline" size="sm" onclick={onManageBilling}>
				<CreditCard class="h-3.5 w-3.5" aria-hidden="true" />
				Plans &amp; Billing
			</Button>
			<div
				class="flex items-center gap-0.5 rounded-full border border-border bg-surface p-0.5"
				role="group"
				aria-label="Effective cost calculation mode"
			>
				<button
					type="button"
					aria-pressed={costMode === 'adjusted'}
					onclick={() => (costMode = 'adjusted')}
					class={`min-h-6 cursor-pointer rounded-full px-2.5 text-[11px] font-medium transition-colors ${
						costMode === 'adjusted'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					Quota-Adj $/1M
				</button>
				<button
					type="button"
					aria-pressed={costMode === 'raw'}
					onclick={() => (costMode = 'raw')}
					class={`min-h-6 cursor-pointer rounded-full px-2.5 text-[11px] font-medium transition-colors ${
						costMode === 'raw'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					Raw $/1M
				</button>
			</div>
		</div>
	</div>

	{#if subView === 'roi_models' || subView === 'all'}
	<div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
		<Card class="p-4">
			<div class="text-xs text-muted-foreground">Active Monthly Run-Rate</div>
			<div class="mt-1 text-2xl font-semibold tabular-nums text-foreground">
				{formatUSD(totalMonthlyPlanUSD)}
				<span class="text-xs font-normal text-muted-foreground">/mo</span>
			</div>
			<div class="mt-0.5 text-[11px] tabular-nums text-muted-foreground">
				Forecast: {formatUSD(billingSummary?.projected_annual_usd ?? totalMonthlyPlanUSD * 12)}/yr
			</div>
		</Card>

		<Card class="p-4">
			<div class="flex items-center justify-between gap-2">
				<span class="text-xs text-muted-foreground">Total Spent (All Paid Months)</span>
				<button
					type="button"
					onclick={onManageBilling}
					class="cursor-pointer text-[11px] font-medium text-accent hover:underline"
				>
					Edit
				</button>
			</div>
			<div class="mt-1 text-2xl font-semibold tabular-nums text-accent">
				{formatUSD(totalSpentUSD)}
			</div>
			<div class="mt-0.5 text-[11px] tabular-nums text-muted-foreground">
				{billingSummary?.total_months_paid ?? 0} provider-month(s) logged
			</div>
		</Card>

		<Card class="p-4">
			<div class="text-xs text-muted-foreground">API-Equiv Value ({rangeLabel})</div>
			<div class="mt-1 text-2xl font-semibold tabular-nums text-success-fg">
				{formatUSD(totalAPIEquivUSD)}
			</div>
			<div class="mt-0.5 text-[11px] tabular-nums text-muted-foreground">
				{totalSpentUSD > 0 ? `${(totalAPIEquivUSD / totalSpentUSD).toFixed(1)}× vs total spent` : '—'}
			</div>
		</Card>

		{#if topModels.length > 0}
			<Card class="p-4">
				<div class="text-xs text-muted-foreground">Top Model · {topModels[0].provider}</div>
				<div class="mt-1 truncate text-base font-semibold text-foreground">
					{topModels[0].model} ({topModels[0].effort})
				</div>
				<div class="mt-0.5 text-xs tabular-nums text-muted-foreground">
					{formatUSD(topModels[0].api_equiv_usd)} · {formatTokens(topModels[0].total_tokens)} tok ·
					{formatHours(topModels[0].active_hours)}
				</div>
			</Card>
		{/if}
	</div>

	{#if roi.length > 0}
		<div class="space-y-2">
			<div class="grid gap-4 md:grid-cols-3">
				{#each roi as r (r.provider)}
					<Card class="space-y-2 p-4">
						<div class="flex items-center justify-between gap-2">
							<h3 class="text-sm font-semibold capitalize text-foreground">{r.provider}</h3>
							<Badge variant={r.savings_pct >= 0 ? 'success' : 'warning'}>
								{r.savings_pct >= 0
									? `${r.savings_pct.toFixed(0)}% saved${r.roi_multiplier > 0 ? ` · ${r.roi_multiplier.toFixed(1)}×` : ''}`
									: `${Math.abs(r.savings_pct).toFixed(0)}% underused`}
							</Badge>
						</div>
						<div class="flex justify-between text-xs tabular-nums text-muted-foreground">
							<span>
								Paid ({rangeLabel}): <strong class="text-foreground">{formatUSD(r.period_plan_cost_usd)}</strong>
							</span>
							<span>API value: <strong class="text-success-fg">{formatUSD(r.tracked_api_equiv_usd)}</strong></span>
						</div>
						<div class="flex justify-between text-xs tabular-nums text-muted-foreground">
							<span>
								Total spent: <strong class="text-foreground">{formatUSD(billingFor(r.provider)?.total_spent_usd ?? r.monthly_price_usd)}</strong>
								({billingFor(r.provider)?.total_months_paid ?? 1}m)
							</span>
							<span class={r.plan_cost_source === 'billing_history' ? 'text-success-fg' : 'text-warning-fg'}>
								{r.plan_cost_source === 'billing_history' ? 'billing history' : 'est. rate'}
							</span>
						</div>
						<div class="flex justify-between text-xs tabular-nums text-muted-foreground">
							<span>
								Tracked share: <strong class="text-foreground">{formatPct(r.tracked_quota_share * 100)}</strong>
								{#if r.external_weekly_pct > 0}
									({formatPct(r.external_weekly_pct)} ext)
								{/if}
							</span>
							{#if (r.cache_saved_usd ?? 0) > 0}
								<span>Cache saved: <strong class="text-accent">{formatUSD(r.cache_saved_usd ?? 0)}</strong></span>
							{/if}
						</div>
					</Card>
				{/each}
			</div>
			<p class="text-[11px] text-muted-foreground">
				<strong>Saved %</strong> = <code>(API Value − Quota-Adjusted Plan Paid) ÷ API Value</code>.
				Uses your logged billing history when available (prorated for bounded ranges, exact cumulative total on <strong>All</strong>),
				or falls back to configured monthly price.
			</p>
		</div>
	{/if}
	{/if}

	{#if insights && (subView === 'insights' || subView === 'all')}
		<div class="space-y-3 pt-2">
			<div class="flex flex-wrap items-center justify-between gap-2">
				<div>
					<h3 class="flex items-center gap-1.5 text-sm font-semibold text-foreground">
						<Trophy class="h-4 w-4 text-accent" aria-hidden="true" />
						Account-Wide Historic Insights &amp; Achievements
					</h3>
					<p class="text-xs text-muted-foreground">
						All-time highlights deduped across official account totals and local sessions.
					</p>
				</div>
				<Badge variant="info">
					{insights.achievements.filter((a) => a.unlocked).length} / {insights.achievements.length} unlocked
				</Badge>
			</div>

			<div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-6">
				<Card class="p-3.5 text-xs tabular-nums">
					<div class="flex items-center gap-1 text-muted-foreground">
						<Sparkles class="h-3.5 w-3.5" aria-hidden="true" /> Lifetime
					</div>
					<div class="mt-1 text-lg font-semibold text-foreground">{formatTokens(insights.lifetime_tokens)}</div>
					<div class="text-[11px] text-muted-foreground">{insights.total_sessions} sessions</div>
				</Card>
				<Card class="p-3.5 text-xs tabular-nums">
					<div class="flex items-center gap-1 text-muted-foreground">
						<TrendingUp class="h-3.5 w-3.5" aria-hidden="true" /> Net Saved
					</div>
					<div class="mt-1 text-lg font-semibold text-success-fg">{formatUSD(Math.max(0, insights.net_saved_usd))}</div>
					<div class="text-[11px] text-muted-foreground">{insights.overall_roi_mult.toFixed(1)}× all-time ROI</div>
				</Card>
				<Card class="p-3.5 text-xs tabular-nums">
					<div class="flex items-center gap-1 text-muted-foreground">
						<Zap class="h-3.5 w-3.5" aria-hidden="true" /> Cache Saved
					</div>
					<div class="mt-1 text-lg font-semibold text-accent">{formatUSD(insights.cache_saved_usd)}</div>
					<div class="text-[11px] text-muted-foreground">{(insights.cache_hit_ratio * 100).toFixed(0)}% hit ratio</div>
				</Card>
				<Card class="p-3.5 text-xs tabular-nums">
					<div class="flex items-center gap-1 text-muted-foreground">
						<Flame class="h-3.5 w-3.5" aria-hidden="true" /> Best Streak
					</div>
					<div class="mt-1 text-lg font-semibold text-foreground">{insights.longest_streak_days}d</div>
					<div class="text-[11px] text-muted-foreground">Now {insights.current_streak_days}d · {insights.total_active_days}d active</div>
				</Card>
				<Card class="p-3.5 text-xs tabular-nums">
					<div class="text-muted-foreground">Peak Day</div>
					<div class="mt-1 text-lg font-semibold text-foreground">{formatTokens(insights.peak_day_tokens)}</div>
					<div class="text-[11px] text-muted-foreground">{insights.peak_day_date || '—'}</div>
				</Card>
				<Card class="p-3.5 text-xs tabular-nums">
					<div class="text-muted-foreground">7d Momentum</div>
					<div class={`mt-1 text-lg font-semibold ${insights.momentum_7d_pct >= 0 ? 'text-success-fg' : 'text-warning-fg'}`}>
						{insights.momentum_7d_pct >= 0 ? '+' : ''}{insights.momentum_7d_pct.toFixed(0)}%
					</div>
					<div class="text-[11px] text-muted-foreground">Longest turn: {formatLongDuration(insights.longest_turn_sec)}</div>
				</Card>
			</div>

			<div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
				{#each insights.achievements as badge (badge.id)}
					<Card class={`flex flex-col justify-between gap-2.5 p-3.5 ${badge.unlocked ? '' : 'opacity-75'}`}>
						<div class="flex items-start justify-between gap-2">
							<div>
								<div class="flex items-center gap-1.5 text-sm font-semibold text-foreground">
									<Award
										class="h-4 w-4 shrink-0"
										style={`color: ${tierColor(badge.tier)};`}
										aria-hidden="true"
									/>
									{badge.title}
								</div>
								<div class="mt-0.5 text-[11px] text-muted-foreground">{badge.subtitle}</div>
							</div>
							<span
								class="rounded-full border px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide"
								style={`color: ${tierColor(badge.tier)}; border-color: color-mix(in srgb, ${tierColor(badge.tier)} 45%, transparent);`}
							>
								{badge.tier}
							</span>
						</div>
						<div class="space-y-1">
							<div class="flex items-center justify-between text-[11px] tabular-nums">
								<span class="font-medium text-foreground">{badge.metric_value}</span>
								<span class="text-muted-foreground">{Math.round(badge.progress_pct)}%</span>
							</div>
							<div class="h-1.5 w-full overflow-hidden rounded-full" style="background-color: var(--track-bg);">
								<div
									class="h-full rounded-full transition-[width] duration-300"
									style={`width: ${badge.progress_pct}%; background-color: ${tierColor(badge.tier)};`}
								></div>
							</div>
						</div>
					</Card>
				{/each}
			</div>
		</div>
	{/if}

	{#if accountHistory.length > 0 && (subView === 'history' || subView === 'all')}
		<div class="space-y-3 pt-2">
			<div class="flex flex-wrap items-center justify-between gap-2">
				<div>
					<h3 class="text-sm font-semibold text-foreground">Account-Wide Historic Coverage</h3>
					<p class="text-xs text-muted-foreground">
						Official RPC account totals combined with local session history across every active provider — zero double-counting.
					</p>
				</div>
				<Badge variant="outline">{accountHistory.length} cards</Badge>
			</div>
			<div class="grid gap-4 md:grid-cols-2">
				{#each accountHistory as ah (ah.provider)}
					<Card
						class={`flex flex-col justify-between gap-3 p-4 ${
							ah.coverage_source === 'combined' ? 'border-ring/50 bg-card' : ''
						}`}
					>
						<div class="space-y-3">
							<div class="flex flex-wrap items-center justify-between gap-2">
								<div class="flex flex-wrap items-center gap-2">
									<h4 class="text-sm font-semibold text-foreground">{ah.display_name}</h4>
									<Badge
										variant={ah.coverage_source === 'combined'
											? 'success'
											: ah.coverage_source === 'official_rpc'
												? 'info'
												: 'outline'}
									>
										{ah.coverage_source === 'combined'
											? 'All Providers'
											: ah.coverage_source === 'official_rpc'
												? 'Official RPC'
												: 'Local History'}
									</Badge>
								</div>
								<Badge variant="outline">{ah.earliest_date || '—'} → {ah.latest_date || '—'}</Badge>
							</div>
							<div class="grid gap-2.5 text-xs tabular-nums sm:grid-cols-2 lg:grid-cols-4">
								<div class="rounded-xl border border-border bg-surface p-2.5">
									<div class="text-muted-foreground">Lifetime</div>
									<div class="mt-0.5 text-base font-semibold text-foreground">
										{formatTokens(ah.lifetime_tokens)}
									</div>
								</div>
								<div class="rounded-xl border border-border bg-surface p-2.5">
									<div class="text-muted-foreground">Peak day</div>
									<div class="mt-0.5 text-base font-semibold text-accent">
										{formatTokens(ah.peak_daily_tokens)}
									</div>
									{#if ah.peak_date}
										<div class="text-[10px] text-muted-foreground">{ah.peak_date}</div>
									{/if}
								</div>
								<div class="rounded-xl border border-border bg-surface p-2.5">
									<div class="text-muted-foreground">Streak / Active</div>
									<div class="mt-0.5 text-base font-semibold text-foreground">
										{ah.current_streak_days}d
									</div>
									<div class="text-[10px] text-muted-foreground">
										best {ah.longest_streak_days}d · {ah.active_days}d
									</div>
								</div>
								<div class="rounded-xl border border-border bg-surface p-2.5">
									<div class="text-muted-foreground">Avg/d · Sessions</div>
									<div class="mt-0.5 text-base font-semibold text-foreground">
										{formatTokens(ah.avg_daily_tokens ?? 0)}
									</div>
									<div class="text-[10px] text-muted-foreground">
										{ah.sessions_count ?? 0} sess · {((ah.cache_hit_ratio ?? 0) * 100).toFixed(0)}% cache
									</div>
								</div>
							</div>
						</div>
						<div class="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-2.5 text-xs tabular-nums text-muted-foreground">
							<div class="flex flex-wrap items-center gap-1.5">
								<span>
									Period ({rangeLabel}):
									<strong class="text-foreground">{formatTokens(ah.period_local_tokens)}</strong> local
									{#if ah.coverage_source !== 'local_history'}
										vs <strong class="text-foreground">{formatTokens(ah.period_account_tokens)}</strong> account
									{/if}
								</span>
								{#if ah.period_untracked_tokens > 0}
									<Badge variant="warning">
										{formatTokens(ah.period_untracked_tokens)} other devices / web
									</Badge>
								{/if}
							</div>
							{#if (ah.clients ?? []).length > 0}
								<div class="flex flex-wrap gap-1">
									{#each ah.clients ?? [] as cl (cl)}
										<span class="rounded-md border border-border bg-surface px-1.5 py-0.5 text-[10px] text-muted-foreground">
											{cl}
										</span>
									{/each}
								</div>
							{/if}
						</div>
					</Card>
				{/each}
			</div>
		</div>
	{/if}
</section>

{#if subView === 'roi_models' || subView === 'all'}
<section aria-labelledby="models-table-heading" class="space-y-3">
	<div class="flex flex-wrap items-end justify-between gap-3">
		<div>
			<h2 id="models-table-heading" class="text-lg font-semibold text-foreground">
				Model, Effort &amp; 1-Hour Work Breakdown
			</h2>
			<p class="text-xs text-muted-foreground">
				Showing {visibleRows.length} of {filteredSorted.length} matching model/effort rows.
			</p>
		</div>

		<div class="flex flex-wrap items-center gap-2">
			<div class="relative">
				<Label for="table-search" class="sr-only">Search models or clients</Label>
				<Search
					class="pointer-events-none absolute top-2.5 left-2.5 h-3.5 w-3.5 text-muted-foreground"
					aria-hidden="true"
				/>
				<Input
					id="table-search"
					placeholder="Search model or client..."
					bind:value={searchQuery}
					class="min-h-8 w-44 pl-8 text-xs sm:w-52"
				/>
			</div>

			<div>
				<Label for="provider-filter" class="sr-only">Filter by provider</Label>
				<Select
					id="provider-filter"
					name="provider-filter"
					bind:value={providerFilter}
					onchange={() => syncFilters()}
					class="min-h-8 w-36 bg-card text-xs capitalize"
				>
					<option value="all">All providers</option>
					{#each providerOptions as p (p)}
						<option value={p}>{p}</option>
					{/each}
				</Select>
			</div>

			<div>
				<Label for="table-model-filter" class="sr-only">Filter by model</Label>
				<Select
					id="table-model-filter"
					name="table-model-filter"
					bind:value={tableModelFilter}
					onchange={() => syncFilters()}
					class="min-h-8 w-44 max-w-52 bg-card text-xs"
				>
					<option value="all">All models</option>
					{#each modelOptions as opt (opt.key)}
						<option value={opt.key}>
							{providerFilter === 'all' ? `${opt.provider} · ${opt.model}` : opt.model}
						</option>
					{/each}
				</Select>
			</div>

			<div>
				<Label for="table-effort-filter" class="sr-only">Filter by effort</Label>
				<Select
					id="table-effort-filter"
					name="table-effort-filter"
					bind:value={tableEffortFilter}
					class="min-h-8 w-32 bg-card text-xs"
				>
					<option value="all">All efforts</option>
					{#each effortOptions as eff (eff)}
						<option value={eff}>{eff}</option>
					{/each}
				</Select>
			</div>

			<div>
				<Label for="table-sort-key" class="sr-only">Sort breakdown by</Label>
				<Select
					id="table-sort-key"
					name="table-sort-key"
					bind:value={sortKey}
					class="min-h-8 w-40 bg-card text-xs"
				>
					<option value="api_equiv_usd">Sort: API Value</option>
					<option value="total_tokens">Sort: Tokens</option>
					<option value="tokens_per_hour">Sort: Tok/hr</option>
					<option value="pct_5h_per_hour">Sort: % 5h/hr</option>
					<option value="real_usd_per_hour">Sort: Real $/hr</option>
					<option value="active_hours">Sort: Active Hrs</option>
					<option value="model">Sort: Model Name</option>
				</Select>
			</div>

			<Button
				variant="outline"
				size="sm"
				aria-label={`Sort direction: ${sortDir === 'desc' ? 'descending' : 'ascending'}`}
				onclick={() => (sortDir = sortDir === 'desc' ? 'asc' : 'desc')}
			>
				{#if sortDir === 'desc'}
					<ArrowDown class="h-3.5 w-3.5" aria-hidden="true" />
				{:else}
					<ArrowUp class="h-3.5 w-3.5" aria-hidden="true" />
				{/if}
			</Button>
		</div>
	</div>

	<Card class="overflow-hidden">
		<div class="overflow-x-auto">
			<table class="w-full text-left text-xs">
				<caption class="sr-only">
					Token usage, API list cost, real effective cost per 1M tokens, and 1-hour active coding rates by model and effort.
				</caption>
				<thead class="border-b border-border bg-surface text-muted-foreground">
					<tr>
						<th scope="col" class="px-4 py-3 font-medium">
							<button type="button" class="inline-flex cursor-pointer items-center gap-1 hover:text-foreground" onclick={() => toggleSort('model')}>
								Model / Effort
								{#if sortKey === 'model'}
									<span>{sortDir === 'asc' ? '↑' : '↓'}</span>
								{/if}
							</button>
						</th>
						<th scope="col" class="px-3 py-3 font-medium">Provider</th>
						<th scope="col" class="px-3 py-3 font-medium">Clients</th>
						<th scope="col" class="px-3 py-3 text-right font-medium">
							<button type="button" class="inline-flex cursor-pointer items-center gap-1 hover:text-foreground" onclick={() => toggleSort('total_tokens')}>
								Tokens
								{#if sortKey === 'total_tokens'}<span>{sortDir === 'asc' ? '↑' : '↓'}</span>{/if}
							</button>
						</th>
						<th scope="col" class="px-3 py-3 text-right font-medium">
							<button type="button" class="inline-flex cursor-pointer items-center gap-1 hover:text-foreground" onclick={() => toggleSort('api_equiv_usd')}>
								API Value
								{#if sortKey === 'api_equiv_usd'}<span>{sortDir === 'asc' ? '↑' : '↓'}</span>{/if}
							</button>
						</th>
						<th scope="col" class="px-3 py-3 text-right font-medium">List In / Out</th>
						<th scope="col" class="px-3 py-3 text-right font-medium">
							Real In / Out ({costMode === 'adjusted' ? 'Adj' : 'Raw'})
						</th>
						<th scope="col" class="px-3 py-3 text-right font-medium">
							<button type="button" class="inline-flex cursor-pointer items-center gap-1 hover:text-foreground" onclick={() => toggleSort('tokens_per_hour')}>
								1h Rate
								{#if sortKey === 'tokens_per_hour'}<span>{sortDir === 'asc' ? '↑' : '↓'}</span>{/if}
							</button>
						</th>
						<th scope="col" class="px-4 py-3 text-right font-medium">
							<button type="button" class="inline-flex cursor-pointer items-center gap-1 hover:text-foreground" onclick={() => toggleSort('active_hours')}>
								Active Hrs
								{#if sortKey === 'active_hours'}<span>{sortDir === 'asc' ? '↑' : '↓'}</span>{/if}
							</button>
						</th>
					</tr>
				</thead>
				<tbody class="divide-y divide-border">
					{#each visibleRows as m (`${m.provider}:${m.model}:${m.effort}`)}
						<tr class="hover-row transition-colors">
							<td class="px-4 py-3 font-medium text-foreground">
								{m.model}
								<Badge variant="outline" class="ml-1.5">{m.effort}</Badge>
							</td>
							<td class="px-3 py-3 capitalize text-muted-foreground">{m.provider}</td>
							<td class="px-3 py-3 text-muted-foreground">{(m.clients ?? []).join(', ') || '—'}</td>
							<td class="px-3 py-3 text-right tabular-nums text-foreground">
								{formatTokens(m.total_tokens)}
							</td>
							<td class="px-3 py-3 text-right tabular-nums text-success-fg">
								{formatUSD(m.api_equiv_usd)}
							</td>
							<td class="px-3 py-3 text-right tabular-nums text-muted-foreground">
								{formatUSD(m.list_price_in_per_1m)} / {formatUSD(m.list_price_out_per_1m)}
							</td>
							<td class="px-3 py-3 text-right tabular-nums font-medium text-accent">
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
							<td class="px-4 py-3 text-right tabular-nums text-muted-foreground">
								{formatHours(m.active_hours)}
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="9" class="px-4 py-6 text-center text-muted-foreground">
								No models match the active filters.
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>

		{#if hiddenCount > 0}
			<div class="flex justify-center border-t border-border bg-surface p-2.5">
				<Button variant="ghost" size="sm" onclick={() => (showAllModels = !showAllModels)}>
					{#if showAllModels}
						<ChevronUp class="h-3.5 w-3.5" aria-hidden="true" />
						Show top 5
					{:else}
						<ChevronDown class="h-3.5 w-3.5" aria-hidden="true" />
						Show {hiddenCount} more ({filteredSorted.length} total)
					{/if}
				</Button>
			</div>
		{/if}
	</Card>
</section>
{/if}
