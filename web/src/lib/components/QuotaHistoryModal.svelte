<script lang="ts">
	import {
		ArrowLeft,
		ArrowRight,
		CalendarRange,
		ChevronLeft,
		ChevronRight,
		Eye,
		Gift,
		RefreshCw,
		Sparkles,
		Ticket,
		X
	} from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import { clampPercent, formatHours, formatTokens, formatUSD } from '$lib/format';
	import type {
		BucketPeriodHistory,
		BucketUtilization,
		PeriodHistoryPayload,
		QuotaPeriodEntry,
		SpecialResetEvent
	} from '$lib/types';

	interface Props {
		dialog: HTMLDialogElement | null;
		data: PeriodHistoryPayload | null;
		loading: boolean;
		selectedBucketKey: string;
		periodMode: 'weekly' | 'monthly';
		onReload: () => void;
		onReclassifySpecialReset?: (
			id: number,
			kind: 'goodwill' | 'user_credit' | 'early_unscheduled',
			note?: string
		) => Promise<void>;
	}

	let {
		dialog = $bindable(null),
		data,
		loading,
		selectedBucketKey = $bindable('all'),
		periodMode = $bindable('weekly'),
		onReload,
		onReclassifySpecialReset
	}: Props = $props();

	const SUMMARY_PAGE_SIZE = 4;
	const TABLE_PAGE_SIZE = 5;
	const SPECIAL_PAGE_SIZE = 5;

	let summaryPage = $state<number>(1);
	let tablePage = $state<number>(1);
	let specialPage = $state<number>(1);
	let specialProviderFilter = $state<string>('all');
	let updatingResetId = $state<number | null>(null);
	let inspectedCycle = $state<{ bucketKey: string; periodKey: string } | null>(null);
	let inspectedSpecialId = $state<number | null>(null);
	let specialNoteDraft = $state<string>('');

	function handleBackdropClick(e: MouseEvent) {
		if (e.target === dialog) {
			inspectedCycle = null;
			inspectedSpecialId = null;
			dialog?.close();
		}
	}

	function closeModal() {
		inspectedCycle = null;
		inspectedSpecialId = null;
		dialog?.close();
	}

	function bucketUtilFor(provider: string, bucketGroup: string): BucketUtilization | null {
		return (
			data?.utilization?.by_bucket.find(
				(u) => u.provider === provider && u.bucket_group === bucketGroup
			) ?? null
		);
	}

	const bucketTabs = $derived.by(() => {
		const list = data?.buckets ?? [];
		const provCount = new Map<string, number>();
		for (const b of list) {
			provCount.set(b.provider, (provCount.get(b.provider) ?? 0) + 1);
		}
		return list.map((b) => {
			const multi = (provCount.get(b.provider) ?? 1) > 1;
			const util = bucketUtilFor(b.provider, b.bucket_group);
			return {
				key: `${b.provider}|${b.bucket_group}`,
				provider: b.provider,
				bucket: b.bucket_group,
				label: multi ? `${b.display_name} · ${b.bucket_group}` : b.display_name,
				score: util ? Math.round(util.score_pct) : null
			};
		});
	});

	// If opened with a provider-only key (e.g. 'antigravity'), resolve to its first concrete bucket
	// so focused mode always renders exactly ONE compact bucket with zero scrolling.
	$effect(() => {
		if (
			selectedBucketKey !== 'all' &&
			selectedBucketKey !== '__special__' &&
			!selectedBucketKey.includes('|') &&
			bucketTabs.length > 0
		) {
			const first = bucketTabs.find((t) => t.provider === selectedBucketKey);
			if (first) {
				selectedBucketKey = first.key;
			}
		}
	});

	// Reset pagination & inspector cleanly whenever filter or period window changes.
	$effect(() => {
		const _watch = `${selectedBucketKey}|${periodMode}|${specialProviderFilter}`;
		if (_watch) {
			tablePage = 1;
			summaryPage = 1;
			specialPage = 1;
			inspectedCycle = null;
			inspectedSpecialId = null;
		}
	});

	const allSpecialResets = $derived<SpecialResetEvent[]>(data?.special_resets ?? []);
	const specialProviders = $derived.by(() => {
		const set = new Set<string>();
		for (const sr of allSpecialResets) set.add(sr.provider);
		return Array.from(set).sort();
	});
	const filteredSpecialResets = $derived.by(() => {
		if (specialProviderFilter === 'all') return allSpecialResets;
		return allSpecialResets.filter((sr) => sr.provider === specialProviderFilter);
	});
	const specialTotalPages = $derived(
		Math.max(1, Math.ceil(filteredSpecialResets.length / SPECIAL_PAGE_SIZE))
	);
	const pagedSpecialResets = $derived(
		filteredSpecialResets.slice(
			(specialPage - 1) * SPECIAL_PAGE_SIZE,
			specialPage * SPECIAL_PAGE_SIZE
		)
	);
	const isSpecialTab = $derived(selectedBucketKey === '__special__');
	const inspectedSpecial = $derived<SpecialResetEvent | null>(
		inspectedSpecialId !== null
			? (allSpecialResets.find((sr) => sr.id === inspectedSpecialId) ?? null)
			: null
	);

	function openSpecialDetail(sr: SpecialResetEvent) {
		inspectedSpecialId = sr.id;
		specialNoteDraft = sr.note || '';
	}

	function specialKindMeta(kind: SpecialResetEvent['reset_kind']): {
		label: string;
		variant: 'success' | 'info' | 'warning';
	} {
		if (kind === 'goodwill') return { label: 'Goodwill', variant: 'success' };
		if (kind === 'user_credit') return { label: 'Credit used', variant: 'info' };
		return { label: 'Early (≥1h)', variant: 'warning' };
	}

	async function handleReclassify(
		sr: SpecialResetEvent,
		kind: 'goodwill' | 'user_credit' | 'early_unscheduled',
		noteOverride?: string
	) {
		if (!onReclassifySpecialReset) return;
		const nextNote = noteOverride !== undefined ? noteOverride : sr.note || '';
		if (sr.reset_kind === kind && nextNote === (sr.note || '')) return;
		updatingResetId = sr.id;
		try {
			await onReclassifySpecialReset(sr.id, kind, nextNote);
		} finally {
			updatingResetId = null;
		}
	}

	function barColor(pct: number): string {
		if (pct >= 85) return 'var(--chart-antigravity)';
		if (pct >= 55) return 'var(--primary)';
		if (pct >= 25) return 'var(--chart-reasoning)';
		return 'var(--muted-foreground)';
	}

	function gradeVariant(score: number): 'success' | 'info' | 'warning' | 'danger' | 'outline' {
		if (score >= 75) return 'success';
		if (score >= 55) return 'info';
		if (score >= 30) return 'warning';
		if (score > 0.5) return 'danger';
		return 'outline';
	}

	function shortLabel(label: string): string {
		const cut = label.split(/[–-]/)[0]?.trim();
		return cut || label;
	}

	function formatDateTime(iso: string): string {
		const ms = Date.parse(iso);
		if (!Number.isFinite(ms)) return iso || '—';
		return new Date(ms).toLocaleString(undefined, {
			month: 'short',
			day: 'numeric',
			hour: '2-digit',
			minute: '2-digit'
		});
	}

	interface ComputedBucketSection {
		key: string;
		bh: BucketPeriodHistory;
		cycles: QuotaPeriodEntry[];
		trend: QuotaPeriodEntry[];
		recentPreview: QuotaPeriodEntry[];
		completedCount: number;
		avgPeak: number;
		avgUnused: number;
		bestPeak: number;
		lowPeak: number;
		util: BucketUtilization | null;
	}

	const allSections = $derived.by<ComputedBucketSection[]>(() => {
		return (data?.buckets ?? []).map((bh) => {
			const key = `${bh.provider}|${bh.bucket_group}`;
			const cycles: QuotaPeriodEntry[] =
				periodMode === 'monthly' ? (bh.monthly_cycles ?? []) : (bh.weekly_cycles ?? []);
			const completed = cycles.filter((c) => !c.is_current);
			const avgPeak =
				completed.length > 0
					? completed.reduce((acc, c) => acc + c.peak_used_pct, 0) / completed.length
					: cycles.length > 0
						? cycles[0].peak_used_pct
						: 0;
			const avgUnused =
				completed.length > 0
					? completed.reduce((acc, c) => acc + c.unused_pct, 0) / completed.length
					: cycles.length > 0
						? cycles[0].unused_pct
						: 0;
			const bestPeak =
				cycles.length > 0 ? cycles.reduce((m, c) => Math.max(m, c.peak_used_pct), 0) : 0;
			const lowPeak =
				completed.length > 0
					? completed.reduce((m, c) => Math.min(m, c.peak_used_pct), 100)
					: cycles.length > 0
						? cycles[0].peak_used_pct
						: 0;
			const trend = [...cycles].slice(0, 10).reverse();
			const util = bucketUtilFor(bh.provider, bh.bucket_group);
			return {
				key,
				bh,
				cycles,
				trend,
				recentPreview: cycles.slice(0, 3),
				completedCount: completed.length,
				avgPeak,
				avgUnused,
				bestPeak,
				lowPeak,
				util
			};
		});
	});

	const isSummaryMode = $derived(selectedBucketKey === 'all' && allSections.length > 1);
	const summaryTotalPages = $derived(Math.max(1, Math.ceil(allSections.length / SUMMARY_PAGE_SIZE)));
	const pagedSummarySections = $derived(
		allSections.slice((summaryPage - 1) * SUMMARY_PAGE_SIZE, summaryPage * SUMMARY_PAGE_SIZE)
	);

	const focusedSection = $derived.by<ComputedBucketSection | null>(() => {
		if (allSections.length === 0) return null;
		if (selectedBucketKey === 'all') return allSections[0];
		return allSections.find((s) => s.key === selectedBucketKey) ?? allSections[0];
	});

	const tableTotalPages = $derived(
		focusedSection ? Math.max(1, Math.ceil(focusedSection.cycles.length / TABLE_PAGE_SIZE)) : 1
	);
	const pagedCycles = $derived.by<QuotaPeriodEntry[]>(() => {
		if (!focusedSection) return [];
		const start = (tablePage - 1) * TABLE_PAGE_SIZE;
		return focusedSection.cycles.slice(start, start + TABLE_PAGE_SIZE);
	});

	const inspectedView = $derived.by(() => {
		if (!inspectedCycle) return null;
		const sec = allSections.find((s) => s.key === inspectedCycle?.bucketKey);
		if (!sec) return null;
		const idx = sec.cycles.findIndex((c) => c.period_key === inspectedCycle?.periodKey);
		if (idx < 0) return null;
		return {
			sec,
			cycle: sec.cycles[idx],
			idx,
			total: sec.cycles.length,
			hasNewer: idx > 0,
			hasOlder: idx < sec.cycles.length - 1
		};
	});

	function openCycleDetail(bucketKey: string, periodKey: string) {
		inspectedCycle = { bucketKey, periodKey };
	}

	function stepInspectedCycle(delta: number) {
		if (!inspectedView) return;
		const nextIdx = inspectedView.idx + delta;
		if (nextIdx >= 0 && nextIdx < inspectedView.sec.cycles.length) {
			inspectedCycle = {
				bucketKey: inspectedView.sec.key,
				periodKey: inspectedView.sec.cycles[nextIdx].period_key
			};
		}
	}
