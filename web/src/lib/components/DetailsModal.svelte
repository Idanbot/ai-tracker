<script lang="ts">
	import { CheckCheck, RefreshCw, Trash2 } from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Label from '$lib/components/ui/label/Label.svelte';
	import Select from '$lib/components/ui/select/Select.svelte';
	import { isIssueLog, isUnackedIssueLog } from '$lib/selectors';
	import type { ActivityLog, AlertRecord } from '$lib/types';

	interface Props {
		dialog: HTMLDialogElement | null;
		mode: 'list' | 'log' | 'alert';
		selectedLog: ActivityLog | null;
		selectedAlert: AlertRecord | null;
		modalLogs: ActivityLog[];
		loading: boolean;
		busyLogAction?: boolean;
		levelFilter: string;
		providerFilter: string;
		statusFilter: string;
		onReload: () => void;
		onViewAll: () => void;
		onAcknowledgeLog: (lg: ActivityLog) => void;
		onDeleteLog: (lg: ActivityLog) => void;
		onAcknowledgeFiltered: () => void;
		onClearFiltered: () => void;
	}

	let {
		dialog = $bindable(null),
		mode,
		selectedLog,
		selectedAlert,
		modalLogs,
		loading,
		busyLogAction = false,
		levelFilter = $bindable('all'),
		providerFilter = $bindable('all'),
		statusFilter = $bindable('all'),
		onReload,
		onViewAll,
		onAcknowledgeLog,
		onDeleteLog,
		onAcknowledgeFiltered,
		onClearFiltered
	}: Props = $props();

	const filterScopeLabel = $derived(
		levelFilter === 'error'
			? 'errors'
			: levelFilter === 'warn'
				? 'warnings'
				: 'warnings & errors'
	);
	const hasFilteredUnacked = $derived(modalLogs.some(isUnackedIssueLog));
	const hasFilteredIssues = $derived(modalLogs.some(isIssueLog));
</script>

<dialog
	bind:this={dialog}
	aria-labelledby="details-dialog-title"
	class="m-auto w-full max-w-3xl rounded-xl border border-border bg-card p-6 text-card-foreground shadow-2xl"
