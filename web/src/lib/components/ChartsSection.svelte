<script lang="ts">
	import { scaleTime } from 'd3-scale';
	import { AreaChart, BarChart, LineChart } from 'layerchart';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import { clampPercent, formatTokens, formatUSD } from '$lib/format';
	import type {
		BucketView,
		ModelRow,
		ProviderROISummary,
		RangeID,
		StaticChartsPayload,
		TimeseriesPayload
	} from '$lib/types';

	interface Props {
		data: TimeseriesPayload | null;
		staticData: StaticChartsPayload | null;
		loading: boolean;
		staticLoading: boolean;
		models: ModelRow[];
		roi: ProviderROISummary[];
		buckets: BucketView[];
		rangeDays: RangeID;
	}

	let { data, staticData, loading, staticLoading, models, roi, buckets, rangeDays }: Props = $props();

	let quotaWindow = $state<'weekly' | '5h'>('weekly');

	interface TokenDayRow {
		date: Date;
		label: string;
		input: number;
		cached: number;
		output: number;
		reasoning: number;
	}

	const dailyTokenRows = $derived.by<TokenDayRow[]>(() => {
		if (!data?.daily_tokens?.length) return [];
		const agg = new Map<string, TokenDayRow>();
		for (const pt of data.daily_tokens) {
			let row = agg.get(pt.date);
			if (!row) {
				row = {
					date: new Date(`${pt.date}T00:00:00Z`),
					label: pt.date,
					input: 0,
					cached: 0,
					output: 0,
					reasoning: 0
				};
				agg.set(pt.date, row);
			}
			row.input += pt.input;
			row.cached += pt.cached;
			row.output += pt.output;
			row.reasoning += pt.reasoning;
		}
		return Array.from(agg.values()).sort((a, b) => a.date.getTime() - b.date.getTime());
	});

	const tokenPaceStats = $derived.by(() => {
		if (dailyTokenRows.length === 0) return { avgDaily: 0, todayEst: 0 };
		const todayKey = new Date().toISOString().slice(0, 10);
		let sumPrev = 0;
		let countPrev = 0;
		let todayTotal = 0;
		for (const r of dailyTokenRows) {
			const total = r.input + r.cached + r.output + r.reasoning;
			if (r.label === todayKey) {
				todayTotal = total;
			} else {
				sumPrev += total;
				countPrev++;
			}
		}
		const avgDaily = countPrev > 0 ? sumPrev / countPrev : todayTotal;
		const now = new Date();
		const hoursElapsed = Math.max(
			0.5,
			now.getUTCHours() + now.getUTCMinutes() / 60
		);
		let todayEst = todayTotal > 0 ? todayTotal / (hoursElapsed / 24) : 0;
		if (avgDaily > 0 && todayEst > avgDaily * 4) todayEst = avgDaily * 4;
		return { avgDaily, todayEst };
	});

	type ProviderKey = 'codex' | 'antigravity' | 'opencode';

	interface QuotaRow {
		ts: Date;
		codex: number | null;
		antigravity: number | null;
		opencode: number | null;
		codex_est: number | null;
		antigravity_est: number | null;
		opencode_est: number | null;
		target_line: number;
	}

	const PROVIDER_KEYS: ProviderKey[] = ['codex', 'antigravity', 'opencode'];

	// Fixed 7-day static quota trajectory with seamless dotted forward-estimate extensions.
	const staticQuotaModel = $derived.by<{ rows: QuotaRow[]; shortSpan: boolean }>(() => {
		const raw = staticData?.weekly_quota_series ?? [];
		if (!raw.length) return { rows: [], shortSpan: true };
		const pts = raw.filter((q) => q.window === quotaWindow);
		const sourcePts = pts.length > 0 ? pts : raw;
		const agg = new Map<string, QuotaRow>();
		for (const pt of sourcePts) {
			const bucketTs = pt.ts.slice(0, 16);
			let row = agg.get(bucketTs);
			if (!row) {
				row = {
					ts: new Date(pt.ts),
					codex: null,
					antigravity: null,
					opencode: null,
					codex_est: null,
					antigravity_est: null,
					opencode_est: null,
					target_line: 95
				};
				agg.set(bucketTs, row);
			}
			if (pt.provider === 'codex') row.codex = Math.max(row.codex ?? 0, clampPercent(pt.pct));
			else if (pt.provider === 'antigravity')
				row.antigravity = Math.max(row.antigravity ?? 0, clampPercent(pt.pct));
			else if (pt.provider === 'opencode')
				row.opencode = Math.max(row.opencode ?? 0, clampPercent(pt.pct));
		}
		const rows = Array.from(agg.values()).sort((a, b) => a.ts.getTime() - b.ts.getTime());
		if (rows.length === 0) return { rows: [], shortSpan: true };

		// Project each provider forward with a subtle dotted curve from its last recorded point.
		const lastRow = rows[rows.length - 1];
		const horizonHours = quotaWindow === '5h' ? 2 : 12;
		const projectedMs = lastRow.ts.getTime() + horizonHours * 3600_000;
		const projRow: QuotaRow = {
			ts: new Date(projectedMs),
			codex: null,
			antigravity: null,
			opencode: null,
			codex_est: null,
			antigravity_est: null,
			opencode_est: null,
			target_line: 95
		};

		let addedProjection = false;
		for (const pk of PROVIDER_KEYS) {
			const estKey = `${pk}_est` as 'codex_est' | 'antigravity_est' | 'opencode_est';
			const seriesPts = rows.filter((r) => r[pk] !== null);
			if (seriesPts.length === 0) continue;
			const lastPt = seriesPts[seriesPts.length - 1];
			const lastVal = lastPt[pk] as number;
			lastPt[estKey] = lastVal;

			// Compute slope (%/hr) from the most recent window change; fall back to learned planner pace.
			let slopePerHr = 0;
			if (seriesPts.length >= 2) {
				const prevPt = seriesPts[Math.max(0, seriesPts.length - 4)];
				const dtHours = (lastPt.ts.getTime() - prevPt.ts.getTime()) / 3600_000;
				const dVal = lastVal - (prevPt[pk] as number);
				if (dtHours > 0.05 && dVal > 0) {
					slopePerHr = dVal / dtHours;
				}
			}
			const provBuckets = buckets.filter((b) => b.provider === pk);
			let liveMax = lastVal;
			let resetLimitMs = projectedMs;
			for (const b of provBuckets) {
				const liveVal = quotaWindow === '5h' ? b.estimated_5h_pct : b.estimated_weekly_pct;
				if (liveVal > liveMax) liveMax = liveVal;
				if (slopePerHr <= 0 && b.planner?.learned_weekly_pct_per_5h > 0) {
					slopePerHr =
						quotaWindow === '5h'
							? 4.0
							: (b.planner.learned_weekly_pct_per_5h / 5) * 0.45;
				}
				const rISO = quotaWindow === '5h' ? b.reset_5h_at : b.reset_weekly_at;
				if (rISO) {
					const rMs = Date.parse(rISO);
					if (Number.isFinite(rMs) && rMs > lastPt.ts.getTime() && rMs < resetLimitMs) {
						resetLimitMs = rMs;
					}
				}
			}
			const maxSlope = quotaWindow === '5h' ? 28 : 8;
			slopePerHr = Math.min(maxSlope, Math.max(0, slopePerHr));
			const effectiveHours = Math.max(0, (resetLimitMs - lastPt.ts.getTime()) / 3600_000);
			const targetPct = clampPercent(Math.max(liveMax, lastVal + slopePerHr * effectiveHours));
			projRow[estKey] = targetPct;
			addedProjection = true;
		}
		if (addedProjection) {
			rows.push(projRow);
		}
		const spanMs = rows[rows.length - 1].ts.getTime() - rows[0].ts.getTime();
		return { rows, shortSpan: spanMs < 36 * 3600_000 };
	});

	const topModelBars = $derived(
		models.slice(0, 6).map((m) => ({
			label: `${m.model} (${m.effort})`,
			api_usd: Number(m.api_equiv_usd.toFixed(2))
		}))
	);

	// Provider value vs actual paid comparison (range-scoped).
	const providerBars = $derived(
		roi.map((r) => ({
			provider: r.provider.charAt(0).toUpperCase() + r.provider.slice(1),
			api_usd: Number(r.tracked_api_equiv_usd.toFixed(2)),
			paid_usd: Number(r.period_plan_cost_usd.toFixed(2)),
			cache_saved: Number((r.cache_saved_usd ?? 0).toFixed(2))
		}))
	);
	const maxProviderUSD = $derived(
		Math.max(1, ...providerBars.map((p) => Math.max(p.api_usd, p.paid_usd)))
	);

	const providerShareSummary = $derived.by(() => {
		const totals = new Map<string, { total: number; cached: number; input: number }>();
		let grand = 0;
		for (const pt of data?.daily_tokens ?? []) {
			const cur = totals.get(pt.provider) ?? { total: 0, cached: 0, input: 0 };
			cur.total += pt.total;
			cur.cached += pt.cached;
			cur.input += pt.input;
			grand += pt.total;
			totals.set(pt.provider, cur);
		}
		return Array.from(totals.entries())
			.map(([provider, v]) => ({
				provider,
				total: v.total,
				sharePct: grand > 0 ? (v.total / grand) * 100 : 0,
				cacheHitPct: v.input + v.cached > 0 ? (v.cached / (v.input + v.cached)) * 100 : 0
			}))
			.sort((a, b) => b.total - a.total);
	});

	// GitHub-style calendar-aligned 53-week x 7-day heatmap matrix with month headers and weekday labels.
	const MONTH_NAMES = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
	const heatmapGrid = $derived.by(() => {
		const map = new Map<string, number>();
		let maxVal = 0;
		let activeDays = 0;
		for (const d of staticData?.activity_heatmap ?? []) {
			map.set(d.date, d.tokens);
			if (d.tokens > 0) activeDays++;
			if (d.tokens > maxVal) maxVal = d.tokens;
		}
		const today = new Date();
		today.setUTCHours(0, 0, 0, 0);
		const startOffsetDays = 52 * 7 + today.getUTCDay();
		const startDate = new Date(today.getTime() - startOffsetDays * 86400_000);
		const numWeeks = 53;
		const cells: { date: string; tokens: number; level: number; col: number; empty: boolean }[] = [];
		const monthHeaders: { label: string; col: number }[] = [];
		let lastMonth = -1;
		let lastLabelCol = -4;

		for (let col = 0; col < numWeeks; col++) {
			let colMonth = -1;
			for (let row = 0; row < 7; row++) {
				const dt = new Date(startDate.getTime() + (col * 7 + row) * 86400_000);
				if (dt.getTime() > today.getTime()) {
					cells.push({ date: `pad-${col}-${row}`, tokens: 0, level: -1, col, empty: true });
					continue;
				}
				if (colMonth === -1 || dt.getUTCDate() === 1) {
					colMonth = dt.getUTCMonth();
				}
				const key = dt.toISOString().slice(0, 10);
				const tok = map.get(key) ?? 0;
				let level = 0;
				if (tok > 0 && maxVal > 0) {
					const ratio = tok / maxVal;
					if (ratio > 0.66) level = 4;
					else if (ratio > 0.35) level = 3;
					else if (ratio > 0.12) level = 2;
					else level = 1;
				}
				cells.push({ date: key, tokens: tok, level, col, empty: false });
			}
			if (colMonth !== -1 && colMonth !== lastMonth) {
				if (col - lastLabelCol >= 3) {
					monthHeaders.push({ label: MONTH_NAMES[colMonth], col });
					lastLabelCol = col;
				}
				lastMonth = colMonth;
			}
		}
		return { cells, monthHeaders, numWeeks, maxVal, activeDays };
	});

	const hourlyBars = $derived.by(() => {
		const pts = staticData?.hourly_cadence ?? [];
		const maxTok = pts.reduce((m, p) => Math.max(m, p.tokens), 0);
		return pts.map((p) => ({
			...p,
			pct: maxTok > 0 ? Math.max(p.tokens > 0 ? 6 : 0, (p.tokens / maxTok) * 100) : 0
		}));
	});

	const weekdayLabels = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
	const weekdayBars = $derived.by(() => {
		const pts = staticData?.weekday_cadence ?? [];
		const maxTok = pts.reduce((m, p) => Math.max(m, p.tokens), 0);
		return pts.map((p) => ({
			...p,
			label: weekdayLabels[p.weekday] ?? String(p.weekday),
			pct: maxTok > 0 ? Math.max(p.tokens > 0 ? 6 : 0, (p.tokens / maxTok) * 100) : 0
		}));
	});

	const rangeLabel = $derived(rangeDays === 'all' ? 'All' : rangeDays);
	const hasRangeData = $derived(Boolean(data));
	const providerColor = (p: string) =>
		p === 'codex'
			? 'var(--chart-codex)'
			: p === 'antigravity'
				? 'var(--chart-antigravity)'
				: 'var(--chart-opencode)';

	function formatQuotaXTick(d: Date): string {
		if (staticQuotaModel.shortSpan) {
			return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
		}
		return d.toISOString().slice(5, 10);
	}