</script>

<dialog
	bind:this={dialog}
	onclick={handleBackdropClick}
	onclose={() => {
		inspectedCycle = null;
		inspectedSpecialId = null;
	}}
	aria-labelledby="history-dialog-title"
	class="app-dialog m-auto w-[min(96vw,68rem)] rounded-2xl border border-border bg-card text-card-foreground shadow-2xl"
>
	<!-- Ultra-compact pinned header -->
	<div class="border-b border-border px-4 py-2.5">
		<div class="flex flex-wrap items-center justify-between gap-2">
			<div class="flex flex-wrap items-center gap-2">
				<h2 id="history-dialog-title" class="flex items-center gap-1.5 text-sm font-semibold text-foreground sm:text-base">
					<CalendarRange class="h-4 w-4 text-accent" aria-hidden="true" />
					Historical Weekly &amp; Monthly Usage
				</h2>
				{#if data?.utilization}
					<div class="flex items-center gap-1.5 rounded-full border border-border bg-surface px-2.5 py-0.5 text-[11px] tabular-nums">
						<span class="text-muted-foreground">Score:</span>
						<strong class="text-accent">{data.utilization.overall_score_pct.toFixed(1)}%</strong>
						<Badge variant={gradeVariant(data.utilization.overall_score_pct)}>
							{data.utilization.grade}
						</Badge>
						<span class="hidden text-muted-foreground md:inline">
							· {formatUSD(data.utilization.utilized_value_usd, 0)}/{formatUSD(data.utilization.total_monthly_cost_usd, 0)} mo
						</span>
					</div>
				{/if}
			</div>

			<div class="flex items-center gap-1.5">
				{#if isSpecialTab}
					<Badge variant="outline">Largest window only</Badge>
				{:else}
					<div
						class="flex items-center gap-0.5 rounded-full border border-border bg-surface p-0.5"
						role="group"
						aria-label="History cycle type"
					>
						<button
							type="button"
							aria-pressed={periodMode === 'weekly'}
							onclick={() => (periodMode = 'weekly')}
							class={`cursor-pointer rounded-full px-2.5 py-0.5 text-xs font-medium transition-colors ${
								periodMode === 'weekly'
									? 'bg-primary text-primary-foreground'
									: 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Weekly
						</button>
						<button
							type="button"
							aria-pressed={periodMode === 'monthly'}
							onclick={() => (periodMode = 'monthly')}
							class={`cursor-pointer rounded-full px-2.5 py-0.5 text-xs font-medium transition-colors ${
								periodMode === 'monthly'
									? 'bg-primary text-primary-foreground'
									: 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Monthly
						</button>
					</div>
				{/if}

				<Button variant="outline" size="icon" aria-label="Refresh history" title="Refresh" onclick={onReload} disabled={loading}>
					<RefreshCw class={`h-3.5 w-3.5 ${loading ? 'spin-sync' : ''}`} aria-hidden="true" />
				</Button>
				<Button variant="ghost" size="icon" aria-label="Close history modal" onclick={closeModal}>
					<X class="h-4 w-4" aria-hidden="true" />
				</Button>
			</div>
		</div>

		{#if bucketTabs.length > 0}
			<div class="mt-2 flex flex-wrap items-center gap-1.5" role="tablist" aria-label="Filter history by bucket">
				{#if bucketTabs.length > 1}
					<button
						type="button"
						role="tab"
						aria-selected={selectedBucketKey === 'all'}
						onclick={() => (selectedBucketKey = 'all')}
						class={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
							selectedBucketKey === 'all'
								? 'border-primary bg-primary text-primary-foreground'
								: 'border-border bg-surface text-muted-foreground hover:border-border-strong hover:text-foreground'
						}`}
					>
						All ({bucketTabs.length})
					</button>
				{/if}
				{#each bucketTabs as tab (tab.key)}
					<button
						type="button"
						role="tab"
						aria-selected={selectedBucketKey === tab.key}
						onclick={() => (selectedBucketKey = tab.key)}
						class={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium tabular-nums transition-colors ${
							selectedBucketKey === tab.key
								? 'border-primary bg-primary text-primary-foreground'
								: 'border-border bg-surface text-muted-foreground hover:border-border-strong hover:text-foreground'
						}`}
					>
						<span>{tab.label}</span>
						{#if tab.score !== null}
							<span class={`text-[10px] ${selectedBucketKey === tab.key ? 'opacity-90' : 'text-accent'}`}>
								{tab.score}%
							</span>
						{/if}
					</button>
				{/each}
				<button
					type="button"
					role="tab"
					aria-selected={isSpecialTab}
					onclick={() => (selectedBucketKey = '__special__')}
					class={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium tabular-nums transition-colors ${
						isSpecialTab
							? 'border-primary bg-primary text-primary-foreground'
							: 'border-border bg-surface text-muted-foreground hover:border-border-strong hover:text-foreground'
					}`}
				>
					<Gift class="h-3 w-3" aria-hidden="true" />
					<span>Special Resets</span>
					<span class={`text-[10px] ${isSpecialTab ? 'opacity-90' : 'text-accent'}`}>
						{allSpecialResets.length}
					</span>
				</button>
			</div>
		{/if}
	</div>

	<!-- ZERO-SCROLL COMPACT BODY (pagination + sub-modal inspector instead of scrolling) -->
	<div class="overflow-hidden px-4 py-3">
		{#if loading && !data}
			<div class="flex items-center justify-center gap-2 rounded-xl border border-border bg-surface py-10 text-xs text-muted-foreground">
				<span class="buffer-ring !h-4 !w-4" aria-hidden="true"></span>
				Loading historical weekly &amp; monthly usage…
			</div>
		{:else if allSections.length === 0}
			<div class="rounded-xl border border-border bg-surface py-10 text-center text-xs text-muted-foreground">
				No historical quota cycles recorded yet.
			</div>
		{:else if isSpecialTab && inspectedSpecial}
			<!-- SPECIAL RESET DETAIL SUB-VIEW (zero-scroll inspector + note + 3-way reclassify) -->
			<div class="space-y-3">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<div class="flex flex-wrap items-center gap-2">
						<Button variant="outline" size="sm" onclick={() => (inspectedSpecialId = null)}>
							<ArrowLeft class="h-3.5 w-3.5" aria-hidden="true" />
							Back
						</Button>
						<Badge variant={specialKindMeta(inspectedSpecial.reset_kind).variant}>
							{specialKindMeta(inspectedSpecial.reset_kind).label}
						</Badge>
						<span class="text-sm font-semibold capitalize text-foreground">
							{inspectedSpecial.provider}
						</span>
						<span class="text-xs text-muted-foreground">
							({inspectedSpecial.bucket_group} · {inspectedSpecial.window_type} window)
						</span>
						<Badge variant="outline">{inspectedSpecial.confidence}</Badge>
					</div>
					<span class="text-xs tabular-nums text-muted-foreground">
						Detected {formatDateTime(inspectedSpecial.ts)}
					</span>
				</div>

				<div class="grid gap-2.5 text-xs tabular-nums sm:grid-cols-3">
					<div class="rounded-xl border border-border bg-surface p-3">
						<div class="text-[10px] text-muted-foreground">Usage Freed</div>
						<div class="mt-0.5 text-base font-semibold text-success-fg">
							+{inspectedSpecial.freed_pct.toFixed(1)}%
							<span class="text-xs font-normal text-muted-foreground">
								({inspectedSpecial.prev_used_pct.toFixed(1)}% → {inspectedSpecial.new_used_pct.toFixed(1)}%)
							</span>
						</div>
					</div>
					<div class="rounded-xl border border-border bg-surface p-3">
						<div class="text-[10px] text-muted-foreground">Early Before Scheduled Reset</div>
						<div class="mt-0.5 text-base font-semibold text-foreground">
							{inspectedSpecial.early_by_hours >= 1
								? `${inspectedSpecial.early_by_hours.toFixed(1)}h early`
								: 'Consumed reset credit'}
						</div>
					</div>
					<div class="rounded-xl border border-border bg-surface p-3">
						<div class="text-[10px] text-muted-foreground">Reset Credits</div>
						<div class="mt-0.5 text-base font-semibold text-foreground">
							{inspectedSpecial.prev_credits_count} → {inspectedSpecial.new_credits_count}
							{#if inspectedSpecial.credit_summary}
								<span class="block truncate text-[11px] font-normal text-muted-foreground">
									{inspectedSpecial.credit_summary}
								</span>
							{/if}
						</div>
					</div>
				</div>

				<div class="rounded-xl border border-border bg-surface p-3 text-xs">
					<div class="text-[10px] font-medium uppercase tracking-wide text-muted-foreground">
						Detection Evidence &amp; Reset Schedule
					</div>
					<p class="mt-1 text-foreground">{inspectedSpecial.reason || 'Largest-window unscheduled reset detected.'}</p>
					{#if inspectedSpecial.prev_reset_at || inspectedSpecial.new_reset_at}
						<div class="mt-1.5 text-[11px] tabular-nums text-muted-foreground">
							Known schedule:
							<span class="text-foreground">{formatDateTime(inspectedSpecial.prev_reset_at ?? '')}</span>
							→
							<span class="text-foreground">{formatDateTime(inspectedSpecial.new_reset_at ?? '')}</span>
						</div>
					{/if}
				</div>

				{#if onReclassifySpecialReset}
					<div class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3 py-2.5 text-xs">
						<div class="flex min-w-0 flex-1 items-center gap-2">
							<label for="special-reset-note" class="shrink-0 text-[11px] text-muted-foreground">Note</label>
							<input
								id="special-reset-note"
								type="text"
								bind:value={specialNoteDraft}
								placeholder="e.g. Holiday goodwill promo or manual reset credit"
								class="min-h-7 min-w-0 flex-1 rounded-md border border-border bg-card px-2.5 py-1 text-xs text-foreground placeholder:text-muted-foreground"
							/>
						</div>
						<div class="flex flex-wrap items-center gap-1.5">
							<Button
								variant={inspectedSpecial.reset_kind === 'goodwill' ? 'default' : 'outline'}
								size="sm"
								disabled={updatingResetId === inspectedSpecial.id}
								onclick={() => void handleReclassify(inspectedSpecial, 'goodwill', specialNoteDraft)}
							>
								<Gift class="h-3.5 w-3.5" aria-hidden="true" />
								Goodwill
							</Button>
							<Button
								variant={inspectedSpecial.reset_kind === 'user_credit' ? 'default' : 'outline'}
								size="sm"
								disabled={updatingResetId === inspectedSpecial.id}
								onclick={() => void handleReclassify(inspectedSpecial, 'user_credit', specialNoteDraft)}
							>
								<Ticket class="h-3.5 w-3.5" aria-hidden="true" />
								Credit Used
							</Button>
							<Button
								variant={inspectedSpecial.reset_kind === 'early_unscheduled' ? 'default' : 'outline'}
								size="sm"
								disabled={updatingResetId === inspectedSpecial.id}
								onclick={() => void handleReclassify(inspectedSpecial, 'early_unscheduled', specialNoteDraft)}
							>
								<Sparkles class="h-3.5 w-3.5" aria-hidden="true" />
								Early (≥1h)
							</Button>
						</div>
					</div>
				{/if}
			</div>
		{:else if isSpecialTab}
			<!-- ZERO-SCROLL PAGINATED SPECIAL RESETS TAB (Goodwill, Consumed Credits, >=1h Early Fallback) -->
			<div class="space-y-2.5">
				<div class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3 py-2 text-xs tabular-nums">
					<div class="flex flex-wrap items-center gap-2">
						<span class="inline-flex items-center gap-1 text-foreground">
							<Gift class="h-3.5 w-3.5 text-success-fg" aria-hidden="true" />
							Goodwill: <strong>{data?.special_resets_summary?.goodwill_count ?? 0}</strong>
						</span>
						<span class="text-muted-foreground">·</span>
						<span class="inline-flex items-center gap-1 text-foreground">
							<Ticket class="h-3.5 w-3.5 text-accent" aria-hidden="true" />
							Credits: <strong>{data?.special_resets_summary?.user_credit_count ?? 0}</strong>
						</span>
						<span class="text-muted-foreground">·</span>
						<span class="inline-flex items-center gap-1 text-foreground">
							<Sparkles class="h-3.5 w-3.5 text-warning-fg" aria-hidden="true" />
							Early (≥1h): <strong>{data?.special_resets_summary?.early_unscheduled_count ?? 0}</strong>
						</span>
						<span class="text-muted-foreground">·</span>
						<span class="text-muted-foreground">
							Bonus freed: <strong class="text-success-fg">+{Math.round(data?.special_resets_summary?.total_freed_pct ?? 0)}%</strong>
						</span>
					</div>

					{#if specialProviders.length > 1}
						<div class="flex items-center gap-1">
							<button
								type="button"
								onclick={() => (specialProviderFilter = 'all')}
								class={`cursor-pointer rounded-full border px-2 py-0.5 text-[10px] font-medium ${
									specialProviderFilter === 'all'
										? 'border-primary bg-primary text-primary-foreground'
										: 'border-border bg-card text-muted-foreground hover:text-foreground'
								}`}
							>
								All
							</button>
							{#each specialProviders as sp (sp)}
								<button
									type="button"
									onclick={() => (specialProviderFilter = sp)}
									class={`cursor-pointer rounded-full border px-2 py-0.5 text-[10px] font-medium capitalize ${
										specialProviderFilter === sp
											? 'border-primary bg-primary text-primary-foreground'
											: 'border-border bg-card text-muted-foreground hover:text-foreground'
									}`}
								>
									{sp}
								</button>
							{/each}
						</div>
					{/if}
				</div>

				{#if filteredSpecialResets.length === 0}
					<div class="rounded-xl border border-border bg-surface py-8 text-center text-xs text-muted-foreground">
						No goodwill, consumed credit, or ≥1h early largest-window resets tracked yet.
					</div>
				{:else}
					<div class="overflow-hidden rounded-xl border border-border bg-card">
						<table class="w-full table-fixed text-left text-xs tabular-nums">
							<caption class="sr-only">
								Sudden goodwill resets, user-consumed reset credits, and unscheduled early resets on largest quota windows.
							</caption>
							<thead class="border-b border-border bg-surface text-[11px] text-muted-foreground">
								<tr>
									<th scope="col" class="w-[24%] px-3 py-1.5 font-medium sm:w-[15%]">Type</th>
									<th scope="col" class="w-[26%] px-2 py-1.5 font-medium sm:w-[21%]">Provider / Window</th>
									<th scope="col" class="w-[22%] px-2 py-1.5 font-medium sm:w-[17%]">Usage Freed</th>
									<th scope="col" class="hidden px-2 py-1.5 text-right font-medium sm:table-cell sm:w-[12%]">Early By</th>
									<th scope="col" class="hidden px-2 py-1.5 text-right font-medium sm:table-cell sm:w-[15%]">Detected</th>
									<th scope="col" class="w-[28%] px-3 py-1.5 text-right font-medium sm:w-[20%]">Actions</th>
								</tr>
							</thead>
							<tbody class="divide-y divide-border">
								{#each pagedSpecialResets as sr (sr.id)}
									<tr class="hover-row" title={sr.reason || ''}>
										<td class="px-3 py-1.5">
											<Badge variant={specialKindMeta(sr.reset_kind).variant}>
												{specialKindMeta(sr.reset_kind).label}
											</Badge>
										</td>
										<td class="truncate px-2 py-1.5">
											<span class="font-medium capitalize text-foreground">{sr.provider}</span>
											<span class="text-[11px] text-muted-foreground"> · {sr.window_type}</span>
										</td>
										<td class="px-2 py-1.5">
											<span class="hidden text-muted-foreground md:inline">{sr.prev_used_pct.toFixed(0)}%→{sr.new_used_pct.toFixed(0)}%</span>
											<strong class="text-success-fg md:ml-1">+{sr.freed_pct.toFixed(0)}%</strong>
										</td>
										<td class="hidden px-2 py-1.5 text-right text-muted-foreground sm:table-cell">
											{sr.early_by_hours >= 1 ? `${sr.early_by_hours.toFixed(1)}h` : 'credit'}
										</td>
										<td class="hidden truncate px-2 py-1.5 text-right text-[11px] text-muted-foreground sm:table-cell">
											{formatDateTime(sr.ts)}
										</td>
										<td class="px-3 py-1.5 text-right">
											<div class="inline-flex items-center gap-1">
												{#if onReclassifySpecialReset}
													<button
														type="button"
														disabled={updatingResetId === sr.id || sr.reset_kind === 'goodwill'}
														onclick={() => void handleReclassify(sr, 'goodwill')}
														class={`cursor-pointer rounded border px-1.5 py-0.5 text-[10px] font-medium transition-colors ${
															sr.reset_kind === 'goodwill'
																? 'border-primary bg-primary/15 text-foreground'
																: 'border-border bg-surface text-muted-foreground hover:text-foreground'
														}`}
														title="Mark as provider goodwill reset"
													>
														Goodwill
													</button>
													<button
														type="button"
														disabled={updatingResetId === sr.id || sr.reset_kind === 'user_credit'}
														onclick={() => void handleReclassify(sr, 'user_credit')}
														class={`cursor-pointer rounded border px-1.5 py-0.5 text-[10px] font-medium transition-colors ${
															sr.reset_kind === 'user_credit'
																? 'border-primary bg-primary/15 text-foreground'
																: 'border-border bg-surface text-muted-foreground hover:text-foreground'
														}`}
														title="Mark as user-consumed reset credit"
													>
														Credit
													</button>
												{/if}
												<button
													type="button"
													onclick={() => openSpecialDetail(sr)}
													aria-label={`Inspect ${sr.provider} special reset`}
													title="Inspect reset details & edit note"
													class="inline-flex cursor-pointer items-center rounded border border-border bg-surface p-1 text-muted-foreground transition-colors hover:border-border-strong hover:text-foreground"
												>
													<Eye class="h-3 w-3" aria-hidden="true" />
												</button>
											</div>
										</td>
									</tr>
								{/each}
							</tbody>
						</table>

						<div class="flex items-center justify-between border-t border-border bg-surface/60 px-3 py-1.5 text-[11px] tabular-nums text-muted-foreground">
							<span>
								Largest window only (weekly/monthly; 5h excluded) · Showing {(specialPage - 1) * SPECIAL_PAGE_SIZE + 1}–{Math.min(specialPage * SPECIAL_PAGE_SIZE, filteredSpecialResets.length)} of {filteredSpecialResets.length}
							</span>
							{#if specialTotalPages > 1}
								<div class="flex items-center gap-1.5">
									<Button variant="outline" size="sm" disabled={specialPage <= 1} onclick={() => (specialPage -= 1)}>
										<ChevronLeft class="h-3.5 w-3.5" aria-hidden="true" />
										Prev
									</Button>
									<span class="px-1 font-medium text-foreground">{specialPage} / {specialTotalPages}</span>
									<Button variant="outline" size="sm" disabled={specialPage >= specialTotalPages} onclick={() => (specialPage += 1)}>
										Next
										<ChevronRight class="h-3.5 w-3.5" aria-hidden="true" />
									</Button>
								</div>
							{/if}
						</div>
					</div>
				{/if}
			</div>
		{:else if inspectedView}
			<!-- CYCLE DETAIL SUB-VIEW (replaces scrolling with focused single-cycle inspection) -->
			<div class="space-y-3">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<div class="flex flex-wrap items-center gap-2">
						<Button variant="outline" size="sm" onclick={() => (inspectedCycle = null)}>
							<ArrowLeft class="h-3.5 w-3.5" aria-hidden="true" />
							Back
						</Button>
						<div>
							<div class="flex flex-wrap items-center gap-1.5 text-sm font-semibold text-foreground">
								<span>{inspectedView.sec.bh.display_name}</span>
								<span class="text-xs font-normal text-muted-foreground">({inspectedView.sec.bh.bucket_group})</span>
								<span>·</span>
								<span class="text-accent">{inspectedView.cycle.period_label}</span>
								{#if inspectedView.cycle.is_current}
									<Badge variant="info">Current</Badge>
								{/if}
								{#if inspectedView.cycle.monthly_maxed_out}
									<Badge variant="success">Monthly capped</Badge>
								{/if}
							</div>
							<div class="text-[11px] tabular-nums text-muted-foreground">
								{formatDateTime(inspectedView.cycle.start_at)} → {formatDateTime(inspectedView.cycle.end_at)}
								({data?.timezone || 'UTC'})
							</div>
						</div>
					</div>

					<div class="flex items-center gap-1.5 text-xs tabular-nums">
						<Button
							variant="outline"
							size="sm"
							disabled={!inspectedView.hasNewer}
							onclick={() => stepInspectedCycle(-1)}
						>
							<ChevronLeft class="h-3.5 w-3.5" aria-hidden="true" />
							Newer
						</Button>
						<span class="px-1 text-[11px] text-muted-foreground">
							{inspectedView.idx + 1} / {inspectedView.total}
						</span>
						<Button
							variant="outline"
							size="sm"
							disabled={!inspectedView.hasOlder}
							onclick={() => stepInspectedCycle(1)}
						>
							Older
							<ChevronRight class="h-3.5 w-3.5" aria-hidden="true" />
						</Button>
					</div>
				</div>

				<!-- Utilization bar -->
				<div class="rounded-xl border border-border bg-surface p-3.5">
					<div class="mb-1.5 flex items-center justify-between text-xs tabular-nums">
						<span class="font-medium text-foreground">Peak Quota Utilized</span>
						<span>
							<strong class="text-base text-foreground">{inspectedView.cycle.peak_used_pct.toFixed(1)}%</strong>
							<span class="ml-1.5 text-muted-foreground">({inspectedView.cycle.unused_pct.toFixed(1)}% unused)</span>
						</span>
					</div>
					<div class="h-3 w-full overflow-hidden rounded-full" style="background-color: var(--track-bg);">
						<div
							class="h-full rounded-full transition-[width] duration-300"
							style={`width: ${clampPercent(inspectedView.cycle.peak_used_pct)}%; background-color: ${barColor(inspectedView.cycle.peak_used_pct)};`}
						></div>
					</div>
				</div>

				<!-- 6 Compact Metric Cards -->
				<div class="grid gap-2.5 text-xs tabular-nums sm:grid-cols-3">
					<div class="rounded-xl border border-border bg-surface p-3">
						<div class="text-[10px] text-muted-foreground">Tracked Tokens</div>
						<div class="mt-0.5 text-base font-semibold text-foreground">
							{inspectedView.cycle.tracked_tokens > 0 ? formatTokens(inspectedView.cycle.tracked_tokens) : '—'}
						</div>
					</div>
					<div class="rounded-xl border border-border bg-surface p-3">
						<div class="text-[10px] text-muted-foreground">API-Equiv Value</div>
						<div class="mt-0.5 text-base font-semibold text-success-fg">
							{inspectedView.cycle.api_equiv_usd > 0 ? formatUSD(inspectedView.cycle.api_equiv_usd) : '—'}
						</div>
					</div>
					<div class="rounded-xl border border-border bg-surface p-3">
						<div class="text-[10px] text-muted-foreground">Active Coding Time</div>
						<div class="mt-0.5 text-base font-semibold text-foreground">
							{inspectedView.cycle.active_days}d · {formatHours(inspectedView.cycle.active_hours)}
						</div>
					</div>
					<div class="rounded-xl border border-border bg-surface p-3">
						<div class="text-[10px] text-muted-foreground">
							{periodMode === 'monthly' ? 'Weekly Sub-Cycles' : 'Active 5h Windows'}
						</div>
						<div class="mt-0.5 text-base font-semibold text-foreground">
							{#if periodMode === 'monthly'}
								{inspectedView.cycle.weekly_cycles_count ?? 0} wk
							{:else}
								{inspectedView.cycle.five_hour_cycles_active ?? 0}× 5h
							{/if}
						</div>
					</div>
					<div class="rounded-xl border border-border bg-surface p-3">
						<div class="text-[10px] text-muted-foreground">Official Polls Recorded</div>
						<div class="mt-0.5 text-base font-semibold text-foreground">
							{inspectedView.cycle.snapshot_count}
						</div>
					</div>
					<div class="rounded-xl border border-border bg-surface p-3">
						<div class="text-[10px] text-muted-foreground">Special Resets / Bonus</div>
						<div class="mt-0.5 text-base font-semibold text-accent">
							{#if (inspectedView.cycle.special_resets_count ?? 0) > 0}
								+{Math.round(inspectedView.cycle.bonus_freed_pct ?? 0)}%
								<span class="text-xs font-normal text-muted-foreground">
									({inspectedView.cycle.special_resets_count}×{#if inspectedView.cycle.interrupted_early} · pace {Math.round(inspectedView.cycle.pace_normalized_pct ?? inspectedView.cycle.peak_used_pct)}%{/if})
								</span>
							{:else}
								None (scheduled)
							{/if}
						</div>
					</div>
				</div>
			</div>
		{:else if isSummaryMode}
			<!-- COMPACT 2x2 ALL-SUMMARY VIEW (4 cards per page, ZERO scroll) -->
			<div class="space-y-2.5">
				<div class="grid gap-2.5 md:grid-cols-2">
					{#each pagedSummarySections as sec (sec.key)}
						<div class="flex flex-col justify-between gap-2 rounded-xl border border-border bg-surface p-3">
							<div class="flex items-center justify-between gap-2">
								<div class="min-w-0">
									<div class="flex items-center gap-1.5">
										<h3 class="truncate text-xs font-semibold text-foreground sm:text-sm">
											{sec.bh.display_name}
										</h3>
										<span class="truncate text-[10px] text-muted-foreground">({sec.bh.bucket_group})</span>
										{#if sec.util}
											<Badge variant={gradeVariant(sec.util.score_pct)}>
												{sec.util.score_pct.toFixed(0)}% {sec.util.grade}
											</Badge>
										{/if}
									</div>
									<div class="mt-0.5 flex flex-wrap items-center gap-x-2 text-[10px] tabular-nums text-muted-foreground">
										<span>Avg <strong class="text-foreground">{sec.avgPeak.toFixed(0)}%</strong></span>
										<span>Best <strong class="text-foreground">{sec.bestPeak.toFixed(0)}%</strong></span>
										<span>Low <strong class="text-foreground">{sec.lowPeak.toFixed(0)}%</strong></span>
										<span>{sec.completedCount} done</span>
									</div>
								</div>

								<Button variant="outline" size="sm" onclick={() => (selectedBucketKey = sec.key)}>
									Details
									<ArrowRight class="h-3 w-3" aria-hidden="true" />
								</Button>
							</div>

							{#if sec.trend.length > 0}
								<div class="relative rounded-lg border border-border/70 bg-card px-2 pt-2 pb-1">
									<div
										class="pointer-events-none absolute right-2 left-2 border-t border-dashed border-muted-foreground/30"
										style="top: 24%;"
										aria-hidden="true"
									></div>
									<div class="flex h-12 items-end gap-1">
										{#each sec.trend as c (c.period_key)}
											<button
												type="button"
												onclick={() => openCycleDetail(sec.key, c.period_key)}
												class="group flex h-full flex-1 cursor-pointer flex-col items-center justify-end"
												title={`${c.period_label}: ${c.peak_used_pct.toFixed(1)}% peak · click for details`}
											>
												<span
													class={`w-full rounded-t-sm transition-opacity group-hover:opacity-80 ${c.is_current ? 'ring-1 ring-primary' : ''}`}
													style={`height: ${Math.max(c.peak_used_pct > 0 ? 10 : 5, clampPercent(c.peak_used_pct))}%; background-color: ${barColor(c.peak_used_pct)};`}
												></span>
											</button>
										{/each}
									</div>
								</div>
							{/if}

							{#if sec.recentPreview.length > 0}
								<div class="grid grid-cols-3 gap-1.5">
									{#each sec.recentPreview as c (c.period_key)}
										<button
											type="button"
											onclick={() => openCycleDetail(sec.key, c.period_key)}
											class="cursor-pointer rounded-md border border-border/60 bg-card px-2 py-1 text-left text-[10px] tabular-nums transition-colors hover:border-border-strong"
											title="Click to inspect full cycle details"
										>
											<div class="truncate text-muted-foreground">
												{shortLabel(c.period_label)}{c.is_current ? ' · now' : ''}
											</div>
											<div class="font-semibold text-foreground">{c.peak_used_pct.toFixed(0)}%</div>
										</button>
									{/each}
								</div>
							{/if}
						</div>
					{/each}
				</div>

				{#if summaryTotalPages > 1}
					<div class="flex items-center justify-between border-t border-border pt-2 text-xs tabular-nums text-muted-foreground">
						<span>
							Showing {(summaryPage - 1) * SUMMARY_PAGE_SIZE + 1}–{Math.min(summaryPage * SUMMARY_PAGE_SIZE, allSections.length)} of {allSections.length} buckets
						</span>
						<div class="flex items-center gap-1.5">
							<Button variant="outline" size="sm" disabled={summaryPage <= 1} onclick={() => (summaryPage -= 1)}>
								<ChevronLeft class="h-3.5 w-3.5" aria-hidden="true" />
								Prev
							</Button>
							<span class="px-1.5 font-medium text-foreground">{summaryPage} / {summaryTotalPages}</span>
							<Button variant="outline" size="sm" disabled={summaryPage >= summaryTotalPages} onclick={() => (summaryPage += 1)}>
								Next
								<ChevronRight class="h-3.5 w-3.5" aria-hidden="true" />
							</Button>
						</div>
					</div>
				{/if}
			</div>
		{:else if focusedSection}
			<!-- COMPACT SINGLE-BUCKET VIEW (KPI strip + compact chart + 5-row paginated table, ZERO scroll) -->
			<div class="space-y-2.5">
				<div class="grid gap-2.5 lg:grid-cols-12">
					<div class="grid grid-cols-2 gap-1.5 rounded-xl border border-border bg-surface p-2.5 text-xs tabular-nums lg:col-span-4">
						<div class="rounded-lg border border-border/70 bg-card px-2.5 py-1.5">
							<div class="text-[10px] text-muted-foreground">Score</div>
							<div class="font-semibold text-accent">
								{focusedSection.util ? `${focusedSection.util.score_pct.toFixed(0)}% (${focusedSection.util.grade})` : '—'}
							</div>
						</div>
						<div class="rounded-lg border border-border/70 bg-card px-2.5 py-1.5">
							<div class="text-[10px] text-muted-foreground">Avg peak</div>
							<div class="font-semibold text-foreground">{focusedSection.avgPeak.toFixed(1)}%</div>
						</div>
						<div class="rounded-lg border border-border/70 bg-card px-2.5 py-1.5">
							<div class="text-[10px] text-muted-foreground">Best / Low</div>
							<div class="font-semibold text-foreground">
								{focusedSection.bestPeak.toFixed(0)}% <span class="font-normal text-muted-foreground">/ {focusedSection.lowPeak.toFixed(0)}%</span>
							</div>
						</div>
						<div class="rounded-lg border border-border/70 bg-card px-2.5 py-1.5">
							<div class="text-[10px] text-muted-foreground">Avg unused</div>
							<div class="font-semibold text-muted-foreground">{focusedSection.avgUnused.toFixed(1)}%</div>
						</div>
					</div>

					<div class="flex flex-col justify-between rounded-xl border border-border bg-surface px-3 py-2 lg:col-span-8">
						<div class="mb-1 flex items-center justify-between text-[10px] text-muted-foreground">
							<span class="font-medium text-foreground">
								{focusedSection.bh.display_name} ({focusedSection.bh.bucket_group}) · Click any bar or row for details
							</span>
							<span>
								{#if periodMode === 'monthly'}
									{focusedSection.bh.has_monthly_window ? 'Native mo' : 'Weekly avg'} ·
								{/if}
								80% dashed
							</span>
						</div>
						{#if focusedSection.trend.length > 0}
							<div class="relative rounded-lg border border-border/70 bg-card px-2.5 pt-3.5 pb-1">
								<div
									class="pointer-events-none absolute right-2.5 left-2.5 border-t border-dashed border-muted-foreground/30"
									style="top: 28%;"
									aria-hidden="true"
								></div>
								<div class="flex h-16 items-end gap-1.5">
									{#each focusedSection.trend as c (c.period_key)}
										<button
											type="button"
											onclick={() => openCycleDetail(focusedSection.key, c.period_key)}
											class="group flex h-full flex-1 cursor-pointer flex-col items-center justify-end gap-0.5"
											title={`${c.period_label}: ${c.peak_used_pct.toFixed(1)}% peak · click for details`}
										>
											<span class="text-[9px] font-medium tabular-nums text-muted-foreground">
												{Math.round(c.peak_used_pct)}%
											</span>
											<span
												class={`w-full rounded-t-sm transition-opacity group-hover:opacity-80 ${c.is_current ? 'ring-1 ring-primary' : ''}`}
												style={`height: ${Math.max(c.peak_used_pct > 0 ? 10 : 5, clampPercent(c.peak_used_pct))}%; background-color: ${barColor(c.peak_used_pct)};`}
											></span>
										</button>
									{/each}
								</div>
								<div class="mt-1 flex justify-between gap-1 text-[9px] tabular-nums text-muted-foreground">
									{#each focusedSection.trend as c (c.period_key)}
										<span class="flex-1 truncate text-center">{shortLabel(c.period_label)}</span>
									{/each}
								</div>
							</div>
						{:else}
							<div class="flex h-16 items-center justify-center text-xs text-muted-foreground">
								No {periodMode} cycles recorded yet.
							</div>
						{/if}
					</div>
				</div>

				{#if focusedSection.cycles.length > 0}
					<div class="overflow-hidden rounded-xl border border-border bg-card">
						<table class="w-full table-fixed text-left text-xs tabular-nums">
							<caption class="sr-only">
								{focusedSection.bh.display_name} {focusedSection.bh.bucket_group} {periodMode} cycle history
							</caption>
							<thead class="border-b border-border bg-surface text-[11px] text-muted-foreground">
								<tr>
									<th scope="col" class="w-[27%] px-3 py-1.5 font-medium">Period</th>
									<th scope="col" class="w-[28%] px-3 py-1.5 font-medium">Peak Used</th>
									<th scope="col" class="w-[10%] px-2 py-1.5 text-right font-medium">Unused</th>
									<th scope="col" class="w-[14%] px-2 py-1.5 text-right font-medium">Activity</th>
									<th scope="col" class="w-[14%] px-2 py-1.5 text-right font-medium">Tokens / API</th>
									<th scope="col" class="w-[7%] px-2 py-1.5 text-right font-medium">
										<span class="sr-only">Inspect</span>
									</th>
								</tr>
							</thead>
							<tbody class="divide-y divide-border">
								{#each pagedCycles as c (c.period_key)}
									<tr
										class="hover-row cursor-pointer"
										onclick={() => openCycleDetail(focusedSection.key, c.period_key)}
									>
										<td class="truncate px-3 py-1.5">
											<span class="font-medium text-foreground">{c.period_label}</span>
											{#if c.is_current}
												<Badge variant="info" class="ml-1">Now</Badge>
											{/if}
											{#if (c.special_resets_count ?? 0) > 0}
												<Badge
													variant={(c.credit_resets_count ?? 0) > 0 ? 'info' : 'success'}
													class="ml-1"
												>
													+{Math.round(c.bonus_freed_pct ?? 0)}%
												</Badge>
											{/if}
										</td>
										<td class="px-3 py-1.5">
											<div class="flex items-center gap-2">
												<div class="h-2 flex-1 overflow-hidden rounded-full" style="background-color: var(--track-bg);">
													<div
														class="h-full rounded-full"
														style={`width: ${clampPercent(c.peak_used_pct)}%; background-color: ${barColor(c.peak_used_pct)};`}
													></div>
												</div>
												<strong class="w-10 text-right text-foreground">{c.peak_used_pct.toFixed(1)}%</strong>
											</div>
										</td>
										<td class="px-2 py-1.5 text-right text-muted-foreground">
											{c.unused_pct.toFixed(0)}%
										</td>
										<td class="truncate px-2 py-1.5 text-right text-muted-foreground">
											{#if periodMode === 'monthly' && (c.weekly_cycles_count ?? 0) > 0}
												{c.weekly_cycles_count} wk
											{:else if (c.five_hour_cycles_active ?? 0) > 0}
												{c.five_hour_cycles_active}× 5h
											{:else if c.active_days > 0}
												{c.active_days}d
											{:else}
												{c.snapshot_count}p
											{/if}
										</td>
										<td class="truncate px-2 py-1.5 text-right text-muted-foreground">
											{#if c.tracked_tokens > 0}
												<span class="text-foreground">{formatTokens(c.tracked_tokens)}</span>
											{:else}
												—
											{/if}
										</td>
										<td class="px-2 py-1.5 text-right">
											<button
												type="button"
												aria-label={`Inspect ${c.period_label}`}
												class="inline-flex cursor-pointer items-center rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
												onclick={(e) => {
													e.stopPropagation();
													openCycleDetail(focusedSection.key, c.period_key);
												}}
											>
												<Eye class="h-3.5 w-3.5" aria-hidden="true" />
											</button>
										</td>
									</tr>
								{/each}
							</tbody>
						</table>

						<!-- Compact pagination bar -->
						<div class="flex items-center justify-between border-t border-border bg-surface/60 px-3 py-1.5 text-[11px] tabular-nums text-muted-foreground">
							<span>
								Showing {(tablePage - 1) * TABLE_PAGE_SIZE + 1}–{Math.min(tablePage * TABLE_PAGE_SIZE, focusedSection.cycles.length)} of {focusedSection.cycles.length} {periodMode} cycle(s)
							</span>
							{#if tableTotalPages > 1}
								<div class="flex items-center gap-1.5">
									<Button variant="outline" size="sm" disabled={tablePage <= 1} onclick={() => (tablePage -= 1)}>
										<ChevronLeft class="h-3.5 w-3.5" aria-hidden="true" />
										Prev
									</Button>
									<span class="px-1 font-medium text-foreground">{tablePage} / {tableTotalPages}</span>
									<Button variant="outline" size="sm" disabled={tablePage >= tableTotalPages} onclick={() => (tablePage += 1)}>
										Next
										<ChevronRight class="h-3.5 w-3.5" aria-hidden="true" />
									</Button>
								</div>
							{/if}
						</div>
					</div>
				{/if}
			</div>
		{/if}
	</div>
</dialog>
