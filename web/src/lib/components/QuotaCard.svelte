<script lang="ts">
	import { CalendarRange, Flame, Gift, OctagonAlert, RefreshCw, ShieldAlert, SlidersHorizontal, Ticket } from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import Progress from '$lib/components/ui/progress/Progress.svelte';
	import {
		clampPercent,
		formatCountdown,
		formatHours,
		formatIntRange,
		formatPct,
		formatRange,
		formatTokens,
		sourceLabel
	} from '$lib/format';
	import type { BucketUtilization, BucketView, ConnectedClient, ProviderHealth, SpecialResetEvent } from '$lib/types';

	interface Props {
		bucket: BucketView;
		health: ProviderHealth | null;
		utilization?: BucketUtilization | null;
		recentSpecialReset?: SpecialResetEvent | null;
		clients: ConnectedClient[];
		liveState: 'polling' | 'error' | 'stale' | 'live';
		logErrors: number;
		logWarns: number;
		nowMs: number;
		polling: boolean;
		onCalibrate: (b: BucketView) => void;
		onOpenHistory: (b: BucketView) => void;
		onOpenSpecialResets?: () => void;
		onOpenProviderInfo?: (provider: string) => void;
		onPoll: (provider: string) => void;
		onRetryAuth: (provider: string) => void;
		onOpenLogs: (provider: string, level: string) => void;
	}

	let {
		bucket: b,
		health,
		utilization = null,
		recentSpecialReset = null,
		clients,
		liveState,
		logErrors,
		logWarns,
		nowMs,
		polling,
		onCalibrate,
		onOpenHistory,
		onOpenSpecialResets,
		onOpenProviderInfo,
		onPoll,
		onRetryAuth,
		onOpenLogs
	}: Props = $props();

	const estMonthly = $derived(b.estimated_monthly_pct ?? b.used_monthly_pct);
	const isLimitHit = $derived(
		Boolean(b.limit_hit) ||
			(b.has_monthly_window && estMonthly >= 99.5) ||
			(b.has_weekly_window && b.estimated_weekly_pct >= 99.5) ||
			(b.has_5h_window && b.estimated_5h_pct >= 99.5)
	);
	const ratio5hW = $derived(b.planner.ratio_5h_to_weekly ?? b.ratios?.five_h_to_weekly ?? null);
	const ratioWMo = $derived(b.monthly_planner?.ratio_weekly_to_monthly ?? b.ratios?.weekly_to_monthly ?? null);
	const ratio5hMo = $derived(b.monthly_planner?.ratio_5h_to_monthly ?? b.ratios?.five_h_to_monthly ?? null);
	const feasibilityMeta = $derived.by(() => {
		switch (b.planner.feasibility) {
			case 'on_target':
				return { label: 'On target', variant: 'success' as const };
			case 'can_deplete':
				return { label: 'Can deplete', variant: 'success' as const };
			case 'tight':
				return { label: 'Tight window', variant: 'warning' as const };
			case 'impossible':
				return {
					label:
						(b.planner.min_waste_at_reset_pct ?? 0) > 0
							? `~${Math.round(b.planner.min_waste_at_reset_pct ?? 0)}%+ leftover`
							: 'Cannot deplete',
					variant: 'danger' as const
				};
			default:
				return null;
		}
	});
	const monthlySpanText = $derived.by(() => {
		const mp = b.monthly_planner;
		if (!mp || mp.pct_to_burn <= 0) return '';
		if (mp.span_full_weeks > 0 && mp.span_remainder_days > 0) {
			return `${mp.span_full_weeks}w+${mp.span_remainder_days}d`;
		}
		if (mp.span_full_weeks > 0) return `${mp.span_full_weeks}w`;
		return `${Math.max(1, Math.round(mp.span_days_needed))}d`;
	});

	const outdatedHostInfo = $derived.by(() => {
		if (!health?.update_available) return null;
		const outdated = (health.host_versions ?? []).filter((hv) => hv.update_available);
		if (outdated.length > 0) {
			const first = outdated[0];
			const where =
				outdated.length === 1
					? `${first.host_id} (${first.host_role})`
					: `${first.host_id} +${outdated.length - 1}`;
			const tooltip = outdated
				.map(
					(hv) =>
						`${hv.host_id} (${hv.host_role}): ${hv.installed_version} → ${hv.latest_version ?? health.latest_cli_version ?? ''}${hv.update_hint ? ` · ${hv.update_hint}` : ''}`
				)
				.join('\n');
			return {
				label: `Update on ${where}: ${first.installed_version} → ${first.latest_version ?? health.latest_cli_version ?? ''}`,
				tooltip
			};
		}
		const host = health.checked_host_id || 'hub';
		return {
			label: `Update on ${host}: ${health.installed_cli_version} → ${health.latest_cli_version}`,
			tooltip: `Machine: ${host} (${health.installed_cli_version} → ${health.latest_cli_version})`
		};
	});
	const isActive5m = $derived(Boolean(b.active_last_5m));
	const limitResetAt = $derived(
		b.limit_hit_window === 'monthly'
			? b.reset_monthly_at
			: b.limit_hit_window === 'weekly'
				? b.reset_weekly_at
				: b.reset_5h_at
	);
	const activeTooltip = $derived(
		`${b.recent_events_5m ?? 0} event(s) · ${formatTokens(b.recent_tokens_5m ?? 0)} tok in last 5m${b.active_model ? ` · ${b.active_model}` : ''}`
	);

	// Compact radial gauge representing the primary bottleneck window (or hit window).
	const ringPct = $derived(
		clampPercent(
			b.limit_hit_window === '5h'
				? b.estimated_5h_pct
				: b.has_weekly_window
					? b.estimated_weekly_pct
					: b.estimated_5h_pct
		)
	);
	const ringLabel = $derived(
		b.limit_hit_window === '5h' ? '5H' : b.has_weekly_window ? 'WK' : '5H'
	);
	const ringRadius = 18;
	const ringCirc = 2 * Math.PI * ringRadius;
	const ringOffset = $derived(ringCirc * (1 - ringPct / 100));
	const ringColor = $derived(
		isLimitHit || ringPct >= 90
			? 'var(--destructive)'
			: ringPct >= 75
				? 'var(--chart-reasoning)'
				: 'var(--primary)'
	);
