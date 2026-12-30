<script lang="ts">
	import { Bell, CheckCheck, Info, Sunrise, Trash2 } from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import { formatTimeAgo } from '$lib/format';
	import { isIssueLog, isUnackedIssueLog } from '$lib/selectors';
	import type { ActivityLog, AlertRecord, LogCounts, ProviderHealth } from '$lib/types';

	interface Props {
		health: ProviderHealth[];
		logs: ActivityLog[];
		alerts: AlertRecord[];
		logCounts?: LogCounts;
		busyLogAction?: boolean;
		nowMs: number;
		onSendTestAlert: () => void;
		onSendMorningBrief: () => void;
		onRetryAuth: (provider: string) => void;
		onPoll: (provider: string) => void;
		onOpenProviderInfo: (h: ProviderHealth) => void;
		onOpenAllLogs: () => void;
		onOpenLog: (lg: ActivityLog) => void;
		onOpenAlert: (a: AlertRecord) => void;
		onAcknowledgeLog: (lg: ActivityLog) => void;
		onAcknowledgeAllLogs: () => void;
		onClearWarningsErrors: () => void;
	}

	let {
		health,
		logs,
		alerts,
		logCounts,
		busyLogAction = false,
		nowMs,
		onSendTestAlert,
		onSendMorningBrief,
		onRetryAuth,
		onPoll,
		onOpenProviderInfo,
		onOpenAllLogs,
		onOpenLog,
		onOpenAlert,
		onAcknowledgeLog,
		onAcknowledgeAllLogs,
		onClearWarningsErrors
	}: Props = $props();

	const unackedCount = $derived(
		logCounts
			? (logCounts.unacknowledged_errors ?? logCounts.errors_24h) +
					(logCounts.unacknowledged_warnings ?? logCounts.warnings_24h)
			: logs.filter(isUnackedIssueLog).length
	);
	const hasIssues = $derived((logCounts?.issues_total ?? 0) > 0 || logs.some(isIssueLog));
	let feedView = $state<'logs' | 'alerts' | 'both'>('logs');
</script>

