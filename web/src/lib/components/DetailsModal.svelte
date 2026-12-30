<script lang="ts">
	import {
		ArrowLeft,
		CheckCheck,
		ChevronLeft,
		ChevronRight,
		Eye,
		RefreshCw,
		ScrollText,
		Trash2,
		X
	} from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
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

	const PAGE_SIZE = 7;
	let page = $state<number>(1);
	let inlineLog = $state<ActivityLog | null>(null);

	function handleBackdropClick(e: MouseEvent) {
		if (e.target === dialog) {
			inlineLog = null;
			dialog?.close();
		}
	}

	function closeModal() {
		inlineLog = null;
		dialog?.close();
	}

	const totalPages = $derived(Math.max(1, Math.ceil(modalLogs.length / PAGE_SIZE)));
	const pagedLogs = $derived(modalLogs.slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE));

	$effect(() => {
		if (page > totalPages) page = totalPages;
	});

	$effect(() => {
		const _watch = `${levelFilter}|${providerFilter}|${statusFilter}|${mode}`;
		if (_watch) {
			page = 1;
			inlineLog = null;
		}
	});

	const activeSingleLog = $derived(mode === 'log' ? selectedLog : inlineLog);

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
	onclick={handleBackdropClick}
	onclose={() => (inlineLog = null)}
	aria-labelledby="details-dialog-title"
	class="app-dialog m-auto w-[min(95vw,64rem)] rounded-2xl border border-border bg-card text-card-foreground shadow-2xl"