</script>

<section aria-labelledby="charts-heading" class="space-y-4">
	<div class="flex flex-wrap items-center justify-between gap-2">
		<div>
			<h2 id="charts-heading" class="text-lg font-semibold text-foreground">
				Range Trends ({rangeLabel})
			</h2>
			<p class="text-xs text-muted-foreground">
				Updates when you change the header time scope without flashing or reloading static 7-day / 365-day panels.
			</p>
		</div>
		<div class="flex items-center gap-2">
			{#if loading}
				<span class="inline-flex items-center gap-1.5 rounded-full border border-border bg-card px-2.5 py-1 text-xs text-muted-foreground">
					<span class="buffer-ring !h-3 !w-3" aria-hidden="true"></span>
					Updating {rangeLabel}…
				</span>
			{:else if data}
				<Badge variant={data.source === 'prometheus' ? 'success' : 'info'}>
					Range series: {data.source === 'prometheus' ? 'Prometheus + SQLite' : 'SQLite history'}
				</Badge>
			{/if}
		</div>
	</div>

	<div class={`grid gap-4 lg:grid-cols-12 transition-opacity duration-150 ${loading && hasRangeData ? 'opacity-65' : 'opacity-100'}`}>
		<Card class="p-4 lg:col-span-7">
			<div class="mb-2 flex flex-wrap items-center justify-between gap-2">
				<div>
					<h3 class="text-sm font-semibold text-foreground">
						Stacked Token Mix ({rangeLabel})
					</h3>
					{#if tokenPaceStats.avgDaily > 0}
						<div class="mt-0.5 flex flex-wrap items-center gap-2 text-[10px] tabular-nums text-muted-foreground">
							<span>Avg: <strong class="text-foreground">{formatTokens(tokenPaceStats.avgDaily)}/d</strong></span>
							{#if tokenPaceStats.todayEst > 0}
								<span class="inline-flex items-center gap-1 rounded-full border border-dashed border-border-strong px-2 py-0.5">
									Today pace est.: <strong class="text-accent">~{formatTokens(tokenPaceStats.todayEst)}</strong>
								</span>
							{/if}
						</div>
					{/if}
				</div>
				<div class="flex flex-wrap gap-2 text-[10px] text-muted-foreground">
					<span class="inline-flex items-center gap-1">
						<span class="h-2 w-2 rounded-full" style="background: var(--chart-cached);"></span>Cached
					</span>
					<span class="inline-flex items-center gap-1">
						<span class="h-2 w-2 rounded-full" style="background: var(--chart-input);"></span>Input
					</span>
					<span class="inline-flex items-center gap-1">
						<span class="h-2 w-2 rounded-full" style="background: var(--chart-output);"></span>Output
					</span>
					<span class="inline-flex items-center gap-1">
						<span class="h-2 w-2 rounded-full" style="background: var(--chart-reasoning);"></span>Reason
					</span>
				</div>
			</div>
			<div class="h-60 w-full">
				{#if loading && !hasRangeData}
					<div class="loading-shimmer h-full w-full rounded-lg"></div>
				{:else if dailyTokenRows.length > 0}
					<AreaChart
						data={dailyTokenRows}
						x="date"
						xScale={scaleTime()}
						seriesLayout="stack"
						padding={{ left: 48, right: 12, top: 8, bottom: 24 }}
						props={{
							yAxis: { format: (v: number) => formatTokens(v) },
							xAxis: { format: (d: Date) => d.toISOString().slice(5, 10) }
						}}
						series={[
							{ key: 'cached', label: 'Cached Input', value: 'cached', color: 'var(--chart-cached)' },
							{ key: 'input', label: 'Input', value: 'input', color: 'var(--chart-input)' },
							{ key: 'output', label: 'Output', value: 'output', color: 'var(--chart-output)' },
							{ key: 'reasoning', label: 'Reasoning', value: 'reasoning', color: 'var(--chart-reasoning)' }
						]}
					/>
				{:else}
					<div class="flex h-full items-center justify-center text-xs text-muted-foreground">
						No daily token series available in this range.
					</div>
				{/if}
			</div>
		</Card>

		<Card class="p-4 lg:col-span-5">
			<h3 class="mb-2 text-sm font-semibold text-foreground">
				Top Models by API-Equiv Value ({rangeLabel})
			</h3>
			<div class="h-60 w-full">
				{#if topModelBars.length > 0}
					<BarChart
						data={topModelBars}
						x="api_usd"
						y="label"
						orientation="horizontal"
						padding={{ left: 128, right: 16, top: 6, bottom: 24 }}
						props={{
							xAxis: { format: (v: number) => formatUSD(v, 0) }
						}}
						series={[{ key: 'api_usd', label: 'API Value', value: 'api_usd', color: 'var(--primary)' }]}
					/>
				{:else}
					<div class="flex h-full items-center justify-center text-xs text-muted-foreground">
						No model data yet.
					</div>
				{/if}
			</div>
		</Card>

		{#if providerBars.length > 0}
			<Card class="flex flex-col justify-between gap-3 p-4 lg:col-span-6">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<div>
						<h3 class="text-sm font-semibold text-foreground">
							API Value vs Actual Paid ({rangeLabel})
						</h3>
						<p class="mt-0.5 text-[11px] text-muted-foreground">
							Billing-backed when logged; hover any bar for exact amounts.
						</p>
					</div>
					<div class="flex items-center gap-3 text-[10px] text-muted-foreground">
						<span class="inline-flex items-center gap-1">
							<span class="h-2 w-2 rounded-full" style="background: var(--chart-antigravity);"></span>API Value
						</span>
						<span class="inline-flex items-center gap-1">
							<span class="h-2 w-2 rounded-full" style="background: var(--chart-codex);"></span>Plan Paid
						</span>
					</div>
				</div>
				<div class="space-y-3">
					{#each providerBars as pb (pb.provider)}
						<div class="space-y-1 text-xs tabular-nums">
							<div class="flex items-center justify-between">
								<span class="font-medium text-foreground">{pb.provider}</span>
								<span class="text-muted-foreground">
									<strong class="text-success-fg">{formatUSD(pb.api_usd)}</strong>
									vs
									<strong class="text-foreground">{formatUSD(pb.paid_usd)}</strong>
								</span>
							</div>
							<div class="space-y-1">
								<div
									class="h-2 w-full overflow-hidden rounded-full"
									style="background-color: var(--track-bg);"
									title={`${pb.provider} API value: ${formatUSD(pb.api_usd)}`}
								>
									<div
										class="h-full rounded-full transition-[width] duration-300"
										style={`width: ${Math.max(pb.api_usd > 0 ? 2 : 0, (pb.api_usd / maxProviderUSD) * 100)}%; background-color: var(--chart-antigravity);`}
									></div>
								</div>
								<div
									class="h-2 w-full overflow-hidden rounded-full"
									style="background-color: var(--track-bg);"
									title={`${pb.provider} Plan paid: ${formatUSD(pb.paid_usd)}`}
								>
									<div
										class="h-full rounded-full transition-[width] duration-300"
										style={`width: ${Math.max(pb.paid_usd > 0 ? 2 : 0, (pb.paid_usd / maxProviderUSD) * 100)}%; background-color: var(--chart-codex);`}
									></div>
								</div>
							</div>
						</div>
					{/each}
				</div>
			</Card>
		{/if}

		{#if providerShareSummary.length > 0}
			<Card class="flex flex-col justify-between gap-3 p-4 lg:col-span-6">
				<div>
					<h3 class="text-sm font-semibold text-foreground">
						Provider Token Share &amp; Cache Efficiency ({rangeLabel})
					</h3>
					<p class="mt-0.5 text-[11px] text-muted-foreground">
						Share of tokens processed and cache hit rate across providers in this range.
					</p>
				</div>
				<div class="flex h-3 w-full overflow-hidden rounded-full bg-muted" role="img" aria-label="Provider token share">
					{#each providerShareSummary as item (item.provider)}
						<div
							class="h-full transition-[width] duration-300"
							style={`width: ${item.sharePct}%; background-color: ${providerColor(item.provider)};`}
							title={`${item.provider}: ${item.sharePct.toFixed(1)}%`}
						></div>
					{/each}
				</div>
				<div class="grid gap-2 sm:grid-cols-3">
					{#each providerShareSummary as item (item.provider)}
						<div class="rounded-xl border border-border bg-surface p-2.5 text-xs tabular-nums">
							<div class="flex items-center gap-1.5 font-medium capitalize text-foreground">
								<span class="h-2 w-2 rounded-full" style={`background-color: ${providerColor(item.provider)};`}></span>
								{item.provider}
							</div>
							<div class="mt-1 text-sm font-semibold text-foreground">
								{item.sharePct.toFixed(1)}%
								<span class="text-[11px] font-normal text-muted-foreground">({formatTokens(item.total)})</span>
							</div>
							<div class="text-[11px] text-muted-foreground">
								Cache hit: <strong class="text-foreground">{item.cacheHitPct.toFixed(0)}%</strong>
							</div>
						</div>
					{/each}
				</div>
			</Card>
		{/if}
	</div>
</section>

<!-- Static fixed-window panels: strictly decoupled from global rangeDays -->
<section
	aria-labelledby="static-charts-heading"
	class="space-y-4 pt-2"
	style="content-visibility: auto; contain-intrinsic-size: 0 580px;"
>
	<div class="flex flex-wrap items-center justify-between gap-2">
		<div>
			<h2 id="static-charts-heading" class="text-lg font-semibold text-foreground">
				Static Snapshots (7d / 90d / 365d)
			</h2>
			<p class="text-xs text-muted-foreground">
				Fixed rolling windows — stays mounted without reloading when you switch the header time range.
			</p>
		</div>
		{#if staticData}
			<Badge variant={staticData.quota_source === 'prometheus' ? 'success' : 'info'}>
				7d Curve: {staticData.quota_source === 'prometheus' ? 'Prometheus + SQLite' : 'SQLite history'}
			</Badge>
		{/if}
	</div>

	<div class="grid gap-4 lg:grid-cols-12">
		<Card class="p-4 lg:col-span-6">
			<div class="mb-2 flex flex-wrap items-center justify-between gap-2">
				<h3 class="text-sm font-semibold text-foreground">
					Quota % Trajectory (Last 7d · Static)
				</h3>
				<div class="flex items-center gap-2">
					<div class="flex items-center gap-0.5 rounded-full border border-border bg-surface p-0.5" role="group" aria-label="Quota trajectory window">
						<button
							type="button"
							aria-pressed={quotaWindow === 'weekly'}
							onclick={() => (quotaWindow = 'weekly')}
							class={`cursor-pointer rounded-full px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
								quotaWindow === 'weekly' ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Weekly
						</button>
						<button
							type="button"
							aria-pressed={quotaWindow === '5h'}
							onclick={() => (quotaWindow = '5h')}
							class={`cursor-pointer rounded-full px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
								quotaWindow === '5h' ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:text-foreground'
							}`}
						>
							5h
						</button>
					</div>
				</div>
			</div>
			<div class="mb-1.5 flex flex-wrap items-center gap-3 text-[10px] text-muted-foreground">
				<span class="inline-flex items-center gap-1"><span class="h-2 w-2 rounded-full" style="background: var(--chart-codex);"></span>Codex</span>
				<span class="inline-flex items-center gap-1"><span class="h-2 w-2 rounded-full" style="background: var(--chart-antigravity);"></span>Google AI</span>
				<span class="inline-flex items-center gap-1"><span class="h-2 w-2 rounded-full" style="background: var(--chart-opencode);"></span>OpenCode</span>
				<span class="inline-flex items-center gap-1 border-l border-border pl-2">
					<span class="inline-block h-0 w-3 border-t-[1.5px] border-dashed border-muted-foreground"></span>
					Est. projection ({quotaWindow === '5h' ? '+2h' : '+12h'})
				</span>
				<span class="inline-flex items-center gap-1">
					<span class="inline-block h-0 w-3 border-t border-dotted border-muted-foreground"></span>
					95% target
				</span>
			</div>
			<div class="h-60 w-full">
				{#if staticLoading && !staticData}
					<div class="loading-shimmer h-full w-full rounded-lg"></div>
				{:else if staticQuotaModel.rows.length > 0}
					<LineChart
						data={staticQuotaModel.rows}
						x="ts"
						xScale={scaleTime()}
						yDomain={[0, 100]}
						padding={{ left: 40, right: 14, top: 8, bottom: 24 }}
						props={{
							yAxis: { format: (v: number) => `${Math.round(v)}%` },
							xAxis: { format: (d: Date) => formatQuotaXTick(d) }
						}}
						series={[
							{
								key: 'target_line',
								label: '95% target',
								value: 'target_line',
								color: 'var(--muted-foreground)',
								props: { 'stroke-dasharray': '2 4', opacity: 0.35, 'stroke-width': 1 }
							},
							{
								key: 'codex',
								label: 'Codex',
								value: 'codex',
								color: 'var(--chart-codex)',
								props: { 'stroke-width': 2 }
							},
							{
								key: 'codex_est',
								label: 'Codex (est.)',
								value: 'codex_est',
								color: 'var(--chart-codex)',
								props: { 'stroke-dasharray': '4 4', opacity: 0.62, 'stroke-width': 1.75 }
							},
							{
								key: 'antigravity',
								label: 'Google AI',
								value: 'antigravity',
								color: 'var(--chart-antigravity)',
								props: { 'stroke-width': 2 }
							},
							{
								key: 'antigravity_est',
								label: 'Google AI (est.)',
								value: 'antigravity_est',
								color: 'var(--chart-antigravity)',
								props: { 'stroke-dasharray': '4 4', opacity: 0.62, 'stroke-width': 1.75 }
							},
							{
								key: 'opencode',
								label: 'OpenCode',
								value: 'opencode',
								color: 'var(--chart-opencode)',
								props: { 'stroke-width': 2 }
							},
							{
								key: 'opencode_est',
								label: 'OpenCode (est.)',
								value: 'opencode_est',
								color: 'var(--chart-opencode)',
								props: { 'stroke-dasharray': '4 4', opacity: 0.62, 'stroke-width': 1.75 }
							}
						]}
					/>
				{:else}
					<div class="flex h-full items-center justify-center text-xs text-muted-foreground">
						Quota trajectory populates after official polls accumulate.
					</div>
				{/if}
			</div>
		</Card>

		<Card class="flex flex-col justify-between gap-4 p-4 lg:col-span-6">
			<div class="flex flex-wrap items-start justify-between gap-2">
				<div>
					<h3 class="text-sm font-semibold text-foreground">Coding Rhythm (90d · Static)</h3>
					<p class="text-[11px] text-muted-foreground">
						Peak hour: <strong class="text-foreground">{staticData?.insights?.peak_hour_label || '—'}</strong> ·
						Busiest day: <strong class="text-foreground">{staticData?.insights?.busiest_weekday || '—'}</strong>
						({staticData?.timezone || 'UTC'})
					</p>
				</div>
			</div>

			{#if staticLoading && !staticData}
				<div class="loading-shimmer h-44 w-full rounded-lg"></div>
			{:else}
				<div class="space-y-4">
					<div>
						<div class="mb-1.5 text-[11px] font-medium text-muted-foreground">Hourly activity (00–23h)</div>
						<div class="flex h-24 items-end gap-[3px]" role="img" aria-label="Hourly token distribution">
							{#each hourlyBars as hb (hb.hour)}
								<div
									class="group relative flex h-full flex-1 items-end"
									title={`${String(hb.hour).padStart(2, '0')}:00 — ${formatTokens(hb.tokens)} tok (${hb.events} events)`}
								>
									<span
										class="w-full rounded-t-[3px] transition-[height,opacity] duration-200 group-hover:opacity-80"
										style={`height: ${hb.pct}%; background-color: ${hb.hour === staticData?.insights?.peak_hour ? 'var(--primary)' : 'color-mix(in srgb, var(--primary) 42%, var(--track-bg))'};`}
									></span>
								</div>
							{/each}
						</div>
						<div class="mt-1 flex justify-between text-[10px] tabular-nums text-muted-foreground">
							<span>00h</span>
							<span>06h</span>
							<span>12h</span>
							<span>18h</span>
							<span>23h</span>
						</div>
					</div>

					<div>
						<div class="mb-1.5 text-[11px] font-medium text-muted-foreground">Weekday cadence</div>
						<div class="grid grid-cols-7 gap-2">
							{#each weekdayBars as wb (wb.weekday)}
								<div class="flex flex-col items-center gap-1" title={`${wb.label}: ${formatTokens(wb.tokens)} tok (${wb.active_days} days)`}>
									<div class="flex h-14 w-full items-end rounded-md bg-surface p-1">
										<span
											class="w-full rounded-sm transition-[height] duration-200"
											style={`height: ${wb.pct}%; background-color: var(--chart-cached);`}
										></span>
									</div>
									<span class="text-[10px] text-muted-foreground">{wb.label}</span>
								</div>
							{/each}
						</div>
					</div>
				</div>
			{/if}
		</Card>

		<Card class="p-4 lg:col-span-12">
			<div class="mb-3 flex flex-wrap items-center justify-between gap-2">
				<div>
					<h3 class="text-sm font-semibold text-foreground">365-Day Activity Heatmap (Static)</h3>
					<p class="text-[11px] text-muted-foreground">
						Peak day: <span class="tabular-nums font-medium text-foreground">{formatTokens(heatmapGrid.maxVal)}</span> tokens ·
						Active: <span class="tabular-nums font-medium text-foreground">{heatmapGrid.activeDays}d</span> ·
						Best streak: <span class="tabular-nums font-medium text-foreground">{staticData?.insights?.longest_streak_days ?? 0}d</span>
						(deduped across local &amp; Codex account totals).
					</p>
				</div>
				<div class="flex items-center gap-1 text-[10px] text-muted-foreground">
					<span>Less</span>
					{#each [0, 1, 2, 3, 4] as lv (lv)}
						<span
							class="h-3 w-3 rounded-[3px] heat-cell-ring"
							style={`background-color: var(--heat-${lv});`}
							aria-hidden="true"
						></span>
					{/each}
					<span>More</span>
				</div>
			</div>
			{#if staticLoading && !staticData}
				<div class="loading-shimmer h-40 w-full rounded-lg"></div>
			{:else}
				<div class="overflow-x-auto pb-1">
					<div class="min-w-[740px] space-y-1.5">
						<div class="flex gap-2">
							<div class="w-7 shrink-0" aria-hidden="true"></div>
							<div
								class="grid flex-1 gap-[3px] text-[10px] text-muted-foreground"
								style={`grid-template-columns: repeat(${heatmapGrid.numWeeks}, minmax(0, 1fr));`}
								aria-hidden="true"
							>
								{#each heatmapGrid.monthHeaders as mh (`${mh.label}-${mh.col}`)}
									<span style={`grid-column: ${mh.col + 1} / span 3;`}>{mh.label}</span>
								{/each}
							</div>
						</div>
						<div class="flex items-stretch gap-2">
							<div class="grid w-7 shrink-0 grid-rows-7 gap-[3px] text-right text-[10px] leading-none text-muted-foreground" aria-hidden="true">
								<span></span>
								<span class="flex items-center justify-end">Mon</span>
								<span></span>
								<span class="flex items-center justify-end">Wed</span>
								<span></span>
								<span class="flex items-center justify-end">Fri</span>
								<span></span>
							</div>
							<div
								class="grid flex-1 grid-flow-col grid-rows-7 gap-[3px]"
								style={`grid-template-columns: repeat(${heatmapGrid.numWeeks}, minmax(0, 1fr));`}
								role="img"
								aria-label="365-day token activity heatmap"
							>
								{#each heatmapGrid.cells as cell (cell.date)}
									{#if cell.empty}
										<span class="aspect-square w-full" aria-hidden="true"></span>
									{:else}
										<span
											class="heat-cell-ring aspect-square w-full rounded-[3px] transition-transform duration-100 hover:scale-125"
											style={`background-color: var(--heat-${cell.level});`}
											title={`${cell.date}: ${formatTokens(cell.tokens)} tokens`}
										></span>
									{/if}
								{/each}
							</div>
						</div>
					</div>
				</div>
			{/if}
		</Card>
	</div>
</section>