</script>

<Card
	class={`flex flex-col justify-between gap-3 p-4 ${isLimitHit ? 'card-limit-hit' : ''}`}
>
	<div class="space-y-3">
		<div class="flex flex-wrap items-start justify-between gap-2">
			<div class="flex items-start gap-2.5">
				<div class="relative h-11 w-11 shrink-0" aria-hidden="true">
					{#if !isLimitHit && isActive5m}
						<span class="gauge-active-orbit"></span>
					{/if}
					<svg viewBox="0 0 44 44" class="relative h-11 w-11 -rotate-90 overflow-visible">
						{#if isLimitHit}
							<circle
								cx="22"
								cy="22"
								r="20.5"
								fill="none"
								stroke="var(--destructive)"
								stroke-width="1.5"
								class="gauge-limit-halo"
							/>
							<circle
								cx="22"
								cy="22"
								r="20"
								fill="none"
								stroke="var(--destructive)"
								stroke-width="1.5"
								class="gauge-limit-ripple"
							/>
						{/if}
						<circle
							cx="22"
							cy="22"
							r={ringRadius}
							fill="none"
							stroke="var(--track-bg)"
							stroke-width="4"
						/>
						<circle
							cx="22"
							cy="22"
							r={ringRadius}
							fill="none"
							stroke={ringColor}
							stroke-width="4"
							stroke-linecap="round"
							stroke-dasharray={ringCirc}
							stroke-dashoffset={ringOffset}
							style="transition: stroke-dashoffset 450ms ease;"
						/>
					</svg>
					<span
						class="absolute inset-0 flex flex-col items-center justify-center text-[10px] leading-none font-semibold tabular-nums text-foreground"
					>
						<span>{Math.round(ringPct)}%</span>
						<span class="text-[8px] font-normal text-muted-foreground">{ringLabel}</span>
					</span>
				</div>

				<div>
					<div class="flex flex-wrap items-center gap-2">
						{#if liveState === 'polling'}
							<span class="inline-flex items-center gap-1.5 text-xs font-medium text-accent">
								<span class="buffer-ring !h-3 !w-3" aria-hidden="true"></span>
								Polling
							</span>
						{:else if liveState === 'error'}
							<span class="inline-flex items-center gap-1.5 text-xs font-medium text-danger-fg">
								<span class="live-dot" aria-hidden="true">
									<span class="live-dot-ring bg-[#f87171]"></span>
									<span class="live-dot-core bg-[#f87171]"></span>
								</span>
								Issue
							</span>
						{:else if liveState === 'stale'}
							<span class="inline-flex items-center gap-1.5 text-xs font-medium text-warning-fg">
								<span class="live-dot" aria-hidden="true">
									<span class="live-dot-core bg-[#fbbf24]"></span>
								</span>
								Idle
							</span>
						{:else}
							<span class="inline-flex items-center gap-1.5 text-xs font-medium text-success-fg">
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

					<div class="mt-1 flex flex-wrap items-center gap-1">
						<Badge variant="info">{sourceLabel(b.source)}</Badge>
						{#if isLimitHit}
							<span
								class="semantic-danger inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-semibold tracking-wide"
							>
								<OctagonAlert class="h-3 w-3 shrink-0" aria-hidden="true" />
								LIMIT HIT ({b.limit_hit_window || ringLabel}){#if limitResetAt} · {formatCountdown(limitResetAt, nowMs)}{/if}
							</span>
						{/if}
						{#if isActive5m && !isLimitHit}
							<span
								title={activeTooltip}
								class="semantic-warning inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-semibold"
							>
								<Flame class="h-3 w-3 shrink-0" aria-hidden="true" />
								Working · 5m
							</span>
						{/if}
						{#if b.external_weekly_pct > 0 || b.external_5h_pct > 0}
							<Badge variant="warning">
								External: {formatPct(Math.max(b.external_weekly_pct, b.external_5h_pct))} untracked
							</Badge>
						{/if}
						{#if outdatedHostInfo}
							<button
								type="button"
								onclick={() => onOpenProviderInfo?.(b.provider)}
								title={`${outdatedHostInfo.tooltip}\nClick for binary paths & upgrade commands`}
								class="semantic-info inline-flex cursor-pointer items-center rounded-full border px-2.5 py-0.5 text-[11px] font-medium hover:opacity-90"
							>
								{outdatedHostInfo.label}
							</button>
						{/if}
						{#if utilization}
							<button
								type="button"
								onclick={() => onOpenHistory(b)}
								title={`Plan utilization score: ${utilization.score_pct.toFixed(1)}% (${utilization.label}) · Click for weekly & monthly history`}
								class="inline-flex cursor-pointer items-center gap-1 rounded-full border border-border bg-surface px-2.5 py-0.5 text-[11px] font-medium tabular-nums text-foreground transition-colors hover:border-border-strong hover:bg-card"
							>
								Score {Math.round(utilization.score_pct)}% ({utilization.grade})
							</button>
						{/if}
						{#if b.planner.underutilization_risk && !isLimitHit}
							<Badge variant="warning">Underuse risk</Badge>
						{/if}
						{#if (b.reset_credits_count ?? 0) > 0}
							<Badge variant="success">
								{b.reset_credits_count} free reset credit{b.reset_credits_count === 1 ? '' : 's'}{b.reset_credits_summary ? ` · ${b.reset_credits_summary}` : ''}
							</Badge>
						{/if}
						{#if recentSpecialReset}
							<button
								type="button"
								onclick={() => onOpenSpecialResets?.()}
								title={recentSpecialReset.reason || 'View special goodwill & consumed credit resets'}
								class={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium hover:opacity-90 ${
									recentSpecialReset.reset_kind === 'goodwill'
										? 'semantic-success'
										: recentSpecialReset.reset_kind === 'user_credit'
											? 'semantic-info'
											: 'semantic-warning'
								}`}
							>
								{#if recentSpecialReset.reset_kind === 'user_credit'}
									<Ticket class="h-3 w-3 shrink-0" aria-hidden="true" />
									Credit +{Math.round(recentSpecialReset.freed_pct)}%
								{:else if recentSpecialReset.reset_kind === 'goodwill'}
									<Gift class="h-3 w-3 shrink-0" aria-hidden="true" />
									Goodwill +{Math.round(recentSpecialReset.freed_pct)}%
								{:else}
									<Gift class="h-3 w-3 shrink-0" aria-hidden="true" />
									Early reset +{Math.round(recentSpecialReset.freed_pct)}%
								{/if}
							</button>
						{/if}
						{#if logErrors > 0}
							<button
								type="button"
								onclick={() => onOpenLogs(b.provider, 'error')}
								class="semantic-danger inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-xs font-medium hover:opacity-90"
							>
								{logErrors} error(s) · Show more
							</button>
						{:else if logWarns > 0}
							<button
								type="button"
								onclick={() => onOpenLogs(b.provider, 'warn')}
								class="semantic-warning inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-xs font-medium hover:opacity-90"
							>
								{logWarns} warn(s) · Show more
							</button>
						{/if}
					</div>

					{#if clients.length > 0}
						<div class="mt-1 flex flex-wrap items-center gap-1">
							{#each clients as cl (`${cl.provider}:${cl.client_app}:${cl.host_id}`)}
								<span
									class="inline-flex items-center gap-1 rounded-full border border-border bg-surface px-1.5 py-0.5 text-[10px] text-muted-foreground"
								>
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
			</div>

			<div class="flex items-center gap-1">
				<Button variant="outline" size="sm" onclick={() => onOpenHistory(b)} title="View past weekly & monthly cycles">
					<CalendarRange class="h-3.5 w-3.5" aria-hidden="true" />
					<span class="hidden sm:inline">History</span>
				</Button>
				<Button variant="outline" size="sm" onclick={() => onCalibrate(b)} title="Calibrate quota percentages">
					<SlidersHorizontal class="h-3.5 w-3.5" aria-hidden="true" />
				</Button>
				<Button variant="secondary" size="sm" disabled={polling} onclick={() => onPoll(b.provider)} title={`Poll ${b.display_name} now`}>
					<RefreshCw class={`h-3.5 w-3.5 ${polling ? 'spin-sync' : ''}`} aria-hidden="true" />
					Poll
				</Button>
			</div>
		</div>

		{#if health?.circuit_open && !health?.auth_ok}
			<div
				class="semantic-danger flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs"
			>
				<span class="flex items-center gap-1.5">
					<ShieldAlert class="h-4 w-4 shrink-0" aria-hidden="true" />
					Auth paused to protect account. Re-login via SSH, then retry.
				</span>
				<Button variant="destructive" size="sm" onclick={() => onRetryAuth(b.provider)}>
					Retry Auth
				</Button>
			</div>
		{/if}

		{#if b.has_5h_window}
			<div class="space-y-1.5">
				<div class="flex items-center justify-between text-xs">
					<span class="font-medium text-foreground">5-Hour Rolling Window</span>
					<span class="tabular-nums text-muted-foreground">
						<strong class="text-foreground">{formatPct(b.estimated_5h_pct)}</strong> used · resets
						<span aria-live="off">{formatCountdown(b.reset_5h_at, nowMs)}</span>
					</span>
				</div>
				<Progress
					value={b.estimated_5h_pct}
					official={b.used_5h_pct}
					active={isActive5m}
					limitHit={b.estimated_5h_pct >= 99.5}
					label={`${b.display_name} ${b.bucket_group} 5-hour quota used`}
				/>
			</div>
		{:else}
			<div class="rounded-lg border border-border bg-muted px-3 py-2 text-xs text-muted-foreground">
				No 5-hour cap detected on this plan — weekly limit only.
			</div>
		{/if}

		{#if b.has_weekly_window}
			<div class="space-y-1.5">
				<div class="flex items-center justify-between text-xs">
					<span class="font-medium text-foreground">Weekly Window</span>
					<span class="tabular-nums text-muted-foreground">
						<strong class="text-foreground">{formatPct(b.estimated_weekly_pct)}</strong> used
						({formatPct(100 - b.estimated_weekly_pct)} left) · resets
						<span aria-live="off">{formatCountdown(b.reset_weekly_at, nowMs)}</span>
					</span>
				</div>
				<Progress
					value={b.estimated_weekly_pct}
					official={b.used_weekly_pct}
					active={isActive5m}
					limitHit={b.estimated_weekly_pct >= 99.5}
					label={`${b.display_name} ${b.bucket_group} weekly quota used`}
				/>
			</div>
		{/if}

		{#if b.has_monthly_window}
			<div class="space-y-1.5">
				<div class="flex items-center justify-between text-xs">
					<span class="font-medium text-foreground">Monthly Billing Window</span>
					<span class="tabular-nums text-muted-foreground">
						<strong class="text-foreground">{formatPct(estMonthly)}</strong> used
						({formatPct(100 - estMonthly)} left) · resets
						<span aria-live="off">{formatCountdown(b.reset_monthly_at, nowMs)}</span>
					</span>
				</div>
				<Progress
					value={estMonthly}
					official={b.used_monthly_pct}
					active={isActive5m}
					limitHit={estMonthly >= 99.5}
					label={`${b.display_name} ${b.bucket_group} monthly quota used`}
				/>
			</div>
		{/if}
	</div>

	<div class="space-y-1.5 rounded-xl border border-border bg-surface px-3 py-2.5 text-xs">
		{#if b.planner.has_5h_planner}
			<div class="flex flex-wrap items-center justify-between gap-2">
				<span class="font-medium text-foreground">
					{#if b.planner.pct_to_burn <= 0}
						Goal (&lt;{b.planner.target_remaining_pct}% wk left):
						<strong class="text-success-fg">Reached</strong>
					{:else}
						Deplete weekly (&lt;{b.planner.target_remaining_pct}%):
						<strong class="tabular-nums text-accent">
							{b.planner.exact_5h_blocks_needed.toFixed(1)}× 5h
						</strong>
						{#if b.planner.exact_5h_blocks_low !== undefined && b.planner.exact_5h_blocks_high !== undefined && b.planner.exact_5h_blocks_high > b.planner.exact_5h_blocks_low}
							<span class="tabular-nums text-muted-foreground">
								({formatRange(b.planner.exact_5h_blocks_low, b.planner.exact_5h_blocks_high, 1)}×)
							</span>
						{/if}
					{/if}
				</span>
				<div class="flex flex-wrap items-center gap-1.5">
					{#if feasibilityMeta}
						<Badge variant={feasibilityMeta.variant}>{feasibilityMeta.label}</Badge>
					{/if}
					<span class="tabular-nums text-muted-foreground">
						{b.planner.realistic_5h_blocks_fit} waking fit
					</span>
				</div>
			</div>

			{#if b.planner.pct_to_burn > 0}
				<div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-[11px] tabular-nums text-muted-foreground">
					{#if (b.planner.current_5h_remaining_frac ?? 0) >= 0.05}
						<span>
							Rest of current 5h ({Math.round((b.planner.current_5h_remaining_frac ?? 0) * 100)}% left)
							+ <strong class="text-foreground">{formatIntRange(b.planner.fresh_5h_blocks_low ?? b.planner.full_5h_resets_needed, b.planner.fresh_5h_blocks_high ?? b.planner.full_5h_resets_needed)}</strong> fresh
						</span>
					{:else}
						<span>
							<strong class="text-foreground">{formatIntRange(b.planner.full_5h_resets_low ?? b.planner.full_5h_resets_needed, b.planner.full_5h_resets_high ?? b.planner.full_5h_resets_needed)}</strong> full 5h reset(s)
						</span>
					{/if}
					{#if (b.planner.full_deplete_5h_blocks_mid ?? 0) > 0}
						<span title="Exact full 5h blocks required to hit 100% weekly (0% left)">
							· 0% left: {formatRange(b.planner.full_deplete_5h_blocks_low ?? b.planner.full_deplete_5h_blocks_mid ?? 0, b.planner.full_deplete_5h_blocks_high ?? b.planner.full_deplete_5h_blocks_mid ?? 0, 1)}×
						</span>
					{/if}
					{#if (b.planner.est_coding_hours_needed ?? 0) > 0}
						<span>· ~{formatHours(b.planner.est_coding_hours_needed ?? 0)} coding</span>
					{/if}
					{#if (b.planner.required_weekly_pct_per_day ?? 0) > 0}
						<span>· {(b.planner.required_weekly_pct_per_day ?? 0).toFixed(1)}%/d req</span>
					{/if}
				</div>
			{/if}

			{#if ratio5hW}
				<div class="flex flex-wrap items-center gap-1.5 pt-0.5 text-[11px] tabular-nums">
					<span
						class="inline-flex items-center rounded-md border border-border bg-card px-2 py-0.5 text-foreground"
						title={`Source: ${ratio5hW.source} · ${ratio5hW.confidence_label} · Prior: ${ratio5hW.prior_pct.toFixed(1)}%`}
					>
						1 full 5h : <strong class="ml-1">{ratio5hW.mid_pct.toFixed(1)}% wk</strong>
						<span class="ml-1 text-muted-foreground">({formatRange(ratio5hW.low_pct, ratio5hW.high_pct, 1, '%')})</span>
					</span>
					<span
						class="inline-flex items-center rounded-md border border-border bg-card px-2 py-0.5 text-muted-foreground"
						title="Full 5h blocks contained in one 100% weekly cycle"
					>
						1 wk : <strong class="ml-1 text-foreground">{ratio5hW.inverse_mid.toFixed(1)}× 5h</strong>
						<span class="ml-1">({formatRange(ratio5hW.inverse_low, ratio5hW.inverse_high, 1, '×')})</span>
					</span>
					<span class="text-[10px] text-muted-foreground">{ratio5hW.confidence_label}</span>
				</div>
			{:else}
				<p class="text-muted-foreground">
					Learned pace: {b.planner.learned_weekly_pct_per_5h.toFixed(1)}% weekly / 5h block ({b.planner.confidence_label}).
				</p>
			{/if}

			{#if b.monthly_planner && b.has_monthly_window}
				<div class="space-y-1 border-t border-border/70 pt-2 text-[11px] tabular-nums">
					<div class="flex flex-wrap items-center justify-between gap-1.5">
						<span class="text-foreground">
							{#if b.monthly_planner.pct_to_burn <= 0}
								Monthly (&lt;{b.monthly_planner.target_remaining_pct}%): <strong class="text-success-fg">On target</strong>
							{:else}
								Monthly (&lt;{b.monthly_planner.target_remaining_pct}%):
								<strong class="text-accent">
									{formatRange(b.monthly_planner.exact_weekly_chunks_low, b.monthly_planner.exact_weekly_chunks_high, 1)} wk
								</strong>
								({monthlySpanText})
								{#if (b.monthly_planner.exact_5h_blocks_mid ?? 0) > 0}
									· {formatRange(b.monthly_planner.exact_5h_blocks_low ?? 0, b.monthly_planner.exact_5h_blocks_high ?? 0, 1)}× 5h
								{/if}
							{/if}
						</span>
						<span class="text-muted-foreground">
							{b.monthly_planner.weekly_cycles_fit} wk cycles fit
						</span>
					</div>
					<div class="flex flex-wrap items-center gap-1.5">
						{#if ratioWMo}
							<span class="rounded-md border border-border bg-card px-2 py-0.5 text-muted-foreground">
								1 wk : <strong class="text-foreground">{ratioWMo.mid_pct.toFixed(0)}% mo</strong>
								({formatRange(ratioWMo.low_pct, ratioWMo.high_pct, 0, '%')})
							</span>
						{/if}
						{#if ratio5hMo}
							<span class="rounded-md border border-border bg-card px-2 py-0.5 text-muted-foreground">
								1 full 5h : <strong class="text-foreground">{ratio5hMo.mid_pct.toFixed(1)}% mo</strong>
								({formatRange(ratio5hMo.low_pct, ratio5hMo.high_pct, 1, '%')})
							</span>
						{/if}
						{#if b.monthly_planner.weekly_cap_constrains}
							<Badge variant="warning">Weekly cap limits monthly (~{Math.round(b.monthly_planner.min_waste_at_reset_pct)}%+ left)</Badge>
						{/if}
						{#if b.ratios?.triangle_warning}
							<Badge variant="warning">
								Ratio divergence {b.ratios.triangle_divergence_pct?.toFixed(0)}% (5h→mo vs 5h→wk→mo)
							</Badge>
						{/if}
					</div>
				</div>
			{/if}

			{#if b.planner.feasibility === 'impossible' || b.planner.underutilization_risk}
				<p class="text-[11px] text-muted-foreground">{b.planner.status_message}</p>
			{/if}
		{:else}
			<p class="text-muted-foreground">
				{b.planner.status_message}
				{#if (b.planner.est_coding_hours_needed ?? 0) > 0}
					· ~{formatHours(b.planner.est_coding_hours_needed ?? 0)} coding left
				{/if}
			</p>
		{/if}
	</div>
</Card>
