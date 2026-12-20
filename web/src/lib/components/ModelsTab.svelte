<script lang="ts">
	import { ArrowDown, ArrowUp, ChevronDown, ChevronUp, CreditCard, Search } from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import Input from '$lib/components/ui/input/Input.svelte';
	import Label from '$lib/components/ui/label/Label.svelte';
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
		BillingSummary,
		ModelRow,
		ModelSortKey,
		ProviderROISummary,
		RangeID,
		SortDir
	} from '$lib/types';

	interface Props {
		rangeDays: RangeID;
		models: ModelRow[];
		roi: ProviderROISummary[];
		accountHistory: AccountHistoryView[];
		billingSummary?: BillingSummary;
		onManageBilling: () => void;
	}

	let { rangeDays, models, roi, accountHistory, billingSummary, onManageBilling }: Props = $props();

	let costMode = $state<'adjusted' | 'raw'>('adjusted');
	let providerFilter = $state<string>('all');
	let tableModelFilter = $state<string>('all');
	let tableEffortFilter = $state<string>('all');
	let searchQuery = $state<string>('');
	let sortKey = $state<ModelSortKey>('api_equiv_usd');
	let sortDir = $state<SortDir>('desc');
	let showAllModels = $state<boolean>(false);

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
</script>

<section aria-labelledby="roi-heading" class="space-y-4">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<div>
			<h2 id="roi-heading" class="text-lg font-semibold text-foreground">
				Subscription ROI, Total Spent &amp; Real Cost
			</h2>
			<p class="text-sm text-muted-foreground">
				Track every paid month across providers alongside API-equivalent value and real $/1M rates.
			</p>
		</div>
		<div class="flex flex-wrap items-center gap-2">
			<Button variant="outline" size="sm" onclick={onManageBilling}>
				<CreditCard class="h-3.5 w-3.5" aria-hidden="true" />
				Manage Plans &amp; History
			</Button>
			<div
				class="flex items-center gap-1 rounded-md border border-border bg-card p-1"
				role="group"
				aria-label="Effective cost calculation mode"
			>
				<button
					type="button"
					aria-pressed={costMode === 'adjusted'}
					onclick={() => (costMode = 'adjusted')}
					class={`min-h-8 cursor-pointer rounded px-3 text-xs font-medium transition-colors ${
						costMode === 'adjusted'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					Quota-Adjusted $/1M
				</button>
				<button
					type="button"
					aria-pressed={costMode === 'raw'}
					onclick={() => (costMode = 'raw')}
					class={`min-h-8 cursor-pointer rounded px-3 text-xs font-medium transition-colors ${
						costMode === 'raw'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					Raw Tracked $/1M
				</button>
			</div>
		</div>
	</div>

	<div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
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
		<div class="grid gap-4 md:grid-cols-3">
			{#each roi as r (r.provider)}
				<Card class="space-y-1.5 p-4">
					<div class="flex items-center justify-between">
						<h3 class="text-sm font-semibold capitalize text-foreground">{r.provider}</h3>
						<Badge variant={r.savings_pct >= 0 ? 'success' : 'warning'}>
							{r.savings_pct >= 0
								? `${r.savings_pct.toFixed(0)}% saved`
								: `${Math.abs(r.savings_pct).toFixed(0)}% underused`}
						</Badge>
					</div>
					<div class="flex justify-between text-xs tabular-nums text-muted-foreground">
						<span>Plan ({rangeLabel}): {formatUSD(r.period_plan_cost_usd)}</span>
						<span>API value: {formatUSD(r.tracked_api_equiv_usd)}</span>
					</div>
					<div class="flex justify-between text-xs tabular-nums text-muted-foreground">
						<span>
							Total spent: <strong class="text-foreground">{formatUSD(billingFor(r.provider)?.total_spent_usd ?? r.monthly_price_usd)}</strong>
							({billingFor(r.provider)?.total_months_paid ?? 1}m)
						</span>
						{#if billingFor(r.provider) && !billingFor(r.provider)?.has_manual_history}
							<span class="text-warning-fg">default 1m</span>
						{/if}
					</div>
					<div class="text-xs tabular-nums text-muted-foreground">
						Tracked share: <strong class="text-foreground">{formatPct(r.tracked_quota_share * 100)}</strong>
						{#if r.external_weekly_pct > 0}
							({formatPct(r.external_weekly_pct)} external)
						{/if}
					</div>
				</Card>
			{/each}
		</div>
	{/if}

	{#if accountHistory.length > 0}
		<div class="space-y-3 pt-2">
			<h3 class="text-sm font-semibold text-foreground">Account-Wide Historic Coverage</h3>
			<p class="text-xs text-muted-foreground">
				Official account-wide daily totals stored separately so local per-model/effort counts are never double-counted.
			</p>
			<div class="grid gap-4 md:grid-cols-2">
				{#each accountHistory as ah (ah.provider)}
					<Card class="space-y-3 p-4">
						<div class="flex flex-wrap items-center justify-between gap-2">
							<h4 class="text-sm font-semibold text-foreground">{ah.display_name}</h4>
							<Badge variant="info">{ah.earliest_date || '—'} → {ah.latest_date || '—'}</Badge>
						</div>
						<div class="grid gap-3 text-xs tabular-nums sm:grid-cols-3">
							<div class="rounded-md border border-border bg-surface p-2.5">
								<div class="text-muted-foreground">Lifetime tokens</div>
								<div class="mt-0.5 text-base font-semibold text-foreground">
									{formatTokens(ah.lifetime_tokens)}
								</div>
							</div>
							<div class="rounded-md border border-border bg-surface p-2.5">
								<div class="text-muted-foreground">Peak day</div>
								<div class="mt-0.5 text-base font-semibold text-accent">
									{formatTokens(ah.peak_daily_tokens)}
								</div>
							</div>
							<div class="rounded-md border border-border bg-surface p-2.5">
								<div class="text-muted-foreground">Streak / Active</div>
								<div class="mt-0.5 text-base font-semibold text-foreground">
									{ah.current_streak_days}d
									<span class="text-xs font-normal text-muted-foreground">
										(best {ah.longest_streak_days}d · {ah.active_days}d)
									</span>
								</div>
							</div>
						</div>
						<div class="flex flex-wrap items-center justify-between gap-2 text-xs tabular-nums text-muted-foreground">
							<span>
								Period ({rangeLabel}):
								<strong class="text-foreground">{formatTokens(ah.period_local_tokens)}</strong> local vs
								<strong class="text-foreground">{formatTokens(ah.period_account_tokens)}</strong> account-wide
							</span>
							{#if ah.period_untracked_tokens > 0}
								<Badge variant="warning">
									{formatTokens(ah.period_untracked_tokens)} other devices / web
								</Badge>
							{/if}
						</div>
					</Card>
				{/each}
			</div>
		</div>
	{/if}
</section>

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
				<select
					id="provider-filter"
					bind:value={providerFilter}
					onchange={() => syncFilters()}
					class="min-h-8 rounded-md border border-border bg-card px-2.5 text-xs capitalize text-foreground"
				>
					<option value="all">All providers</option>
					{#each providerOptions as p (p)}
						<option value={p}>{p}</option>
					{/each}
				</select>
			</div>

			<div>
				<Label for="table-model-filter" class="sr-only">Filter by model</Label>
				<select
					id="table-model-filter"
					bind:value={tableModelFilter}
					onchange={() => syncFilters()}
					class="min-h-8 max-w-48 rounded-md border border-border bg-card px-2.5 text-xs text-foreground"
				>
					<option value="all">All models</option>
					{#each modelOptions as opt (opt.key)}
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
					class="min-h-8 rounded-md border border-border bg-card px-2.5 text-xs text-foreground"
				>
					<option value="all">All efforts</option>
					{#each effortOptions as eff (eff)}
						<option value={eff}>{eff}</option>
					{/each}
				</select>
			</div>

			<div>
				<Label for="table-sort-key" class="sr-only">Sort breakdown by</Label>
				<select
					id="table-sort-key"
					bind:value={sortKey}
					class="min-h-8 rounded-md border border-border bg-card px-2.5 text-xs text-foreground"
				>
					<option value="api_equiv_usd">Sort: API Value</option>
					<option value="total_tokens">Sort: Tokens</option>
					<option value="tokens_per_hour">Sort: Tok/hr</option>
					<option value="pct_5h_per_hour">Sort: % 5h/hr</option>
					<option value="real_usd_per_hour">Sort: Real $/hr</option>
					<option value="active_hours">Sort: Active Hrs</option>
					<option value="model">Sort: Model Name</option>
				</select>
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
