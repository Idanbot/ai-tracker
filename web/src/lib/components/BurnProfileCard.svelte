<script lang="ts">
	import { Activity, RefreshCw, Sparkles } from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import Select from '$lib/components/ui/select/Select.svelte';
	import { formatHours, formatTimeAgo } from '$lib/format';
	import type {
		BurnProfile7x24,
		ProbabilisticAnalyticsResponse,
		ProbabilisticForecast
	} from '$lib/types';

	interface Props {
		probabilistic: ProbabilisticAnalyticsResponse | null;
		refreshing: boolean;
		nowMs: number;
		onRefresh?: () => void;
		onSelectBucket?: (provider: string, bucket: string, window: '5h' | 'weekly' | 'monthly') => void;
	}

	let { probabilistic, refreshing, nowMs, onRefresh, onSelectBucket }: Props = $props();

	let selectedProfileKey = $state<string>('all');
	let riskWindow = $state<'weekly' | 'monthly' | '5h'>('weekly');

	const analyticsData = $derived(probabilistic?.data ?? null);
	const profileKeys = $derived.by(() => {
		const map = analyticsData?.burn_profiles ?? {};
		const keys = Object.keys(map);
		return keys.sort((a, b) => (a === 'all' ? -1 : b === 'all' ? 1 : a.localeCompare(b)));
	});

	$effect(() => {
		if (profileKeys.length > 0 && !profileKeys.includes(selectedProfileKey)) {
			selectedProfileKey = profileKeys[0];
		}
	});

	const activeProfile = $derived<BurnProfile7x24 | null>(
		analyticsData?.burn_profiles?.[selectedProfileKey] ?? null
	);

	const maxIntensity = $derived.by(() => {
		if (!activeProfile) return 1;
		let m = 0;
		for (const row of activeProfile.intensity_matrix) {
			for (const v of row) {
				if (v > m) m = v;
			}
		}
		return Math.max(m, 0.01);
	});

	function heatLevel(val: number): number {
		if (val <= 0.12) return 0;
		const r = val / maxIntensity;
		if (r >= 0.72) return 4;
		if (r >= 0.45) return 3;
		if (r >= 0.22) return 2;
		return 1;
	}

	const hasMonthlyRisk = $derived(
		(analyticsData?.forecasts ?? []).some((f) => f.window === 'monthly')
	);

	const filteredForecasts = $derived.by<ProbabilisticForecast[]>(() => {
		const all = analyticsData?.forecasts ?? [];
		return all
			.filter((f) => f.window === riskWindow)
			.sort((a, b) => b.hit_100_probability - a.hit_100_probability);
	});

	function riskBadge(fc: ProbabilisticForecast): {
		label: string;
		variant: 'danger' | 'warning' | 'success' | 'info' | 'outline';
	} {
		switch (fc.risk_level) {
			case 'limit_hit':
				return { label: 'Capped', variant: 'danger' };
			case 'high_risk':
				return { label: `${Math.round(fc.hit_100_probability)}% cap risk`, variant: 'danger' };
			case 'moderate_risk':
				return { label: `${Math.round(fc.hit_100_probability)}% cap risk`, variant: 'warning' };
			case 'underuse_likely':
				return { label: 'Underuse likely', variant: 'info' };
			case 'idle':
				return { label: 'Idle', variant: 'outline' };
			default:
				return { label: 'Healthy pace', variant: 'success' };
		}
	}

	function barColor(prob: number): string {
		if (prob >= 65) return 'var(--destructive)';
		if (prob >= 30) return 'var(--chart-reasoning)';
		return 'var(--chart-antigravity)';
	}

	function formatHourRange(hours: number[]): string {
		if (!hours.length) return '—';
		return hours
			.slice(0, 4)
			.map((h) => `${String(h).padStart(2, '0')}:00`)
			.join(', ');
	}
</script>