>
	<div class="space-y-4">
		<div class="flex items-start justify-between gap-3">
			<div>
				<h2 id="details-dialog-title" class="text-lg font-semibold text-foreground">
					{#if mode === 'log' && selectedLog}
						Log Details
					{:else if mode === 'alert' && selectedAlert}
						Alert Details
					{:else}
						Activity Logs &amp; Errors
					{/if}
				</h2>
				<p class="mt-0.5 text-xs text-muted-foreground">
					{#if mode === 'list'}
						Filter full runtime history across pollers, ingest pipelines, calibration, and alerts.
					{:else}
						Full diagnostic metadata captured locally without storing prompt or source-code content.
					{/if}
				</p>
			</div>
			<Button variant="outline" size="sm" onclick={() => dialog?.close()}>Close</Button>
		</div>

		{#if mode === 'log' && selectedLog}
			<div class="space-y-3 rounded-lg border border-border bg-surface p-4 text-xs">
				<div class="flex flex-wrap items-center gap-2">
					<Badge
						variant={selectedLog.level === 'error'
							? 'danger'
							: selectedLog.level === 'warn'
								? 'warning'
								: 'info'}
					>
						{selectedLog.level.toUpperCase()}
					</Badge>
					<Badge variant="outline">{selectedLog.provider}</Badge>
					<Badge variant="outline">{selectedLog.source}</Badge>
					{#if selectedLog.acknowledged_at}
						<Badge variant="success">
							Acknowledged · {new Date(selectedLog.acknowledged_at).toLocaleString()}
						</Badge>
					{/if}
					<span class="tabular-nums text-muted-foreground">{new Date(selectedLog.ts).toLocaleString()}</span>
				</div>
				<div class="text-sm font-medium text-foreground">{selectedLog.summary}</div>
				<pre class="overflow-x-auto rounded-md border border-border bg-background p-3 font-mono text-xs whitespace-pre-wrap text-foreground">{selectedLog.details || 'No extra diagnostic details.'}</pre>
			</div>
			<div class="flex flex-wrap items-center justify-end gap-2">
				{#if isUnackedIssueLog(selectedLog)}
					<Button
						variant="secondary"
						size="sm"
						disabled={busyLogAction}
						onclick={() => selectedLog && onAcknowledgeLog(selectedLog)}
					>
						<CheckCheck class="h-3.5 w-3.5" aria-hidden="true" />
						Acknowledge
					</Button>
				{/if}
				{#if isIssueLog(selectedLog)}
					<Button
						variant="destructive"
						size="sm"
						disabled={busyLogAction}
						onclick={() => selectedLog && onDeleteLog(selectedLog)}
					>
						<Trash2 class="h-3.5 w-3.5" aria-hidden="true" />
						Clear
					</Button>
				{/if}
				<Button variant="secondary" size="sm" onclick={onViewAll}>View all logs</Button>
			</div>
		{:else if mode === 'alert' && selectedAlert}
			<div class="space-y-3 rounded-lg border border-border bg-surface p-4 text-xs">
				<div class="flex flex-wrap items-center gap-2">
					<Badge
						variant={selectedAlert.severity === 'critical'
							? 'danger'
							: selectedAlert.severity === 'warning'
								? 'warning'
								: 'info'}
					>
						{selectedAlert.severity.toUpperCase()}
					</Badge>
					<Badge variant="outline">{selectedAlert.provider}</Badge>
					<Badge variant="outline">{selectedAlert.rule}</Badge>
					<Badge
						variant={selectedAlert.status === 'sent'
							? 'success'
							: selectedAlert.status === 'queued_quiet'
								? 'warning'
								: 'outline'}
					>
						{selectedAlert.status}
					</Badge>
					<span class="tabular-nums text-muted-foreground">{new Date(selectedAlert.ts).toLocaleString()}</span>
				</div>
				<div class="text-sm font-medium text-foreground">{selectedAlert.title}</div>
				<pre class="overflow-x-auto rounded-md border border-border bg-background p-3 font-mono text-xs whitespace-pre-wrap text-foreground">{selectedAlert.body || 'No alert message body.'}</pre>
			</div>
		{:else}
			<div class="flex flex-wrap items-end justify-between gap-3">
				<div class="flex flex-wrap items-end gap-3">
					<div>
						<Label for="modal-log-level">Severity</Label>
						<Select
							id="modal-log-level"
							name="modal-log-level"
							bind:value={levelFilter}
							onchange={onReload}
							class="mt-1 w-40 text-xs"
						>
							<option value="all">All levels</option>
							<option value="issues">Warnings &amp; errors</option>
							<option value="error">Errors</option>
							<option value="warn">Warnings</option>
							<option value="info">Info</option>
						</Select>
					</div>
					<div>
						<Label for="modal-log-provider">Provider</Label>
						<Select
							id="modal-log-provider"
							name="modal-log-provider"
							bind:value={providerFilter}
							onchange={onReload}
							class="mt-1 w-36 text-xs"
						>
							<option value="all">All providers</option>
							<option value="codex">codex</option>
							<option value="antigravity">antigravity</option>
							<option value="opencode">opencode</option>
							<option value="claude">claude</option>
							<option value="system">system</option>
						</Select>
					</div>
					<div>
						<Label for="modal-log-status">Status</Label>
						<Select
							id="modal-log-status"
							name="modal-log-status"
							bind:value={statusFilter}
							onchange={onReload}
							class="mt-1 w-36 text-xs"
						>
							<option value="all">All statuses</option>
							<option value="unacknowledged">Unacknowledged</option>
							<option value="acknowledged">Acknowledged</option>
						</Select>
					</div>
					<Button variant="secondary" size="sm" onclick={onReload}>
						<RefreshCw class={`h-3.5 w-3.5 ${loading ? 'spin-sync' : ''}`} aria-hidden="true" />
						Refresh
					</Button>
				</div>

				{#if levelFilter !== 'info'}
					<div class="flex flex-wrap items-center gap-2">
						<Button
							variant="secondary"
							size="sm"
							disabled={busyLogAction || !hasFilteredUnacked}
							onclick={onAcknowledgeFiltered}
						>
							<CheckCheck class="h-3.5 w-3.5" aria-hidden="true" />
							Acknowledge {filterScopeLabel}
						</Button>
						<Button
							variant="destructive"
							size="sm"
							disabled={busyLogAction || !hasFilteredIssues}
							onclick={onClearFiltered}
						>
							<Trash2 class="h-3.5 w-3.5" aria-hidden="true" />
							Clear {filterScopeLabel}
						</Button>
					</div>
				{/if}
			</div>

			<div class="max-h-[55vh] overflow-y-auto rounded-lg border border-border bg-surface">
				{#if loading}
					<div class="flex items-center gap-2 p-4 text-xs text-muted-foreground">
						<span class="buffer-ring !h-3.5 !w-3.5" aria-hidden="true"></span>
						Loading logs…
					</div>
				{:else if modalLogs.length === 0}
					<p class="p-4 text-xs text-muted-foreground">No logs match the selected filter.</p>
				{:else}
					<ul class="divide-y divide-border text-xs">
						{#each modalLogs as item (item.id)}
							<li class={`space-y-1.5 p-3 ${item.acknowledged_at ? 'opacity-70' : ''}`}>
								<div class="flex flex-wrap items-center justify-between gap-2">
									<div class="flex flex-wrap items-center gap-1.5">
										<Badge
											variant={item.level === 'error'
												? 'danger'
												: item.level === 'warn'
													? 'warning'
													: 'info'}
										>
											{item.level.toUpperCase()}
										</Badge>
										{#if item.acknowledged_at}
											<Badge variant="outline">Acknowledged</Badge>
										{/if}
										<span class="font-medium capitalize text-foreground">{item.provider}</span>
										<span class="text-muted-foreground">· {item.source}</span>
									</div>
									<div class="flex flex-wrap items-center gap-2">
										<span class="tabular-nums text-muted-foreground">{new Date(item.ts).toLocaleString()}</span>
										{#if isUnackedIssueLog(item)}
											<Button
												variant="secondary"
												size="sm"
												disabled={busyLogAction}
												aria-label={`Acknowledge ${item.provider} ${item.level}: ${item.summary}`}
												onclick={() => onAcknowledgeLog(item)}
											>
												Acknowledge
											</Button>
										{/if}
										{#if isIssueLog(item)}
											<Button
												variant="destructive"
												size="sm"
												disabled={busyLogAction}
												aria-label={`Clear ${item.provider} ${item.level}: ${item.summary}`}
												onclick={() => onDeleteLog(item)}
											>
												Clear
											</Button>
										{/if}
									</div>
								</div>
								<div class="font-medium text-foreground">{item.summary}</div>
								{#if item.details}
									<pre class="overflow-x-auto rounded bg-background p-2 font-mono text-[11px] whitespace-pre-wrap text-muted-foreground">{item.details}</pre>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
			</div>
		{/if}
	</div>
</dialog>
