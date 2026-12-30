<script lang="ts">
	import { scaleTime } from 'd3-scale';
	import { AreaChart, BarChart, LineChart } from 'layerchart';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import BurnProfileCard from '$lib/components/BurnProfileCard.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import Select from '$lib/components/ui/select/Select.svelte';
	import {
		clampPercent,
		formatDateKeyInTZ,
		formatHours,
		formatRange,
		formatTimeTickInTZ,
		formatTokens,
		formatUSD,
		hoursElapsedInTZ
	} from '$lib/format';
	import type {
		BucketView,
		BucketWindowForecast,
		ModelRow,
		ProbabilisticAnalyticsResponse,
		ProbabilisticForecast,
		ProviderROISummary,
		RangeID,
		StaticChartsPayload,
		TimeseriesPayload
	} from '$lib/types';

	interface Props {
		data: TimeseriesPayload | null;
		staticData: StaticChartsPayload | null;
		probabilistic?: ProbabilisticAnalyticsResponse | null;
		probRefreshing?: boolean;
		nowMs?: number;
		loading: boolean;
		staticLoading: boolean;
		models: ModelRow[];
		roi: ProviderROISummary[];
		buckets: BucketView[];
		rangeDays: RangeID;
		onRefreshProbabilistic?: () => void;
	}

	let {
		data,
		staticData,
		probabilistic = null,
		probRefreshing = false,
		nowMs = Date.now(),
		loading,
		staticLoading,
		models,
		roi,
		buckets,
		rangeDays,
		onRefreshProbabilistic
	}: Props = $props();

	let quotaWindow = $state<'weekly' | '5h' | 'monthly'>('weekly');
	let selectedBucketKey = $state<string>('all');
	let showLastCycleGhost = $state<boolean>(true);
	let useMonteCarloCone = $state<boolean>(true);
	let chartDeck = $state<'forecasts' | 'trends' | 'activity' | 'all'>('forecasts');

	const activeTZ = $derived(staticData?.timezone || 'UTC');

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
		const now = new Date();
		const todayKey = formatDateKeyInTZ(now, activeTZ);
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
		const hoursElapsed = hoursElapsedInTZ(now, activeTZ);
		let todayEst = todayTotal > 0 ? todayTotal / (hoursElapsed / 24) : 0;
		if (avgDaily > 0 && todayEst > avgDaily * 4) todayEst = avgDaily * 4;
		return { avgDaily, todayEst };
	});

	const SERIES_PALETTE = [
		'var(--chart-codex)',
		'var(--chart-antigravity)',
		'var(--chart-opencode)',
		'var(--chart-claude)',
		'var(--chart-reasoning)',
		'var(--chart-cached)'
	];

	function colorForBucket(provider: string, idx: number): string {
		if (idx === 0) {
			if (provider === 'codex') return 'var(--chart-codex)';
			if (provider === 'antigravity') return 'var(--chart-antigravity)';
			if (provider === 'opencode') return 'var(--chart-opencode)';
			if (provider === 'claude') return 'var(--chart-claude)';
		}
		if (provider === 'antigravity' && idx > 0) return 'var(--chart-cached)';
		return SERIES_PALETTE[idx % SERIES_PALETTE.length];
	}

	function bucketSeriesId(provider: string, bucket: string): string {
		return `${provider}__${bucket}`.replace(/[^a-zA-Z0-9_]/g, '_');
	}

	const forecastsForWindow = $derived.by<BucketWindowForecast[]>(() => {
		const all = staticData?.forecasts ?? [];
		return all.filter((f) => f.window === quotaWindow);
	});

	const hasMonthlyAny = $derived(
		buckets.some((b) => b.has_monthly_window) ||
			(staticData?.forecasts ?? []).some((f) => f.window === 'monthly') ||
			(staticData?.weekly_quota_series ?? []).some((p) => p.window === 'monthly')
	);

	const trajectoryBucketOptions = $derived.by(() => {
		const map = new Map<string, { key: string; provider: string; bucket: string; label: string; color: string }>();
		const provCount = new Map<string, number>();
		const seenList: { provider: string; bucket: string; display: string }[] = [];
		const add = (provider: string, bucket: string, display?: string) => {
			const k = `${provider}|${bucket}`;
			if (map.has(k)) return;
			const idx = provCount.get(provider) ?? 0;
			provCount.set(provider, idx + 1);
			const disp = display || buckets.find((b) => b.provider === provider)?.display_name || provider;
			seenList.push({ provider, bucket, display: disp });
			map.set(k, {
				key: k,
				provider,
				bucket,
				label: `${disp} · ${bucket}`,
				color: colorForBucket(provider, idx)
			});
		};
		for (const f of forecastsForWindow) {
			add(f.provider, f.bucket_group, f.display_name);
		}
		for (const p of staticData?.weekly_quota_series ?? []) {
			if (p.window === quotaWindow) add(p.provider, p.bucket_group);
		}
		// Shorten label when a provider has only one bucket.
		const counts = new Map<string, number>();
		for (const item of seenList) {
			counts.set(item.provider, (counts.get(item.provider) ?? 0) + 1);
		}
		return Array.from(map.values()).map((opt) => {
			const disp = buckets.find((b) => b.provider === opt.provider)?.display_name || opt.provider;
			return {
				...opt,
				shortLabel: (counts.get(opt.provider) ?? 1) > 1 ? `${disp} (${opt.bucket})` : disp
			};
		});
	});

	$effect(() => {
		if (
			selectedBucketKey !== 'all' &&
			!trajectoryBucketOptions.some((o) => o.key === selectedBucketKey)
		) {
			selectedBucketKey = 'all';
		}
	});

	const activeFocusedForecast = $derived.by<BucketWindowForecast | null>(() => {
		if (selectedBucketKey === 'all') return null;
		return (
			forecastsForWindow.find((f) => `${f.provider}|${f.bucket_group}` === selectedBucketKey) ??
			null
		);
	});

	const probForecastsByKey = $derived.by(() => {
		const map = new Map<string, ProbabilisticForecast>();
		for (const pf of probabilistic?.data?.forecasts ?? []) {
			if (pf.window === quotaWindow) {
				map.set(`${pf.provider}|${pf.bucket_group}`, pf);
			}
		}
		return map;
	});

	const activeFocusedProb = $derived<ProbabilisticForecast | null>(
		selectedBucketKey === 'all' ? null : (probForecastsByKey.get(selectedBucketKey) ?? null)
	);

	function paceBadge(status: BucketWindowForecast['pace_status']): {
		label: string;
		variant: 'danger' | 'warning' | 'success' | 'info' | 'outline';
	} {
		switch (status) {
			case 'limit_hit':
				return { label: 'Limit hit', variant: 'danger' };
			case 'ahead_cap_risk':
				return { label: 'Ahead · cap risk', variant: 'warning' };
			case 'behind_underuse':
				return { label: 'Behind · underuse', variant: 'info' };
			case 'idle':
				return { label: 'Idle', variant: 'outline' };
			default:
				return { label: 'On pace', variant: 'success' };
		}
	}

	const activeFocusedPace = $derived(
		activeFocusedForecast ? paceBadge(activeFocusedForecast.pace_status) : null
	);

	const forecastCards = $derived(
		forecastsForWindow.map((fc) => {
			const key = `${fc.provider}|${fc.bucket_group}`;
			return {
				fc,
				key,
				badge: paceBadge(fc.pace_status),
				prob: probForecastsByKey.get(key) ?? null
			};
		})
	);

	type DynamicQuotaRow = { ts: Date } & Record<string, number | Date | null>;

	interface ChartSeriesDef {
		key: string;
		label: string;
		value: string;
		color: string;
		props?: Record<string, string | number>;
	}

	const staticQuotaModel = $derived.by<{
		rows: DynamicQuotaRow[];
		series: ChartSeriesDef[];
		shortSpan: boolean;
		hasGhost: boolean;
	}>(() => {
		const raw = (staticData?.weekly_quota_series ?? []).filter((q) => q.window === quotaWindow);
		const targetLineVal = clampPercent(100 - (staticData?.target_remaining_pct ?? 5));

		// Single-bucket deep forecast mode: history (with clean reset breaks) + Low/Mid/High cone + Ideal curve + optional Last-Week ghost.
		if (selectedBucketKey !== 'all') {
			const [selProv, selBucket] = selectedBucketKey.split('|');
			const opt = trajectoryBucketOptions.find((o) => o.key === selectedBucketKey);
			const color = opt?.color ?? 'var(--primary)';
			const fc = activeFocusedForecast;
			const histPts = raw
				.filter((p) => p.provider === selProv && p.bucket_group === selBucket)
				.sort((a, b) => Date.parse(a.ts) - Date.parse(b.ts));

			const rowMap = new Map<number, DynamicQuotaRow>();
			const ensureRow = (ms: number): DynamicQuotaRow => {
				const bucketMs = Math.round(ms / 60_000) * 60_000;
				let r = rowMap.get(bucketMs);
				if (!r) {
					r = {
						ts: new Date(bucketMs),
						hist: null,
						fc_low: null,
						fc_mid: null,
						fc_high: null,
						ideal: null,
						ghost: null,
						target_line: quotaWindow === '5h' ? 100 : targetLineVal
					};
					rowMap.set(bucketMs, r);
				}
				return r;
			};

			// Insert clean null break before reset drops so curves drop vertically instead of diagonally.
			let prevVal: number | null = null;
			let prevMs: number | null = null;
			for (const p of histPts) {
				const ms = Date.parse(p.ts);
				if (!Number.isFinite(ms)) continue;
				const val = clampPercent(p.pct);
				if (prevVal !== null && prevMs !== null && val + 8 < prevVal && ms - prevMs > 120_000) {
					ensureRow(ms - 60_000).hist = null;
				}
				ensureRow(ms).hist = val;
				prevVal = val;
				prevMs = ms;
			}

			// Overlay either Polars Monte Carlo P10/P50/P90 cone (when toggled & available) or Go waking-hours cone.
			const prob = useMonteCarloCone ? activeFocusedProb : null;
			if (prob && prob.points.length > 0) {
				const firstProbMs = Date.parse(prob.points[0].ts);
				if (Number.isFinite(firstProbMs) && prevMs !== null && prevVal !== null) {
					const anchor = ensureRow(firstProbMs);
					if (anchor.hist === null) anchor.hist = clampPercent(prob.current_pct);
				}
				for (const pp of prob.points) {
					const ms = Date.parse(pp.ts);
					if (!Number.isFinite(ms)) continue;
					const r = ensureRow(ms);
					r.fc_low = clampPercent(pp.p10);
					r.fc_mid = clampPercent(pp.p50);
					r.fc_high = clampPercent(pp.p90);
				}
				// Still overlay ideal waking pace from Go forecast when present.
				if (fc && fc.points.length > 0) {
					for (const fp of fc.points) {
						const ms = Date.parse(fp.ts);
						if (!Number.isFinite(ms) || fp.ideal === undefined) continue;
						ensureRow(ms).ideal = clampPercent(fp.ideal);
					}
				}
			} else if (fc && fc.points.length > 0) {
				const firstFcMs = Date.parse(fc.points[0].ts);
				if (Number.isFinite(firstFcMs) && prevMs !== null && prevVal !== null) {
					// Bridge smoothly from last history reading to forecast anchor.
					const anchor = ensureRow(firstFcMs);
					if (anchor.hist === null) anchor.hist = clampPercent(fc.current_pct);
				}
				for (const fp of fc.points) {
					const ms = Date.parse(fp.ts);
					if (!Number.isFinite(ms)) continue;
					const r = ensureRow(ms);
					r.fc_low = clampPercent(fp.low);
					r.fc_mid = clampPercent(fp.mid);
					r.fc_high = clampPercent(fp.high);
					if (fp.ideal !== undefined) r.ideal = clampPercent(fp.ideal);
				}
			}

			// Optional previous-week ghost overlay.
			let hasGhost = false;
			if (quotaWindow === 'weekly' && showLastCycleGhost) {
				const ghostPts = (staticData?.previous_cycle_weekly ?? []).filter(
					(g) => g.provider === selProv && g.bucket_group === selBucket
				);
				for (const g of ghostPts) {
					const ms = Date.parse(g.ts);
					if (!Number.isFinite(ms)) continue;
					ensureRow(ms).ghost = clampPercent(g.pct);
					hasGhost = true;
				}
			}

			const rows = Array.from(rowMap.values()).sort((a, b) => a.ts.getTime() - b.ts.getTime());
			if (rows.length === 0) {
				return { rows: [], series: [], shortSpan: true, hasGhost: false };
			}
			const spanMs = rows[rows.length - 1].ts.getTime() - rows[0].ts.getTime();
			const series: ChartSeriesDef[] = [
				{
					key: 'target_line',
					label: quotaWindow === '5h' ? '100% cap' : `${Math.round(targetLineVal)}% target`,
					value: 'target_line',
					color: 'var(--muted-foreground)',
					props: { 'stroke-dasharray': '2 4', opacity: 0.3, 'stroke-width': 1 }
				}
			];
			if (hasGhost) {
				series.push({
					key: 'ghost',
					label: 'Last week',
					value: 'ghost',
					color: 'var(--muted-foreground)',
					props: { 'stroke-dasharray': '2 3', opacity: 0.45, 'stroke-width': 1.25 }
				});
			}
			series.push(
				{
					key: 'ideal',
					label: 'Ideal waking pace',
					value: 'ideal',
					color: 'var(--chart-cached)',
					props: { 'stroke-dasharray': '3 3', opacity: 0.65, 'stroke-width': 1.5 }
				},
				{
					key: 'fc_low',
					label: prob ? 'Monte Carlo P10' : 'Forecast (low)',
					value: 'fc_low',
					color,
					props: { 'stroke-dasharray': '2 4', opacity: 0.45, 'stroke-width': 1.25 }
				},
				{
					key: 'fc_high',
					label: prob ? 'Monte Carlo P90' : 'Forecast (sprint)',
					value: 'fc_high',
					color: 'var(--chart-reasoning)',
					props: { 'stroke-dasharray': '4 3', opacity: 0.72, 'stroke-width': 1.5 }
				},
				{
					key: 'fc_mid',
					label: prob ? 'Monte Carlo P50 (median)' : 'Forecast (expected)',
					value: 'fc_mid',
					color,
					props: { 'stroke-dasharray': '6 4', opacity: 0.9, 'stroke-width': 2 }
				},
				{
					key: 'hist',
					label: opt?.shortLabel ?? selBucket,
					value: 'hist',
					color,
					props: { 'stroke-width': 2.25 }
				}
			);
			return { rows, series, shortSpan: spanMs < 36 * 3600_000, hasGhost };
		}

		// All-buckets overview mode: keep EVERY (provider, bucket_group) separate + server-computed mid forecast!
		const opts = trajectoryBucketOptions;
		if (opts.length === 0) {
			return { rows: [], series: [], shortSpan: true, hasGhost: false };
		}
		const rowMap = new Map<number, DynamicQuotaRow>();
		const ensureRow = (ms: number): DynamicQuotaRow => {
			const bucketMs = Math.round(ms / 60_000) * 60_000;
			let r = rowMap.get(bucketMs);
			if (!r) {
				r = {
					ts: new Date(bucketMs),
					target_line: quotaWindow === '5h' ? 100 : targetLineVal
				};
				for (const o of opts) {
					const id = bucketSeriesId(o.provider, o.bucket);
					r[id] = null;
					r[`${id}_est`] = null;
				}
				rowMap.set(bucketMs, r);
			}
			return r;
		};

		// Populate each bucket's history separately with reset breaks.
		for (const o of opts) {
			const id = bucketSeriesId(o.provider, o.bucket);
			const pts = raw
				.filter((p) => p.provider === o.provider && p.bucket_group === o.bucket)
				.sort((a, b) => Date.parse(a.ts) - Date.parse(b.ts));
			let prevVal: number | null = null;
			let prevMs: number | null = null;
			for (const p of pts) {
				const ms = Date.parse(p.ts);
				if (!Number.isFinite(ms)) continue;
				const val = clampPercent(p.pct);
				if (prevVal !== null && prevMs !== null && val + 8 < prevVal && ms - prevMs > 120_000) {
					ensureRow(ms - 60_000)[id] = null;
				}
				ensureRow(ms)[id] = val;
				prevVal = val;
				prevMs = ms;
			}
			const fc = forecastsForWindow.find(
				(f) => f.provider === o.provider && f.bucket_group === o.bucket
			);
			if (fc && fc.points.length > 0) {
				const estKey = `${id}_est`;
				for (const fp of fc.points) {
					const ms = Date.parse(fp.ts);
					if (!Number.isFinite(ms)) continue;
					ensureRow(ms)[estKey] = clampPercent(fp.mid);
				}
			}
		}

		const rows = Array.from(rowMap.values()).sort((a, b) => a.ts.getTime() - b.ts.getTime());
		if (rows.length === 0) return { rows: [], series: [], shortSpan: true, hasGhost: false };

		const series: ChartSeriesDef[] = [
			{
				key: 'target_line',
				label: quotaWindow === '5h' ? '100% cap' : `${Math.round(targetLineVal)}% target`,
				value: 'target_line',
				color: 'var(--muted-foreground)',
				props: { 'stroke-dasharray': '2 4', opacity: 0.35, 'stroke-width': 1 }
			}
		];
		for (const o of opts) {
			const id = bucketSeriesId(o.provider, o.bucket);
			series.push(
				{
					key: id,
					label: o.shortLabel,
					value: id,
					color: o.color,
					props: { 'stroke-width': 2 }
				},
				{
					key: `${id}_est`,
					label: `${o.shortLabel} (forecast)`,
					value: `${id}_est`,
					color: o.color,
					props: { 'stroke-dasharray': '4 4', opacity: 0.65, 'stroke-width': 1.75 }
				}
			);
		}
		const spanMs = rows[rows.length - 1].ts.getTime() - rows[0].ts.getTime();
		return { rows, series, shortSpan: spanMs < 36 * 3600_000, hasGhost: false };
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
				: p === 'claude'
					? 'var(--chart-claude)'
					: 'var(--chart-opencode)';

	function formatQuotaXTick(d: Date): string {
		return formatTimeTickInTZ(d, staticQuotaModel.shortSpan, activeTZ);
	}
</script>

<section aria-labelledby="charts-heading" class="space-y-3">
	<div class="flex flex-wrap items-center justify-between gap-2">
		<div class="flex flex-wrap items-center gap-2.5">
			<h2 id="charts-heading" class="text-base font-semibold text-foreground">
				Analytics &amp; Forecasts
			</h2>
			<div
				class="flex flex-wrap items-center gap-0.5 rounded-full border border-border bg-surface p-0.5"
				role="tablist"
				aria-label="Analytics panels"
			>
				<button
					type="button"
					role="tab"
					aria-selected={chartDeck === 'forecasts'}
					onclick={() => (chartDeck = 'forecasts')}
					class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
						chartDeck === 'forecasts'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					Forecasts &amp; Burn
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={chartDeck === 'trends'}
					onclick={() => (chartDeck = 'trends')}
					class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
						chartDeck === 'trends'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					Tokens &amp; Value ({rangeLabel})
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={chartDeck === 'activity'}
					onclick={() => (chartDeck = 'activity')}
					class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
						chartDeck === 'activity'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					Rhythm &amp; 365d
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={chartDeck === 'all'}
					onclick={() => (chartDeck = 'all')}
					class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
						chartDeck === 'all'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					All
				</button>
			</div>
		</div>
		<div class="flex items-center gap-2">
			{#if loading}
				<span class="inline-flex items-center gap-1.5 rounded-full border border-border bg-card px-2.5 py-0.5 text-[11px] text-muted-foreground">
					<span class="buffer-ring !h-3 !w-3" aria-hidden="true"></span>
					Updating {rangeLabel}…
				</span>
			{:else if staticData}
				<Badge variant={staticData.quota_source === 'prometheus' ? 'success' : 'info'}>
					{staticData.quota_source === 'prometheus' ? 'Prometheus + SQLite' : 'SQLite history'}
				</Badge>
			{/if}
		</div>
	</div>

	{#if chartDeck === 'trends' || chartDeck === 'all'}
	<div class={`grid gap-3 lg:grid-cols-12 transition-opacity duration-150 ${loading && hasRangeData ? 'opacity-65' : 'opacity-100'}`}>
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
	{/if}

	{#if chartDeck === 'forecasts' || chartDeck === 'all'}
	<div class="grid gap-3 lg:grid-cols-12">
		<Card class="flex flex-col justify-between gap-3 p-4 lg:col-span-12">
			<div class="space-y-2">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<div>
						<h3 class="text-sm font-semibold text-foreground">
							Quota % Trajectory &amp; Forecast to Reset
						</h3>
						<p class="text-[11px] text-muted-foreground">
							Waking-hours-aware projection ({activeTZ}) — click any bucket below to inspect low / expected / sprint cone.
						</p>
					</div>
					<div class="flex flex-wrap items-center gap-2">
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
							{#if hasMonthlyAny}
								<button
									type="button"
									aria-pressed={quotaWindow === 'monthly'}
									onclick={() => (quotaWindow = 'monthly')}
									class={`cursor-pointer rounded-full px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
										quotaWindow === 'monthly' ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:text-foreground'
									}`}
								>
									Monthly
								</button>
							{/if}
						</div>

						{#if trajectoryBucketOptions.length > 0}
							<Select
								id="trajectory-bucket-select"
								name="trajectory-bucket"
								aria-label="Filter trajectory by bucket"
								bind:value={selectedBucketKey}
								class="h-7 min-h-0 px-2 py-0.5 text-[11px]"
							>
								<option value="all">All buckets</option>
								{#each trajectoryBucketOptions as opt (opt.key)}
									<option value={opt.key}>{opt.shortLabel}</option>
								{/each}
							</Select>
						{/if}

						{#if selectedBucketKey !== 'all' && activeFocusedProb}
							<button
								type="button"
								aria-pressed={useMonteCarloCone}
								onclick={() => (useMonteCarloCone = !useMonteCarloCone)}
								class={`cursor-pointer rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
									useMonteCarloCone
										? 'border-primary bg-primary/10 text-foreground'
										: 'border-border bg-surface text-muted-foreground hover:text-foreground'
								}`}
							>
								Polars P10/P50/P90
							</button>
						{/if}

						{#if selectedBucketKey !== 'all' && quotaWindow === 'weekly'}
							<button
								type="button"
								aria-pressed={showLastCycleGhost}
								onclick={() => (showLastCycleGhost = !showLastCycleGhost)}
								class={`cursor-pointer rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
									showLastCycleGhost
										? 'border-primary bg-primary/10 text-foreground'
										: 'border-border bg-surface text-muted-foreground hover:text-foreground'
								}`}
							>
								Last wk ghost
							</button>
						{/if}
					</div>
				</div>

				<div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px] text-muted-foreground">
					{#if selectedBucketKey === 'all'}
						{#each trajectoryBucketOptions as opt (opt.key)}
							<span class="inline-flex items-center gap-1">
								<span class="h-2 w-2 rounded-full" style={`background: ${opt.color};`}></span>
								{opt.shortLabel}
							</span>
						{/each}
						<span class="inline-flex items-center gap-1 border-l border-border pl-2">
							<span class="inline-block h-0 w-3 border-t-[1.5px] border-dashed border-muted-foreground"></span>
							Expected to reset
						</span>
					{:else}
						<span class="inline-flex items-center gap-1">
							<span class="inline-block h-0 w-3 border-t-2 border-foreground"></span>
							Actual
						</span>
						<span class="inline-flex items-center gap-1">
							<span class="inline-block h-0 w-3 border-t-2 border-dashed border-primary"></span>
							{useMonteCarloCone && activeFocusedProb ? 'P50 median' : 'Expected'}
						</span>
						<span class="inline-flex items-center gap-1">
							<span class="inline-block h-0 w-3 border-t-[1.5px] border-dashed" style="border-color: var(--chart-reasoning);"></span>
							{useMonteCarloCone && activeFocusedProb ? 'P90 (fast)' : 'Sprint (high)'}
						</span>
						<span class="inline-flex items-center gap-1">
							<span class="inline-block h-0 w-3 border-t border-dotted border-muted-foreground"></span>
							{useMonteCarloCone && activeFocusedProb ? 'P10 (calm)' : 'Conservative (low)'}
						</span>
						<span class="inline-flex items-center gap-1">
							<span class="inline-block h-0 w-3 border-t-[1.5px] border-dashed" style="border-color: var(--chart-cached);"></span>
							Ideal waking pace
						</span>
						{#if staticQuotaModel.hasGhost}
							<span class="inline-flex items-center gap-1">
								<span class="inline-block h-0 w-3 border-t border-dotted border-muted-foreground opacity-60"></span>
								Last wk
							</span>
						{/if}
					{/if}
				</div>
			</div>

			<div class="h-60 w-full">
				{#if staticLoading && !staticData}
					<div class="loading-shimmer h-full w-full rounded-lg"></div>
				{:else if staticQuotaModel.rows.length > 0 && staticQuotaModel.series.length > 0}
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
						series={staticQuotaModel.series}
					/>
				{:else}
					<div class="flex h-full items-center justify-center text-xs text-muted-foreground">
						No {quotaWindow} quota trajectory points recorded yet.
					</div>
				{/if}
			</div>

			{#if activeFocusedProb && useMonteCarloCone}
				<div class="grid gap-2 rounded-xl border border-border bg-surface p-3 text-xs tabular-nums sm:grid-cols-4">
					<div>
						<div class="text-[10px] text-muted-foreground">P(Hit 100% before reset)</div>
						<div class="mt-0.5 flex items-center gap-1.5 font-semibold text-foreground">
							<span>{activeFocusedProb.hit_100_probability.toFixed(1)}%</span>
							<Badge
								variant={activeFocusedProb.hit_100_probability >= 65
									? 'danger'
									: activeFocusedProb.hit_100_probability >= 30
										? 'warning'
										: 'success'}
							>
								Polars MC
							</Badge>
						</div>
					</div>
					<div>
						<div class="text-[10px] text-muted-foreground">End range (P10 / P50 / P90)</div>
						<div class="mt-0.5 font-semibold text-foreground">
							{activeFocusedProb.p10_end_pct.toFixed(0)}% / {activeFocusedProb.p50_end_pct.toFixed(0)}% / {activeFocusedProb.p90_end_pct.toFixed(0)}%
						</div>
					</div>
					<div>
						<div class="text-[10px] text-muted-foreground">Likely cap timing</div>
						<div class="mt-0.5 font-semibold text-foreground">
							{#if activeFocusedProb.p50_hit_hours && activeFocusedProb.p50_hit_hours > 0}
								P50 ~{formatHours(activeFocusedProb.p50_hit_hours)}
								{#if activeFocusedProb.p90_hit_hours && activeFocusedProb.p90_hit_hours > 0}
									<span class="font-normal text-muted-foreground"> (P90 {formatHours(activeFocusedProb.p90_hit_hours)})</span>
								{/if}
							{:else if activeFocusedProb.p90_hit_hours && activeFocusedProb.p90_hit_hours > 0}
								P90 ~{formatHours(activeFocusedProb.p90_hit_hours)}
							{:else}
								Unlikely to cap
							{/if}
						</div>
					</div>
					<div>
						<div class="text-[10px] text-muted-foreground">Expected unused</div>
						<div class="mt-0.5 font-semibold text-foreground">
							~{activeFocusedProb.expected_unused_pct.toFixed(0)}%
							{#if activeFocusedProb.diagnostics}
								<span class="font-normal text-muted-foreground"> · σ={activeFocusedProb.diagnostics.regime_sigma.toFixed(2)}</span>
							{/if}
						</div>
					</div>
				</div>
			{:else if activeFocusedForecast && activeFocusedPace}
				<div class="grid gap-2 rounded-xl border border-border bg-surface p-3 text-xs tabular-nums sm:grid-cols-4">
					<div>
						<div class="text-[10px] text-muted-foreground">Projected at reset</div>
						<div class="mt-0.5 font-semibold text-foreground">
							{activeFocusedForecast.projected_at_reset_mid.toFixed(0)}%
							<span class="font-normal text-muted-foreground">
								({formatRange(activeFocusedForecast.projected_at_reset_low, activeFocusedForecast.projected_at_reset_high, 0, '%')})
							</span>
						</div>
					</div>
					<div>
						<div class="text-[10px] text-muted-foreground">Runway to 100%</div>
						<div class="mt-0.5 font-semibold text-foreground">
							{#if activeFocusedForecast.runway_hours_mid && activeFocusedForecast.runway_hours_mid > 0}
								~{formatHours(activeFocusedForecast.runway_hours_mid)}
								{#if activeFocusedForecast.runway_hours_low && activeFocusedForecast.runway_hours_low > 0}
									<span class="font-normal text-muted-foreground"> (sprint {formatHours(activeFocusedForecast.runway_hours_low)})</span>
								{/if}
							{:else if activeFocusedForecast.runway_hours_low && activeFocusedForecast.runway_hours_low > 0}
								Sprint {formatHours(activeFocusedForecast.runway_hours_low)}
							{:else}
								Won't cap
							{/if}
						</div>
					</div>
					<div>
						<div class="text-[10px] text-muted-foreground">Required pace</div>
						<div class="mt-0.5 font-semibold text-foreground">
							{#if (activeFocusedForecast.required_pct_per_day ?? 0) > 0}
								{activeFocusedForecast.required_pct_per_day?.toFixed(1)}%/d
								{#if (activeFocusedForecast.required_pct_per_wake_hr ?? 0) > 0}
									<span class="font-normal text-muted-foreground"> ({activeFocusedForecast.required_pct_per_wake_hr?.toFixed(1)}%/wake h)</span>
								{/if}
							{:else}
								On target
							{/if}
						</div>
					</div>
					<div class="flex flex-col justify-between gap-1">
						<div class="text-[10px] text-muted-foreground">Status · Est. unused</div>
						<div class="flex flex-wrap items-center gap-1.5">
							<Badge variant={activeFocusedPace.variant}>{activeFocusedPace.label}</Badge>
							{#if activeFocusedForecast.est_waste_at_reset_pct > 0}
								<span class="text-[11px] text-muted-foreground">~{activeFocusedForecast.est_waste_at_reset_pct.toFixed(0)}%</span>
							{/if}
						</div>
					</div>
				</div>
			{:else if forecastCards.length > 0}
				<div class="grid gap-2 sm:grid-cols-2">
					{#each forecastCards as item (`${item.key}|${item.fc.window}`)}
						<button
							type="button"
							onclick={() => (selectedBucketKey = item.key)}
							class="flex cursor-pointer flex-col gap-1 rounded-xl border border-border bg-surface p-2.5 text-left text-xs tabular-nums transition-colors hover:border-border-strong hover:bg-card"
						>
							<div class="flex items-center justify-between gap-2">
								<span class="truncate font-medium text-foreground">
									{item.fc.display_name} <span class="font-normal text-muted-foreground">({item.fc.bucket_group})</span>
								</span>
								<div class="flex items-center gap-1.5">
									{#if item.prob}
										<Badge
											variant={item.prob.hit_100_probability >= 65
												? 'danger'
												: item.prob.hit_100_probability >= 30
													? 'warning'
													: 'outline'}
										>
											{Math.round(item.prob.hit_100_probability)}% cap
										</Badge>
									{/if}
									<Badge variant={item.badge.variant}>{item.badge.label}</Badge>
								</div>
							</div>
							<div class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-muted-foreground">
								<span>
									At reset: <strong class="text-foreground">{item.fc.projected_at_reset_mid.toFixed(0)}%</strong>
									({formatRange(item.fc.projected_at_reset_low, item.fc.projected_at_reset_high, 0, '%')})
								</span>
								{#if item.fc.runway_hours_mid && item.fc.runway_hours_mid > 0}
									<span>· Cap in ~{formatHours(item.fc.runway_hours_mid)}</span>
								{:else if item.fc.est_waste_at_reset_pct >= 5}
									<span>· ~{item.fc.est_waste_at_reset_pct.toFixed(0)}% unused</span>
								{/if}
								{#if (item.fc.required_pct_per_day ?? 0) > 0}
									<span>· Req {item.fc.required_pct_per_day?.toFixed(0)}%/d</span>
								{/if}
							</div>
						</button>
					{/each}
				</div>
			{/if}
		</Card>

		<BurnProfileCard
			{probabilistic}
			refreshing={probRefreshing}
			{nowMs}
			onRefresh={onRefreshProbabilistic}
			onSelectBucket={(prov, bucket, win) => {
				quotaWindow = win;
				selectedBucketKey = `${prov}|${bucket}`;
			}}
		/>
	</div>
	{/if}

	{#if chartDeck === 'activity' || chartDeck === 'all'}
	<div class="grid gap-3 lg:grid-cols-12">
		<Card class="flex flex-col justify-between gap-3 p-4 lg:col-span-12">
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
				<div class="loading-shimmer h-36 w-full rounded-lg"></div>
			{:else}
				<div class="grid gap-4 md:grid-cols-12">
					<div class="md:col-span-7">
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

					<div class="md:col-span-5">
						<div class="mb-1.5 text-[11px] font-medium text-muted-foreground">Weekday cadence</div>
						<div class="grid grid-cols-7 gap-2">
							{#each weekdayBars as wb (wb.weekday)}
								<div class="flex flex-col items-center gap-1" title={`${wb.label}: ${formatTokens(wb.tokens)} tok (${wb.active_days} days)`}>
									<div class="flex h-20 w-full items-end rounded-md bg-surface p-1">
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
	{/if}
</section>
