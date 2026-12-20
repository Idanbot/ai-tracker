<script lang="ts">
	import { Flame, OctagonAlert, RefreshCw, ShieldAlert, SlidersHorizontal } from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import Progress from '$lib/components/ui/progress/Progress.svelte';
	import {
		clampPercent,
		formatCountdown,
		formatPct,
		formatTokens,
		sourceLabel
	} from '$lib/format';
	import type { BucketView, ConnectedClient, ProviderHealth } from '$lib/types';

	interface Props {
		bucket: BucketView;
		health: ProviderHealth | null;
		clients: ConnectedClient[];
		liveState: 'polling' | 'error' | 'stale' | 'live';
		logErrors: number;
		logWarns: number;
		nowMs: number;
		polling: boolean;
		onCalibrate: (b: BucketView) => void;
		onPoll: (provider: string) => void;
		onRetryAuth: (provider: string) => void;
		onOpenLogs: (provider: string, level: string) => void;
	}

	let {
		bucket: b,
		health,
		clients,
		liveState,
		logErrors,
		logWarns,
		nowMs,
		polling,
		onCalibrate,
		onPoll,
		onRetryAuth,
		onOpenLogs
	}: Props = $props();

	const isLimitHit = $derived(
		Boolean(b.limit_hit) ||
			(b.has_monthly_window && b.used_monthly_pct >= 99.5) ||
			(b.has_weekly_window && b.estimated_weekly_pct >= 99.5) ||
			(b.has_5h_window && b.estimated_5h_pct >= 99.5)
	);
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
	class={`flex min-h-[20.5rem] flex-col justify-between gap-4 p-5 ${isLimitHit ? 'card-limit-hit' : ''}`}
>
	<div class="space-y-4">
		<div class="flex flex-wrap items-start justify-between gap-3">
			<div class="flex items-start gap-3">
				<div class="relative h-12 w-12 shrink-0" aria-hidden="true">
					{#if !isLimitHit && isActive5m}
						<span class="gauge-active-orbit"></span>
					{/if}
					<svg viewBox="0 0 44 44" class="relative h-12 w-12 -rotate-90 overflow-visible">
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

					<div class="mt-1.5 flex flex-wrap items-center gap-1.5">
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
						{#if health?.update_available}
							<Badge variant="info">
								Update {health.installed_cli_version} → {health.latest_cli_version}
							</Badge>
						{/if}
						{#if b.planner.underutilization_risk && !isLimitHit}
							<Badge variant="warning">Underuse risk</Badge>
						{/if}
						{#if (b.reset_credits_count ?? 0) > 0}
							<Badge variant="success">
								{b.reset_credits_count} free reset credit{b.reset_credits_count === 1 ? '' : 's'}{b.reset_credits_summary ? ` · ${b.reset_credits_summary}` : ''}
							</Badge>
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
						<div class="mt-2 flex flex-wrap items-center gap-1.5">
							{#each clients as cl (`${cl.provider}:${cl.client_app}:${cl.host_id}`)}
								<span
									class="inline-flex items-center gap-1.5 rounded-full border border-border bg-surface px-2 py-0.5 text-[11px] text-muted-foreground"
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

			<div class="flex items-center gap-1.5">
				<Button variant="outline" size="sm" onclick={() => onCalibrate(b)}>
					<SlidersHorizontal class="h-3.5 w-3.5" aria-hidden="true" />
					Calibrate
				</Button>
				<Button variant="secondary" size="sm" disabled={polling} onclick={() => onPoll(b.provider)}>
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
						<strong class="text-foreground">{formatPct(b.used_monthly_pct)}</strong> used · resets
						<span aria-live="off">{formatCountdown(b.reset_monthly_at, nowMs)}</span>
					</span>
				</div>
				<Progress
					value={b.used_monthly_pct}
					active={isActive5m}
					limitHit={b.used_monthly_pct >= 99.5}
					label={`${b.display_name} ${b.bucket_group} monthly quota used`}
				/>
			</div>
		{/if}
	</div>

	<div class="rounded-xl border border-border bg-surface p-3 text-xs">
		{#if b.planner.has_5h_planner}
			<div class="flex flex-wrap items-center justify-between gap-2">
				<span class="font-medium text-foreground">
					Goal (&lt;{b.planner.target_remaining_pct}% weekly left):
					<strong class="tabular-nums text-accent">
						{b.planner.full_5h_resets_needed} full 5h reset(s)
					</strong>
					needed
				</span>
				<span class="tabular-nums text-muted-foreground">
					{b.planner.realistic_5h_blocks_fit} waking block(s) fit
				</span>
			</div>
			<p class="mt-1 text-muted-foreground">
				Learned pace: {b.planner.learned_weekly_pct_per_5h.toFixed(1)}% weekly / 5h block ({b.planner.confidence_label}).
				{b.planner.status_message}
			</p>
		{:else}
			<p class="text-muted-foreground">{b.planner.status_message}</p>
		{/if}
	</div>
</Card>