>
	<!-- Pinned compact header -->
	<div class="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-2.5">
		<div class="flex items-center gap-2">
			{#if inlineLog && mode === 'list'}
				<Button variant="outline" size="sm" onclick={() => (inlineLog = null)}>
					<ArrowLeft class="h-3.5 w-3.5" aria-hidden="true" />
					Back
				</Button>
			{/if}
			<h2 id="details-dialog-title" class="flex items-center gap-1.5 text-sm font-semibold text-foreground sm:text-base">
				<ScrollText class="h-4 w-4 text-accent" aria-hidden="true" />
				{#if activeSingleLog}
					Log Details
				{:else if mode === 'alert' && selectedAlert}
					Alert Details
				{:else}
					Activity Logs &amp; Errors
					<Badge variant="outline">{modalLogs.length}</Badge>
				{/if}
			</h2>
		</div>
		<Button variant="ghost" size="icon" aria-label="Close logs modal" onclick={closeModal}>
			<X class="h-4 w-4" aria-hidden="true" />
		</Button>
	</div>

	{#if activeSingleLog}
		<div class="space-y-3 overflow-hidden p-4 text-xs">
			<div class="flex flex-wrap items-center gap-2">
				<Badge
					variant={activeSingleLog.level === 'error'
						? 'danger'
						: activeSingleLog.level === 'warn'
							? 'warning'
							: 'info'}
				>
					{activeSingleLog.level.toUpperCase()}
				</Badge>
				<Badge variant="outline">{activeSingleLog.provider}</Badge>
				<Badge variant="outline">{activeSingleLog.source}</Badge>
				{#if activeSingleLog.acknowledged_at}
					<Badge variant="success">
						Ack · {new Date(activeSingleLog.acknowledged_at).toLocaleString()}
					</Badge>
				{/if}
				<span class="tabular-nums text-muted-foreground">{new Date(activeSingleLog.ts).toLocaleString()}</span>
			</div>
			<div class="text-sm font-medium text-foreground">{activeSingleLog.summary}</div>
			<pre class="thin-scroll max-h-[46dvh] overflow-auto rounded-lg border border-border bg-surface p-3 font-mono text-[11px] whitespace-pre-wrap text-foreground">{activeSingleLog.details || 'No extra diagnostic details.'}</pre>
		</div>
		<div class="flex flex-wrap items-center justify-end gap-2 border-t border-border bg-surface/60 px-4 py-2.5">
			{#if isUnackedIssueLog(activeSingleLog)}
				<Button
					variant="secondary"
					size="sm"
					disabled={busyLogAction}
					onclick={() => activeSingleLog && onAcknowledgeLog(activeSingleLog)}
				>
					<CheckCheck class="h-3.5 w-3.5" aria-hidden="true" />
					Acknowledge
				</Button>
			{/if}
			{#if isIssueLog(activeSingleLog)}
				<Button
					variant="destructive"
					size="sm"
					disabled={busyLogAction}
					onclick={() => {
						if (activeSingleLog) {
							onDeleteLog(activeSingleLog);
							inlineLog = null;
						}
					}}
				>
					<Trash2 class="h-3.5 w-3.5" aria-hidden="true" />
					Clear
				</Button>
			{/if}
			{#if mode === 'log'}
				<Button variant="outline" size="sm" onclick={onViewAll}>All logs</Button>
			{/if}
		</div>
	{:else if mode === 'alert' && selectedAlert}
		<div class="space-y-3 overflow-hidden p-4 text-xs">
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
			<pre class="thin-scroll max-h-[46dvh] overflow-auto rounded-lg border border-border bg-surface p-3 font-mono text-[11px] whitespace-pre-wrap text-foreground">{selectedAlert.body || 'No alert message body.'}</pre>
		</div>
	{:else}
		<!-- Compact single-row filter bar -->
		<div class="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface/60 px-4 py-2">
			<div class="flex flex-wrap items-center gap-1.5">
				<Select
					id="modal-log-level"
					name="modal-log-level"
					aria-label="Filter by severity"
					bind:value={levelFilter}
					onchange={onReload}
					class="h-7 min-h-0 px-2 py-0.5 text-xs"
				>
					<option value="all">All levels</option>
					<option value="issues">Warnings &amp; errors</option>
					<option value="error">Errors</option>
					<option value="warn">Warnings</option>
					<option value="info">Info</option>
				</Select>
				<Select
					id="modal-log-provider"
					name="modal-log-provider"
					aria-label="Filter by provider"
					bind:value={providerFilter}
					onchange={onReload}
					class="h-7 min-h-0 px-2 py-0.5 text-xs"
				>
					<option value="all">All providers</option>
					<option value="codex">codex</option>
					<option value="antigravity">antigravity</option>
					<option value="opencode">opencode</option>
					<option value="claude">claude</option>
					<option value="system">system</option>
				</Select>
				<Select
					id="modal-log-status"
					name="modal-log-status"
					aria-label="Filter by status"
					bind:value={statusFilter}
					onchange={onReload}
					class="h-7 min-h-0 px-2 py-0.5 text-xs"
				>
					<option value="all">All statuses</option>
					<option value="unacknowledged">Unacknowledged</option>
					<option value="acknowledged">Acknowledged</option>
				</Select>
				<Button
					variant="outline"
					size="sm"
					aria-label="Reload logs"
					title="Reload logs"
					onclick={onReload}
				>
					<RefreshCw class={`h-3.5 w-3.5 ${loading ? 'spin-sync' : ''}`} aria-hidden="true" />
				</Button>
			</div>

			{#if levelFilter !== 'info'}
				<div class="flex flex-wrap items-center gap-1.5">
					<Button
						variant="secondary"
						size="sm"
						disabled={busyLogAction || !hasFilteredUnacked}
						onclick={onAcknowledgeFiltered}
					>
						<CheckCheck class="h-3.5 w-3.5" aria-hidden="true" />
						Ack {filterScopeLabel}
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

		<!-- Zero-scroll paginated list (click any row to inspect trace in sub-view) -->
		<div class="overflow-hidden">
			{#if loading}
				<div class="flex items-center justify-center gap-2 py-8 text-xs text-muted-foreground">
					<span class="buffer-ring !h-3.5 !w-3.5" aria-hidden="true"></span>
					Loading logs…
				</div>
			{:else if modalLogs.length === 0}
				<p class="py-8 text-center text-xs text-muted-foreground">No logs match the selected filter.</p>
			{:else}
				<table class="w-full table-fixed text-left text-xs">
					<thead class="border-b border-border bg-surface/40 text-[11px] text-muted-foreground">
						<tr>
							<th scope="col" class="w-[14%] px-4 py-1.5 font-medium">Level</th>
							<th scope="col" class="w-[16%] px-2 py-1.5 font-medium">Source</th>
							<th scope="col" class="w-[42%] px-2 py-1.5 font-medium">Summary</th>
							<th scope="col" class="w-[16%] px-2 py-1.5 text-right font-medium">Time</th>
							<th scope="col" class="w-[12%] px-4 py-1.5 text-right font-medium">Action</th>
						</tr>
					</thead>
					<tbody class="divide-y divide-border">
						{#each pagedLogs as item (item.id)}
							<tr
								class={`hover-row cursor-pointer ${item.acknowledged_at ? 'opacity-65' : ''}`}
								onclick={() => (inlineLog = item)}
							>
								<td class="px-4 py-2">
									<div class="flex items-center gap-1">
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
											<Badge variant="outline">Ack</Badge>
										{/if}
									</div>
								</td>
								<td class="truncate px-2 py-2 text-muted-foreground">
									<span class="capitalize text-foreground">{item.provider}</span> · {item.source}
								</td>
								<td class="truncate px-2 py-2 font-medium text-foreground">
									{item.summary}
								</td>
								<td class="truncate px-2 py-2 text-right tabular-nums text-[11px] text-muted-foreground">
									{new Date(item.ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}
								</td>
								<td class="px-4 py-2 text-right whitespace-nowrap">
									<div class="inline-flex items-center gap-1">
										{#if isUnackedIssueLog(item)}
											<button
												type="button"
												disabled={busyLogAction}
												title="Acknowledge"
												aria-label={`Acknowledge ${item.summary}`}
												onclick={(e) => {
													e.stopPropagation();
													onAcknowledgeLog(item);
												}}
												class="cursor-pointer rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
											>
												<CheckCheck class="h-3.5 w-3.5" aria-hidden="true" />
											</button>
										{/if}
										{#if isIssueLog(item)}
											<button
												type="button"
												disabled={busyLogAction}
												title="Clear log"
												aria-label={`Clear ${item.summary}`}
												onclick={(e) => {
													e.stopPropagation();
													onDeleteLog(item);
												}}
												class="cursor-pointer rounded p-1 text-danger-fg hover:bg-muted"
											>
												<Trash2 class="h-3.5 w-3.5" aria-hidden="true" />
											</button>
										{/if}
										<button
											type="button"
											title="Inspect full details"
											aria-label={`Inspect ${item.summary}`}
											onclick={(e) => {
												e.stopPropagation();
												inlineLog = item;
											}}
											class="cursor-pointer rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
										>
											<Eye class="h-3.5 w-3.5" aria-hidden="true" />
										</button>
									</div>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>

				<!-- Pagination bar -->
				<div class="flex items-center justify-between border-t border-border bg-surface/60 px-4 py-2 text-[11px] tabular-nums text-muted-foreground">
					<span>
						Showing {(page - 1) * PAGE_SIZE + 1}–{Math.min(page * PAGE_SIZE, modalLogs.length)} of {modalLogs.length} · Click any row for trace
					</span>
					{#if totalPages > 1}
						<div class="flex items-center gap-1.5">
							<Button variant="outline" size="sm" disabled={page <= 1} onclick={() => (page -= 1)}>
								<ChevronLeft class="h-3.5 w-3.5" aria-hidden="true" />
								Prev
							</Button>
							<span class="px-1 font-medium text-foreground">{page} / {totalPages}</span>
							<Button variant="outline" size="sm" disabled={page >= totalPages} onclick={() => (page += 1)}>
								Next
								<ChevronRight class="h-3.5 w-3.5" aria-hidden="true" />
							</Button>
						</div>
					{/if}
				</div>
			{/if}
		</div>
	{/if}
</dialog>