<Card class="p-4 lg:col-span-12">
	<div class="mb-4 flex flex-wrap items-start justify-between gap-3">
		<div>
			<div class="flex flex-wrap items-center gap-2">
				<h3 class="flex items-center gap-1.5 text-sm font-semibold text-foreground">
					<Sparkles class="h-4 w-4 text-accent" aria-hidden="true" />
					Empirical 7×24 Burn Profile &amp; Monte Carlo Cap Risk
				</h3>
				{#if analyticsData}
					<Badge variant="info">{analyticsData.engine}</Badge>
					<Badge variant="outline">{analyticsData.simulations.toLocaleString()} runs</Badge>
				{/if}
			</div>
			<p class="mt-0.5 text-[11px] text-muted-foreground">
				{#if analyticsData}
					Learned from <strong class="text-foreground tabular-nums">{analyticsData.events_analyzed.toLocaleString()}</strong> events &amp;
					<strong class="text-foreground tabular-nums">{analyticsData.snapshots_analyzed.toLocaleString()}</strong> snapshots
					({analyticsData.timezone}) · computed {formatTimeAgo(probabilistic?.computed_at ?? analyticsData.computed_at, nowMs)}
					in {analyticsData.compute_ms.toFixed(0)}ms.
				{:else}
					Powered by the read-only Polars + NumPy analytics sidecar (`uv`). Start the `analytics` container or run `uv run --project analytics ai-tracker-analytics run --db ... --write-db`.
				{/if}
			</p>
		</div>

		<div class="flex flex-wrap items-center gap-2">
			{#if profileKeys.length > 1}
				<Select
					id="burn-profile-provider"
					name="burn-profile-provider"
					aria-label="Select provider for 7x24 burn profile"
					bind:value={selectedProfileKey}
					class="h-7 min-h-0 px-2 py-0.5 text-[11px]"
				>
					{#each profileKeys as pk (pk)}
						<option value={pk}>{pk === 'all' ? 'All providers' : pk}</option>
					{/each}
				</Select>
			{/if}
			{#if onRefresh}
				<Button variant="outline" size="sm" disabled={refreshing} onclick={onRefresh}>
					<RefreshCw class={`h-3.5 w-3.5 ${refreshing ? 'spin-sync' : ''}`} aria-hidden="true" />
					{refreshing ? 'Computing…' : 'Recompute (Polars)'}
				</Button>
			{/if}
		</div>
	</div>

	{#if !analyticsData}
		<div class="rounded-xl border border-dashed border-border bg-surface p-5 text-center text-xs text-muted-foreground">
			No Polars probabilistic snapshot stored yet. Click <strong>Recompute (Polars)</strong> once the analytics sidecar is running.
		</div>
	{:else}
		<div class="grid gap-4 lg:grid-cols-12">
			<!-- Left: Empirical 7x24 Burn Heatmap -->
			<div class="space-y-3 lg:col-span-7">
				{#if activeProfile}
					<div class="flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted-foreground">
						<div class="flex flex-wrap items-center gap-2">
							<span>
								Peak hours: <strong class="text-foreground tabular-nums">{formatHourRange(activeProfile.peak_hours)}</strong>
							</span>
							<span>·</span>
							<span>
								Quiet: <strong class="text-foreground tabular-nums">{activeProfile.quiet_hours.length}h/day</strong>
							</span>
							<span>·</span>
							<span class="tabular-nums">{activeProfile.sample_days}d window</span>
						</div>
						<div class="flex items-center gap-1 text-[10px]">
							<span>Idle</span>
							{#each [0, 1, 2, 3, 4] as lv (lv)}
								<span
									class="heat-cell-ring h-2.5 w-2.5 rounded-[2px]"
									style={`background-color: var(--heat-${lv});`}
									aria-hidden="true"
								></span>
							{/each}
							<span>Peak</span>
						</div>
					</div>

					<div class="overflow-x-auto pb-1">
						<div class="min-w-[460px] space-y-1">
							<!-- Hour labels -->
							<div class="grid grid-cols-[2.4rem_repeat(24,minmax(0,1fr))_2.7rem] items-center gap-[2px] text-[9px] tabular-nums text-muted-foreground">
								<span></span>
								{#each Array.from({ length: 24 }, (_, h) => h) as hr (hr)}
									<span class="text-center">{hr % 3 === 0 ? String(hr).padStart(2, '0') : ''}</span>
								{/each}
								<span class="text-right">Share</span>
							</div>

							<!-- 7 Weekday Rows -->
							{#each activeProfile.weekdays as wdName, wdIdx (wdName)}
								<div class="grid grid-cols-[2.4rem_repeat(24,minmax(0,1fr))_2.7rem] items-center gap-[2px]">
									<span class="text-[10px] font-medium text-muted-foreground">{wdName}</span>
									{#each activeProfile.intensity_matrix[wdIdx] ?? [] as val, hrIdx (`${wdIdx}-${hrIdx}`)}
										<span
											class="heat-cell-ring aspect-square w-full rounded-[3px] transition-transform duration-100 hover:scale-125"
											style={`background-color: var(--heat-${heatLevel(val)});`}
											title={`${wdName} ${String(hrIdx).padStart(2, '0')}:00 — ${val.toFixed(2)}× avg intensity · ${Math.round((activeProfile.active_prob_matrix[wdIdx]?.[hrIdx] ?? 0) * 100)}% active chance`}
										></span>
									{/each}
									<span class="text-right text-[10px] tabular-nums text-muted-foreground">
										{(activeProfile.weekday_shares_pct[wdIdx] ?? 0).toFixed(0)}%
									</span>
								</div>
							{/each}
						</div>
					</div>
				{/if}
			</div>

			<!-- Right: Monte Carlo Cap Risk & Depletion Window Table -->
			<div class="space-y-2.5 lg:col-span-5">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<h4 class="flex items-center gap-1.5 text-xs font-semibold text-foreground">
						<Activity class="h-3.5 w-3.5 text-accent" aria-hidden="true" />
						Probabilistic Cap Risk (P10 / P50 / P90)
					</h4>
					<div class="flex items-center gap-0.5 rounded-full border border-border bg-surface p-0.5" role="group" aria-label="Probabilistic risk window">
						<button
							type="button"
							aria-pressed={riskWindow === 'weekly'}
							onclick={() => (riskWindow = 'weekly')}
							class={`cursor-pointer rounded-full px-2 py-0.5 text-[10px] font-medium transition-colors ${
								riskWindow === 'weekly' ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Weekly
						</button>
						<button
							type="button"
							aria-pressed={riskWindow === '5h'}
							onclick={() => (riskWindow = '5h')}
							class={`cursor-pointer rounded-full px-2 py-0.5 text-[10px] font-medium transition-colors ${
								riskWindow === '5h' ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:text-foreground'
							}`}
						>
							5h
						</button>
						{#if hasMonthlyRisk}
							<button
								type="button"
								aria-pressed={riskWindow === 'monthly'}
								onclick={() => (riskWindow = 'monthly')}
								class={`cursor-pointer rounded-full px-2 py-0.5 text-[10px] font-medium transition-colors ${
									riskWindow === 'monthly' ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:text-foreground'
								}`}
							>
								Monthly
							</button>
						{/if}
					</div>
				</div>

				{#if filteredForecasts.length === 0}
					<div class="rounded-xl border border-border bg-surface p-4 text-xs text-muted-foreground">
						No active {riskWindow} windows to simulate right now.
					</div>
				{:else}
					<div class="space-y-2">
						{#each filteredForecasts as fc (`${fc.provider}|${fc.bucket_group}|${fc.window}`)}
							<button
								type="button"
								onclick={() => onSelectBucket?.(fc.provider, fc.bucket_group, fc.window)}
								class="w-full cursor-pointer space-y-1.5 rounded-xl border border-border bg-surface p-3 text-left text-xs tabular-nums transition-colors hover:bg-card"
							>
								<div class="flex flex-wrap items-center justify-between gap-2">
									<span class="font-medium text-foreground">
										{fc.display_name}
										<span class="font-normal text-muted-foreground">({fc.bucket_group})</span>
									</span>
									<Badge variant={riskBadge(fc).variant}>{riskBadge(fc).label}</Badge>
								</div>

								<div class="space-y-1">
									<div class="flex items-center justify-between text-[11px] text-muted-foreground">
										<span>P(hit 100% before reset)</span>
										<strong class="text-foreground">{fc.hit_100_probability.toFixed(1)}%</strong>
									</div>
									<div class="h-1.5 w-full overflow-hidden rounded-full" style="background-color: var(--track-bg);">
										<div
											class="h-full rounded-full transition-[width] duration-300"
											style={`width: ${Math.max(fc.hit_100_probability > 0 ? 3 : 0, Math.min(100, fc.hit_100_probability))}%; background-color: ${barColor(fc.hit_100_probability)};`}
										></div>
									</div>
								</div>

								<div class="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[11px] text-muted-foreground">
									<span>
										End P10–P50–P90:
										<strong class="text-foreground">
											{fc.p10_end_pct.toFixed(0)}% / {fc.p50_end_pct.toFixed(0)}% / {fc.p90_end_pct.toFixed(0)}%
										</strong>
									</span>
									{#if fc.p90_hit_hours !== null && fc.p90_hit_hours !== undefined && fc.p90_hit_hours > 0}
										<span>· Earliest cap (P90): ~{formatHours(fc.p90_hit_hours)}</span>
									{/if}
									{#if fc.p50_hit_hours !== null && fc.p50_hit_hours !== undefined && fc.p50_hit_hours > 0}
										<span>· Median cap: ~{formatHours(fc.p50_hit_hours)}</span>
									{:else if fc.expected_unused_pct >= 5}
										<span>· E[unused] ~{fc.expected_unused_pct.toFixed(0)}%</span>
									{/if}
								</div>
							</button>
						{/each}
					</div>
				{/if}
			</div>
		</div>
	{/if}
</Card>
