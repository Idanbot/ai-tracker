<script lang="ts">
	import { Bell, CheckCheck, Sunrise, Trash2 } from '@lucide/svelte';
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
</script>

<section aria-labelledby="health-heading" class="space-y-4">
	<div class="flex flex-wrap items-center justify-between gap-2">
		<div>
			<h2 id="health-heading" class="text-lg font-semibold text-foreground">
				Provider Health &amp; CLI Updates
			</h2>
			<p class="text-sm text-muted-foreground">
				Auth circuit breakers, schema drift checks, and daily CLI version status.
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
						<th scope="col" class="px-3 py-3 font-medium">CLI Version</th>
						<th scope="col" class="px-4 py-3 text-right font-medium">Action</th>
					</tr>
				</thead>
				<tbody class="divide-y divide-border">
					{#each health as h (h.provider)}
						<tr class="hover-row">
							<td class="px-4 py-3 font-medium capitalize text-foreground">{h.provider}</td>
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
								{h.installed_cli_version || '—'}
								{#if h.update_available && h.latest_cli_version}
									<Badge variant="info" class="ml-1.5">Latest {h.latest_cli_version}</Badge>
								{/if}
							</td>
							<td class="px-4 py-3 text-right">
								{#if h.circuit_open || !h.auth_ok}
									<Button variant="destructive" size="sm" onclick={() => onRetryAuth(h.provider)}>
										Retry Auth
									</Button>
								{:else}
									<Button variant="outline" size="sm" onclick={() => onPoll(h.provider)}>
										Poll Now
									</Button>
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</Card>
</section>

<section aria-labelledby="logs-heading" class="space-y-3">
	<div class="flex flex-wrap items-center justify-between gap-2">
		<div>
			<h2 id="logs-heading" class="text-lg font-semibold text-foreground">Logs &amp; Errors</h2>
			<p class="text-sm text-muted-foreground">
				Structured runtime logs across pollers, Hermes ingest, calibration, and alert delivery.
			</p>
		</div>
		<div class="flex flex-wrap items-center gap-2">
			{#if unackedCount > 0}
				<Button variant="secondary" size="sm" disabled={busyLogAction} onclick={onAcknowledgeAllLogs}>
					<CheckCheck class="h-3.5 w-3.5" aria-hidden="true" />
					Acknowledge all ({unackedCount})
				</Button>
			{/if}
			{#if hasIssues}
				<Button variant="outline" size="sm" disabled={busyLogAction} onclick={onClearWarningsErrors}>
					<Trash2 class="h-3.5 w-3.5" aria-hidden="true" />
					Clear warnings &amp; errors
				</Button>
			{/if}
			<Button variant="outline" size="sm" onclick={onOpenAllLogs}>
				Show all logs &amp; errors
			</Button>
		</div>
	</div>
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
</section>

<section aria-labelledby="alerts-log-heading" class="space-y-3">
	<h2 id="alerts-log-heading" class="text-lg font-semibold text-foreground">Recent Alerts</h2>
	<Card class="overflow-hidden">
		<div class="overflow-x-auto">
			<table class="w-full text-left text-xs">
				<caption class="sr-only">Recent sent, queued, and suppressed alerts.</caption>
				<thead class="border-b border-border bg-surface text-muted-foreground">
					<tr>
						<th scope="col" class="px-4 py-3 font-medium">Alert</th>
						<th scope="col" class="px-3 py-3 font-medium">Rule</th>
						<th scope="col" class="px-3 py-3 font-medium">Status</th>
						<th scope="col" class="px-3 py-3 text-right font-medium">Time</th>
						<th scope="col" class="px-4 py-3 text-right font-medium">Details</th>
					</tr>
				</thead>
				<tbody class="divide-y divide-border">
					{#each alerts as a (a.id)}
						<tr class="hover-row">
							<td class="px-4 py-3">
								<div class="font-medium text-foreground">{a.title}</div>
								<div class="text-muted-foreground">{a.body}</div>
							</td>
							<td class="px-3 py-3 text-muted-foreground">{a.rule}</td>
							<td class="px-3 py-3">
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
							<td class="px-3 py-3 text-right tabular-nums text-muted-foreground">
								{new Date(a.ts).toLocaleString()}
							</td>
							<td class="px-4 py-3 text-right">
								<Button variant="outline" size="sm" onclick={() => onOpenAlert(a)}>
									Show more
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
</section>
