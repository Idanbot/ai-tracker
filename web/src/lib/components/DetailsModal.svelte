<script lang="ts">
	import { RefreshCw } from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Label from '$lib/components/ui/label/Label.svelte';
	import type { ActivityLog, AlertRecord } from '$lib/types';

	interface Props {
		dialog: HTMLDialogElement | null;
		mode: 'list' | 'log' | 'alert';
		selectedLog: ActivityLog | null;
		selectedAlert: AlertRecord | null;
		modalLogs: ActivityLog[];
		loading: boolean;
		levelFilter: string;
		providerFilter: string;
		onReload: () => void;
		onViewAll: () => void;
	}

	let {
		dialog = $bindable(null),
		mode,
		selectedLog,
		selectedAlert,
		modalLogs,
		loading,
		levelFilter = $bindable('all'),
		providerFilter = $bindable('all'),
		onReload,
		onViewAll
	}: Props = $props();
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
					<span class="tabular-nums text-muted-foreground">{new Date(selectedLog.ts).toLocaleString()}</span>
				</div>
				<div class="text-sm font-medium text-foreground">{selectedLog.summary}</div>
				<pre class="overflow-x-auto rounded-md border border-border bg-background p-3 font-mono text-xs whitespace-pre-wrap text-foreground">{selectedLog.details || 'No extra diagnostic details.'}</pre>
			</div>
			<div class="flex justify-end">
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
			<div class="flex flex-wrap items-end gap-3">
				<div>
					<Label for="modal-log-level">Severity</Label>
					<select
						id="modal-log-level"
						bind:value={levelFilter}
						onchange={onReload}
						class="mt-1 min-h-9 rounded-md border border-border bg-surface px-3 text-xs text-foreground"
					>
						<option value="all">All levels</option>
						<option value="error">Errors</option>
						<option value="warn">Warnings</option>
						<option value="info">Info</option>
					</select>
				</div>
				<div>
					<Label for="modal-log-provider">Provider</Label>
					<select
						id="modal-log-provider"
						bind:value={providerFilter}
						onchange={onReload}
						class="mt-1 min-h-9 rounded-md border border-border bg-surface px-3 text-xs text-foreground"
					>
						<option value="all">All providers</option>
						<option value="codex">codex</option>
						<option value="antigravity">antigravity</option>
						<option value="opencode">opencode</option>
						<option value="claude">claude</option>
						<option value="system">system</option>
					</select>
				</div>
				<Button variant="secondary" size="sm" onclick={onReload}>
					<RefreshCw class={`h-3.5 w-3.5 ${loading ? 'spin-sync' : ''}`} aria-hidden="true" />
					Refresh
				</Button>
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
							<li class="space-y-1.5 p-3">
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
										<span class="font-medium capitalize text-foreground">{item.provider}</span>
										<span class="text-muted-foreground">· {item.source}</span>
									</div>
									<span class="tabular-nums text-muted-foreground">{new Date(item.ts).toLocaleString()}</span>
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
