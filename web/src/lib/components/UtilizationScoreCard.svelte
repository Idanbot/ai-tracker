<script lang="ts">
	import { CalendarRange, Gauge } from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import { clampPercent, formatUSD } from '$lib/format';
	import type { UtilizationReport } from '$lib/types';

	interface Props {
		report: UtilizationReport;
		onOpenHistory: (provider?: string, bucket?: string) => void;
		onOpenSpecialResets?: () => void;
	}

	let { report, onOpenHistory, onOpenSpecialResets }: Props = $props();

	const scorePct = $derived(clampPercent(report.overall_score_pct));
	const ringRadius = 21;
	const ringCirc = 2 * Math.PI * ringRadius;
	const ringOffset = $derived(ringCirc * (1 - scorePct / 100));

	function scoreColor(pct: number): string {
		if (pct >= 80) return 'var(--chart-antigravity)';
		if (pct >= 55) return 'var(--primary)';
		if (pct >= 30) return 'var(--chart-reasoning)';
		return 'var(--destructive)';
	}

	function gradeVariant(pct: number): 'success' | 'info' | 'warning' | 'danger' | 'outline' {
		if (pct >= 75) return 'success';
		if (pct >= 55) return 'info';
		if (pct >= 30) return 'warning';
		if (pct > 0.5) return 'danger';
		return 'outline';
	}

	const overallColor = $derived(scoreColor(scorePct));
	const overallVariant = $derived(gradeVariant(scorePct));
</script>

<Card class="px-3.5 py-2.5 sm:px-4">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<div class="flex items-center gap-3">
			<div
				class="relative h-12 w-12 shrink-0"
				title="100% = maxing out every weekly & monthly plan limit; 0% = completely idle"
			>
				<svg viewBox="0 0 52 52" class="h-12 w-12 -rotate-90" aria-hidden="true">
					<circle
						cx="26"
						cy="26"
						r={ringRadius}
						fill="none"
						stroke="var(--track-bg)"
						stroke-width="4.5"
					/>
					<circle
						cx="26"
						cy="26"
						r={ringRadius}
						fill="none"
						stroke={overallColor}
						stroke-width="4.5"
						stroke-linecap="round"
						stroke-dasharray={ringCirc}
						stroke-dashoffset={ringOffset}
						style="transition: stroke-dashoffset 450ms ease;"
					/>
				</svg>
				<div class="absolute inset-0 flex flex-col items-center justify-center leading-none tabular-nums">
					<span class="text-xs font-bold text-foreground">{Math.round(scorePct)}%</span>
					<span class="text-[8px] font-semibold text-muted-foreground">{report.grade}</span>
				</div>
			</div>

			<div class="min-w-0">
				<div class="flex flex-wrap items-center gap-1.5">
					<h3 class="flex items-center gap-1.5 text-sm font-semibold text-foreground">
						<Gauge class="h-3.5 w-3.5 text-accent" aria-hidden="true" />
						Plan Utilization
					</h3>
					<Badge variant={overallVariant}>{report.label}</Badge>
				</div>
				<p class="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-[11px] tabular-nums text-muted-foreground">
					<span>
						<strong class="text-foreground">{formatUSD(report.utilized_value_usd)}</strong> / {formatUSD(report.total_monthly_cost_usd)} mo
					</span>
					{#if report.unused_cost_usd >= 0.5}
						<span>· <span class="text-warning-fg">~{formatUSD(report.unused_cost_usd)} unused</span></span>
					{/if}
					<span>· avg {report.unweighted_score_pct.toFixed(0)}%</span>
					{#if (report.special_resets?.total_count ?? 0) > 0 && onOpenSpecialResets}
						<button
							type="button"
							onclick={onOpenSpecialResets}
							class="inline-flex cursor-pointer items-center gap-1 rounded-full border border-border bg-surface px-2 py-0.5 text-[10px] font-medium text-accent transition-colors hover:border-border-strong"
							title="Sudden goodwill & consumed credit resets (largest window only)"
						>
							+{Math.round(report.special_resets?.total_freed_pct ?? 0)}% bonus ({report.special_resets?.total_count} resets)
						</button>
					{/if}
				</p>
			</div>
		</div>

		<div class="flex flex-1 flex-wrap items-center justify-end gap-2">
			{#each report.by_provider as pu (pu.provider)}
				<button
					type="button"
					onclick={() => onOpenHistory(pu.provider)}
					class="flex min-w-32 cursor-pointer flex-col gap-1 rounded-lg border border-border bg-surface px-2.5 py-1.5 text-left text-xs tabular-nums transition-colors hover:border-border-strong hover:bg-card"
					title={`View weekly & monthly history for ${pu.display_name}`}
				>
					<div class="flex items-center justify-between gap-2">
						<span class="truncate text-[11px] font-medium text-foreground">{pu.display_name}</span>
						<span class="text-[11px] font-semibold text-foreground">{Math.round(pu.score_pct)}%</span>
					</div>
					<div class="h-1 w-full overflow-hidden rounded-full" style="background-color: var(--track-bg);">
						<div
							class="h-full rounded-full transition-[width] duration-300"
							style={`width: ${clampPercent(pu.score_pct)}%; background-color: ${scoreColor(pu.score_pct)};`}
						></div>
					</div>
				</button>
			{/each}

			<Button variant="outline" size="sm" onclick={() => onOpenHistory()}>
				<CalendarRange class="h-3.5 w-3.5" aria-hidden="true" />
				History
			</Button>
		</div>
	</div>
</Card>