<section aria-labelledby="health-heading" class="space-y-3">
	<div class="flex flex-wrap items-center justify-between gap-2">
		<div>
			<h2 id="health-heading" class="text-base font-semibold text-foreground">
				Provider Health &amp; CLI Updates
			</h2>
			<p class="text-xs text-muted-foreground">
				Click any provider or <strong>Info</strong> for machine paths, upgrade commands, and on-demand version checks.
			</p>
		</div>
		<div class="flex flex-wrap items-center gap-2">
			<Button variant="outline" size="sm" onclick={onSendMorningBrief}>
				<Sunrise class="h-3.5 w-3.5" aria-hidden="true" />
				Send Morning Brief
			</Button>
			<Button variant="secondary" size="sm" onclick={onSendTestAlert}>
				<Bell class="h-3.5 w-3.5" aria-hidden="true" />
				Send Test Telegram Alert
			</Button>
		</div>
	</div>

	<Card class="overflow-hidden">
		<div class="overflow-x-auto">
			<table class="w-full text-left text-xs">
				<caption class="sr-only">Health status and installed CLI versions for enabled providers.</caption>
				<thead class="border-b border-border bg-surface text-muted-foreground">
					<tr>
						<th scope="col" class="px-4 py-3 font-medium">Provider</th>
						<th scope="col" class="px-3 py-3 font-medium">Auth</th>
						<th scope="col" class="px-3 py-3 font-medium">Schema</th>
						<th scope="col" class="px-3 py-3 font-medium">CLI Versions by Machine</th>
						<th scope="col" class="px-4 py-3 text-right font-medium">Action</th>
					</tr>
				</thead>
				<tbody class="divide-y divide-border">
					{#each health as h (h.provider)}
						<tr class="hover-row">
							<td class="px-4 py-3 font-medium text-foreground">
								<button
									type="button"
									onclick={() => onOpenProviderInfo(h)}
									class="cursor-pointer text-left font-medium capitalize text-foreground underline-offset-2 hover:text-accent hover:underline"
								>
									{h.display_name || h.provider}
								</button>
							</td>
							<td class="px-3 py-3">
								{#if h.circuit_open || !h.auth_ok}
									<Badge variant="danger">Re-login required</Badge>
								{:else}
									<Badge variant="success">Healthy</Badge>
								{/if}
							</td>
							<td class="px-3 py-3">
								{#if h.schema_drift_detected}
									<Badge variant="warning">Drift detected</Badge>
								{:else}
									<Badge variant="outline">OK</Badge>
								{/if}
							</td>
							<td class="px-3 py-3 tabular-nums text-muted-foreground">
								{#if h.host_versions && h.host_versions.length > 0}
									<div class="space-y-1.5">
										{#each h.host_versions as hv (`${h.provider}:${hv.host_id}`)}
											<div class="flex flex-wrap items-center gap-1.5">
												<span
													title={hv.resolved_path || hv.binary_path || ''}
													class="inline-flex items-center gap-1 rounded-md border border-border bg-surface px-1.5 py-0.5 text-[11px] font-medium text-foreground"
												>
													{hv.host_id}
													<span class="text-[10px] font-normal text-muted-foreground">
														({hv.environment === 'docker-bind-mount' ? 'hub · bind-mount' : hv.host_role})
													</span>
												</span>
												<span>{hv.installed_version || '—'}</span>
												{#if hv.update_available && (hv.latest_version || h.latest_cli_version)}
													<button
														type="button"
														onclick={() => onOpenProviderInfo(h)}
														class="semantic-warning inline-flex cursor-pointer items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium hover:opacity-90"
													>
														Update → {hv.latest_version || h.latest_cli_version}
													</button>
												{:else if hv.installed_version}
													<Badge variant="success">Up to date</Badge>
												{/if}
											</div>
										{/each}
									</div>
								{:else}
									<span>
										{h.installed_cli_version || '—'}
										{#if h.checked_host_id}
											<span class="ml-1 text-[11px] text-muted-foreground">on {h.checked_host_id}</span>
										{/if}
									</span>
									{#if h.update_available && h.latest_cli_version}
										<button
											type="button"
											onclick={() => onOpenProviderInfo(h)}
											class="semantic-warning ml-1.5 inline-flex cursor-pointer items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium hover:opacity-90"
										>
											Update → {h.latest_cli_version}
										</button>
									{/if}
								{/if}
							</td>
							<td class="px-4 py-3 text-right">
								<div class="flex items-center justify-end gap-1.5">
									<Button variant="outline" size="sm" onclick={() => onOpenProviderInfo(h)}>
										<Info class="h-3.5 w-3.5" aria-hidden="true" />
										Info
									</Button>
									{#if h.circuit_open || !h.auth_ok}
										<Button variant="destructive" size="sm" onclick={() => onRetryAuth(h.provider)}>
											Retry Auth
										</Button>
									{:else}
										<Button variant="outline" size="sm" onclick={() => onPoll(h.provider)}>
											Poll Now
										</Button>
									{/if}
								</div>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</Card>
</section>

<section aria-labelledby="logs-heading" class="space-y-2.5">
	<div class="flex flex-wrap items-center justify-between gap-2">
		<div class="flex flex-wrap items-center gap-2.5">
			<h2 id="logs-heading" class="text-base font-semibold text-foreground">Runtime Activity</h2>
			<div
				class="flex items-center gap-0.5 rounded-full border border-border bg-surface p-0.5"
				role="tablist"
				aria-label="Activity feed view"
			>
				<button
					type="button"
					role="tab"
					aria-selected={feedView === 'logs'}
					onclick={() => (feedView = 'logs')}
					class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
						feedView === 'logs'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					Logs &amp; Errors ({logs.length})
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={feedView === 'alerts'}
					onclick={() => (feedView = 'alerts')}
					class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
						feedView === 'alerts'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					Recent Alerts ({alerts.length})
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={feedView === 'both'}
					onclick={() => (feedView = 'both')}
					class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
						feedView === 'both'
							? 'bg-primary text-primary-foreground'
							: 'text-muted-foreground hover:text-foreground'
					}`}
				>
					Both
				</button>
			</div>
		</div>
		<div class="flex flex-wrap items-center gap-2">
			{#if unackedCount > 0}
				<Button variant="secondary" size="sm" disabled={busyLogAction} onclick={onAcknowledgeAllLogs}>
					<CheckCheck class="h-3.5 w-3.5" aria-hidden="true" />
					Ack all ({unackedCount})
				</Button>
			{/if}
			{#if hasIssues}
				<Button variant="outline" size="sm" disabled={busyLogAction} onclick={onClearWarningsErrors}>
					<Trash2 class="h-3.5 w-3.5" aria-hidden="true" />
					Clear issues
				</Button>
			{/if}
			<Button variant="outline" size="sm" onclick={onOpenAllLogs}>
				All logs modal
			</Button>
		</div>
	</div>
	{#if feedView === 'logs' || feedView === 'both'}
	<Card class="overflow-hidden">
		<div class="overflow-x-auto">
			<table class="w-full text-left text-xs">
				<caption class="sr-only">Recent runtime logs, warnings, and errors.</caption>
				<thead class="border-b border-border bg-surface text-muted-foreground">
					<tr>
						<th scope="col" class="px-4 py-3 font-medium">Level</th>
						<th scope="col" class="px-3 py-3 font-medium">Source</th>
						<th scope="col" class="px-3 py-3 font-medium">Summary</th>
						<th scope="col" class="px-3 py-3 text-right font-medium">Time</th>
						<th scope="col" class="px-4 py-3 text-right font-medium">Actions</th>
					</tr>
				</thead>
				<tbody class="divide-y divide-border">
					{#each logs as lg (lg.id)}
						<tr class={`hover-row ${lg.acknowledged_at ? 'opacity-70' : ''}`}>
							<td class="px-4 py-3">
								<div class="flex flex-wrap items-center gap-1.5">
									<Badge
										variant={lg.level === 'error'
											? 'danger'
											: lg.level === 'warn'
												? 'warning'
												: 'info'}
									>
										{lg.level.toUpperCase()}
									</Badge>
									{#if lg.acknowledged_at}
										<Badge variant="outline">Ack</Badge>
									{/if}
								</div>
							</td>
							<td class="px-3 py-3 text-muted-foreground">
								<span class="capitalize text-foreground">{lg.provider}</span> · {lg.source}
							</td>
							<td class="px-3 py-3 font-medium text-foreground">{lg.summary}</td>
							<td class="px-3 py-3 text-right tabular-nums text-muted-foreground" aria-live="off">
								{formatTimeAgo(lg.ts, nowMs)}
							</td>
							<td class="px-4 py-3 text-right">
								<div class="flex items-center justify-end gap-1.5">
									{#if isUnackedIssueLog(lg)}
										<Button
											variant="secondary"
											size="sm"
											disabled={busyLogAction}
											aria-label={`Acknowledge ${lg.provider} ${lg.level}: ${lg.summary}`}
											onclick={() => onAcknowledgeLog(lg)}
										>
											Acknowledge
										</Button>
									{/if}
									<Button
										variant="outline"
										size="sm"
										aria-label={`Show more details for ${lg.summary}`}
										onclick={() => onOpenLog(lg)}
									>
										Show more
									</Button>
								</div>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="5" class="px-4 py-6 text-center text-muted-foreground">
								No activity logs recorded yet.
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</Card>
	{/if}

	{#if feedView === 'alerts' || feedView === 'both'}
	<Card class="overflow-hidden">
		<div class="overflow-x-auto">
			<table class="w-full text-left text-xs">
				<caption class="sr-only">Recent sent, queued, and suppressed alerts.</caption>
				<thead class="border-b border-border bg-surface text-muted-foreground">
					<tr>
						<th scope="col" class="px-4 py-2.5 font-medium">Alert</th>
						<th scope="col" class="px-3 py-2.5 font-medium">Rule</th>
						<th scope="col" class="px-3 py-2.5 font-medium">Status</th>
						<th scope="col" class="px-3 py-2.5 text-right font-medium">Time</th>
						<th scope="col" class="px-4 py-2.5 text-right font-medium">Details</th>
					</tr>
				</thead>
				<tbody class="divide-y divide-border">
					{#each alerts as a (a.id)}
						<tr class="hover-row">
							<td class="px-4 py-2">
								<div class="font-medium text-foreground">{a.title}</div>
								<div class="line-clamp-1 text-muted-foreground">{a.body}</div>
							</td>
							<td class="px-3 py-2 text-muted-foreground">{a.rule}</td>
							<td class="px-3 py-2">
								<Badge
									variant={a.status === 'sent'
										? 'success'
										: a.status === 'queued_quiet'
											? 'warning'
											: a.status === 'pending_reset_group' || a.status === 'pending_batch'
												? 'info'
												: 'outline'}
								>
									{a.status === 'pending_reset_group'
										? 'grouping'
										: a.status === 'pending_batch'
											? 'batching'
											: a.status}
								</Badge>
							</td>
							<td class="px-3 py-2 text-right tabular-nums text-muted-foreground">
								{new Date(a.ts).toLocaleString()}
							</td>
							<td class="px-4 py-2 text-right">
								<Button variant="outline" size="sm" onclick={() => onOpenAlert(a)}>
									Details
								</Button>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="5" class="px-4 py-6 text-center text-muted-foreground">
								No alerts recorded yet.
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</Card>
	{/if}
</section>
