<script lang="ts">
	import {
		Check,
		ChevronLeft,
		ChevronRight,
		Copy,
		ExternalLink,
		Info,
		RefreshCw,
		Server,
		ShieldAlert,
		Terminal,
		X
	} from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import { formatCountdown, formatTimeAgo } from '$lib/format';
	import type { ConnectedClient, ProviderHealth } from '$lib/types';

	interface Props {
		dialog: HTMLDialogElement | null;
		health: ProviderHealth | null;
		clients: ConnectedClient[];
		hubHostId?: string;
		nowMs: number;
		checkingVersion: boolean;
		polling: boolean;
		onCheckVersion: (provider: string) => void;
		onPoll: (provider: string) => void;
		onRetryAuth: (provider: string) => void;
	}

	let {
		dialog = $bindable(null),
		health,
		clients,
		hubHostId = '',
		nowMs,
		checkingVersion,
		polling,
		onCheckVersion,
		onPoll,
		onRetryAuth
	}: Props = $props();

	const HOSTS_PER_PAGE = 2;
	let activeTab = $state<'machines' | 'diagnostics' | 'error'>('machines');
	let hostPage = $state<number>(1);
	let copiedCmd = $state<string>('');

	$effect(() => {
		const _p = health?.provider;
		if (_p) {
			activeTab = 'machines';
			hostPage = 1;
		}
	});

	function handleBackdropClick(e: MouseEvent) {
		if (e.target === dialog) dialog?.close();
	}

	async function copyCommand(cmd: string) {
		try {
			await navigator.clipboard.writeText(cmd);
			copiedCmd = cmd;
			window.setTimeout(() => {
				if (copiedCmd === cmd) copiedCmd = '';
			}, 2000);
		} catch {
			// Ignore clipboard permission errors on insecure contexts.
		}
	}

	function envLabel(env?: string): string {
		switch (env) {
			case 'docker-bind-mount':
				return 'Docker bind-mount';
			case 'docker-image':
				return 'Docker image';
			case 'host-mise':
				return 'Host · mise';
			case 'host-npm':
				return 'Host · npm';
			case 'host':
				return 'Host binary';
			default:
				return '';
		}
	}

	const providerClients = $derived(
		health ? clients.filter((c) => c.provider === health.provider) : []
	);
	const hostRows = $derived(health?.host_versions ?? []);
	const hostTotalPages = $derived(Math.max(1, Math.ceil(hostRows.length / HOSTS_PER_PAGE)));
	const pagedHosts = $derived(
		hostRows.slice((hostPage - 1) * HOSTS_PER_PAGE, hostPage * HOSTS_PER_PAGE)
	);
</script>

<dialog
	bind:this={dialog}
	onclick={handleBackdropClick}
	aria-labelledby="provider-info-dialog-title"
	class="app-dialog m-auto w-[min(95vw,60rem)] rounded-2xl border border-border bg-card text-card-foreground shadow-2xl"
>
	{#if health}
		<!-- Pinned compact header with tabs -->
		<div class="border-b border-border px-4 py-2.5">
			<div class="flex flex-wrap items-center justify-between gap-2">
				<div class="flex flex-wrap items-center gap-2">
					<h2 id="provider-info-dialog-title" class="flex items-center gap-1.5 text-sm font-semibold text-foreground sm:text-base">
						<Info class="h-4 w-4 text-accent" aria-hidden="true" />
						{health.display_name || health.provider}
						<span class="text-xs font-normal text-muted-foreground">({health.provider})</span>
					</h2>
					{#if health.circuit_open || !health.auth_ok}
						<Badge variant="danger">Re-login required</Badge>
					{:else}
						<Badge variant="success">Healthy</Badge>
					{/if}
					{#if health.schema_drift_detected}
						<Badge variant="warning">Schema drift</Badge>
					{/if}
					{#if health.update_available && health.latest_cli_version}
						<Badge variant="warning">Update → {health.latest_cli_version}</Badge>
					{:else if health.latest_cli_version}
						<Badge variant="outline">Latest {health.latest_cli_version}</Badge>
					{/if}
				</div>
				<Button variant="ghost" size="icon" aria-label="Close provider info modal" onclick={() => dialog?.close()}>
					<X class="h-4 w-4" aria-hidden="true" />
				</Button>
			</div>

			<div class="mt-2 flex flex-wrap items-center gap-1.5" role="tablist" aria-label="Provider info sections">
				<button
					type="button"
					role="tab"
					aria-selected={activeTab === 'machines'}
					onclick={() => (activeTab = 'machines')}
					class={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
						activeTab === 'machines'
							? 'border-primary bg-primary text-primary-foreground'
							: 'border-border bg-surface text-muted-foreground hover:text-foreground'
					}`}
				>
					<Server class="h-3 w-3" aria-hidden="true" />
					Machines &amp; CLI ({hostRows.length})
				</button>
				<button
					type="button"
					role="tab"
					aria-selected={activeTab === 'diagnostics'}
					onclick={() => (activeTab = 'diagnostics')}
					class={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
						activeTab === 'diagnostics'
							? 'border-primary bg-primary text-primary-foreground'
							: 'border-border bg-surface text-muted-foreground hover:text-foreground'
					}`}
				>
					Poller &amp; Clients ({providerClients.length})
				</button>
				{#if health.last_error}
					<button
						type="button"
						role="tab"
						aria-selected={activeTab === 'error'}
						onclick={() => (activeTab = 'error')}
						class={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
							activeTab === 'error'
								? 'border-destructive bg-destructive text-destructive-foreground'
								: 'semantic-danger'
						}`}
					>
						<ShieldAlert class="h-3 w-3" aria-hidden="true" />
						Last Error
					</button>
				{/if}
			</div>
		</div>

		<!-- Zero-scroll tabbed body -->
		<div class="overflow-hidden px-4 py-3.5">
			{#if activeTab === 'machines'}
				<div class="space-y-2.5">
					{#if hostRows.length === 0}
						<div class="rounded-xl border border-border bg-surface p-4 text-xs text-muted-foreground">
							No per-machine CLI version report recorded yet. Click <strong>Check CLI Version</strong> below to inspect the hub ({hubHostId || 'hub'}).
						</div>
					{:else}
						<div class={`grid gap-3 ${pagedHosts.length > 1 ? 'lg:grid-cols-2' : ''}`}>
							{#each pagedHosts as hv (`${health.provider}:${hv.host_id}`)}
								<div
									class="space-y-2 rounded-xl border border-border bg-surface p-3 text-xs"
									style={hv.update_available ? 'border-color: var(--warning-border);' : ''}
								>
									<div class="flex flex-wrap items-center justify-between gap-1.5">
										<div class="flex flex-wrap items-center gap-1.5">
											<span class="font-semibold text-foreground">{hv.host_id}</span>
											<Badge variant={hv.host_role === 'hub' ? 'info' : 'outline'}>
												{hv.host_role === 'hub' ? 'Hub' : 'Agent'}
											</Badge>
											{#if envLabel(hv.environment)}
												<Badge variant={hv.environment === 'docker-bind-mount' ? 'warning' : 'outline'}>
													{envLabel(hv.environment)}
												</Badge>
											{/if}
										</div>
										<div class="flex items-center gap-1.5 tabular-nums">
											<span class="font-mono text-foreground">{hv.installed_version || 'unknown'}</span>
											{#if hv.update_available && (hv.latest_version || health.latest_cli_version)}
												<Badge variant="warning">→ {hv.latest_version || health.latest_cli_version}</Badge>
											{:else if hv.installed_version}
												<Badge variant="success">Current</Badge>
											{/if}
										</div>
									</div>

									<dl class="grid gap-1.5 rounded-lg border border-border/70 bg-card p-2.5 font-mono text-[11px] sm:grid-cols-2">
										<div>
											<dt class="font-sans text-[10px] text-muted-foreground">Checked path</dt>
											<dd class="break-all text-foreground">{hv.binary_path || hv.cli_binary || health.cli_binary || '—'}</dd>
										</div>
										<div>
											<dt class="font-sans text-[10px] text-muted-foreground">
												{hv.environment === 'docker-bind-mount' ? 'Host bind-mount source' : 'Resolved path'}
											</dt>
											<dd class="break-all text-foreground">{hv.resolved_path || hv.install_source || '—'}</dd>
										</div>
										<div class="flex flex-wrap items-center justify-between gap-2 font-sans text-[10px] text-muted-foreground sm:col-span-2">
											<span class="truncate font-mono">{hv.raw_output || ''}</span>
											<span>Reported {formatTimeAgo(hv.reported_at, nowMs)}</span>
										</div>
									</dl>

									{#if hv.environment === 'docker-bind-mount' && hv.update_available}
										<div class="semantic-warning rounded-lg border px-2.5 py-1.5 text-[11px]">
											<strong>Stale bind-mount:</strong> Switch version-pinned path in <code class="font-mono">deploy/docker-compose.override.yml</code> to <code class="font-mono">latest</code> and recreate <code class="font-mono">hub</code> with <code class="font-mono">--env-file .env</code>.
										</div>
									{/if}

									{#if hv.upgrade_commands && hv.upgrade_commands.length > 0 && hv.update_available}
										<div class="space-y-1.5">
											<div class="flex items-center gap-1 text-[11px] font-semibold text-foreground">
												<Terminal class="h-3 w-3 text-accent" aria-hidden="true" />
												Upgrade commands
											</div>
											{#each hv.upgrade_commands as cmd (`${hv.host_id}:${cmd.label}`)}
												<div class="space-y-0.5 rounded-lg border border-border bg-background p-2">
													<div class="flex items-center justify-between gap-2">
														<span class="text-[11px] font-medium text-foreground">{cmd.label}</span>
														<button
															type="button"
															onclick={() => void copyCommand(cmd.command)}
															class="inline-flex cursor-pointer items-center gap-1 rounded-md border border-border bg-card px-2 py-0.5 text-[10px] font-medium text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
														>
															{#if copiedCmd === cmd.command}
																<Check class="h-3 w-3 text-success-fg" aria-hidden="true" />
																Copied
															{:else}
																<Copy class="h-3 w-3" aria-hidden="true" />
																Copy
															{/if}
														</button>
													</div>
													<pre class="overflow-x-auto font-mono text-[11px] whitespace-pre-wrap text-accent">{cmd.command}</pre>
												</div>
											{/each}
										</div>
									{/if}
								</div>
							{/each}
						</div>

						{#if hostTotalPages > 1}
							<div class="flex items-center justify-between text-[11px] tabular-nums text-muted-foreground">
								<span>Machines {(hostPage - 1) * HOSTS_PER_PAGE + 1}–{Math.min(hostPage * HOSTS_PER_PAGE, hostRows.length)} of {hostRows.length}</span>
								<div class="flex items-center gap-1">
									<Button variant="outline" size="sm" disabled={hostPage <= 1} onclick={() => (hostPage -= 1)}>
										<ChevronLeft class="h-3.5 w-3.5" aria-hidden="true" />
									</Button>
									<span class="px-1 text-foreground">{hostPage} / {hostTotalPages}</span>
									<Button variant="outline" size="sm" disabled={hostPage >= hostTotalPages} onclick={() => (hostPage += 1)}>
										<ChevronRight class="h-3.5 w-3.5" aria-hidden="true" />
									</Button>
								</div>
							</div>
						{/if}
					{/if}
				</div>
			{:else if activeTab === 'diagnostics'}
				<div class="grid gap-3 lg:grid-cols-12">
					<div class={`space-y-2 rounded-xl border border-border bg-surface p-3.5 text-xs ${providerClients.length > 0 ? 'lg:col-span-7' : 'lg:col-span-12'}`}>
						<h3 class="text-[11px] font-semibold tracking-wide text-muted-foreground uppercase">
							Poller &amp; Registry Diagnostics
						</h3>
						<dl class="grid gap-2 tabular-nums sm:grid-cols-2">
							<div>
								<dt class="text-[10px] text-muted-foreground">CLI binary / package</dt>
								<dd class="font-mono text-foreground">
									{health.cli_binary || '—'}
									{#if health.npm_package}
										<span class="text-muted-foreground"> ({health.npm_package})</span>
									{/if}
								</dd>
							</div>
							<div>
								<dt class="text-[10px] text-muted-foreground">Poll cadence / 5h cap</dt>
								<dd class="text-foreground">
									Every {health.poll_interval_minutes ?? 60}m · {health.has_5h_limit_override || 'auto'}
								</dd>
							</div>
							<div>
								<dt class="text-[10px] text-muted-foreground">Last poll / success</dt>
								<dd class="text-foreground">
									{formatTimeAgo(health.last_poll_at, nowMs)} · ok {formatTimeAgo(health.last_success_at, nowMs)}
								</dd>
							</div>
							<div>
								<dt class="text-[10px] text-muted-foreground">Next poll / version check</dt>
								<dd class="text-foreground">
									{health.next_poll_at ? formatCountdown(health.next_poll_at, nowMs) : '—'} · {formatTimeAgo(health.last_version_check_at, nowMs)}
								</dd>
							</div>
							{#if health.version_source_url}
								<div class="sm:col-span-2">
									<dt class="text-[10px] text-muted-foreground">Version registry URL</dt>
									<dd>
										<a
											href={health.version_source_url}
											target="_blank"
											rel="noopener noreferrer"
											class="inline-flex items-center gap-1 font-mono text-[11px] break-all text-accent underline hover:opacity-85"
										>
											{health.version_source_url}
											<ExternalLink class="h-3 w-3 shrink-0" aria-hidden="true" />
										</a>
									</dd>
								</div>
							{/if}
						</dl>
					</div>

					{#if providerClients.length > 0}
						<div class="space-y-2 rounded-xl border border-border bg-surface p-3.5 text-xs lg:col-span-5">
							<h3 class="text-[11px] font-semibold tracking-wide text-muted-foreground uppercase">
								Connected Clients ({providerClients.length})
							</h3>
							<div class="flex flex-wrap gap-1.5">
								{#each providerClients as cl (`${cl.provider}:${cl.client_app}:${cl.host_id}`)}
									<span class="inline-flex items-center gap-1.5 rounded-lg border border-border bg-card px-2 py-1 text-[11px] tabular-nums">
										<span class="live-dot" aria-hidden="true">
											{#if cl.active}
												<span class="live-dot-ring bg-[#4ade80]"></span>
												<span class="live-dot-core bg-[#4ade80]"></span>
											{:else}
												<span class="live-dot-core bg-[#71717a]"></span>
											{/if}
										</span>
										<strong class="text-foreground">{cl.host_id}</strong>
										<span class="text-muted-foreground">· {cl.client_app} · {cl.events_24h}/24h</span>
									</span>
								{/each}
							</div>
						</div>
					{/if}
				</div>
			{:else if activeTab === 'error' && health.last_error}
				<div class="semantic-danger rounded-xl border p-3 text-xs">
					<div class="mb-1.5 flex items-center gap-1.5 font-semibold">
						<ShieldAlert class="h-4 w-4 shrink-0" aria-hidden="true" />
						Last recorded error
					</div>
					<pre class="thin-scroll max-h-[44dvh] overflow-auto font-mono text-[11px] whitespace-pre-wrap">{health.last_error}</pre>
				</div>
			{/if}
		</div>

		<!-- Pinned footer -->
		<div class="flex flex-wrap items-center justify-between gap-2 border-t border-border bg-surface/60 px-4 py-2.5">
			<span class="text-[11px] text-muted-foreground">
				Click <strong>Check CLI Version</strong> after upgrading a binary or recreating <code class="font-mono">hub</code>.
			</span>
			<div class="flex flex-wrap items-center gap-2">
				{#if health.cli_binary}
					<Button
						variant="secondary"
						size="sm"
						disabled={checkingVersion}
						onclick={() => health && onCheckVersion(health.provider)}
					>
						<RefreshCw class={`h-3.5 w-3.5 ${checkingVersion ? 'spin-sync' : ''}`} aria-hidden="true" />
						{checkingVersion ? 'Checking…' : 'Check CLI Version'}
					</Button>
				{/if}
				{#if health.circuit_open || !health.auth_ok}
					<Button variant="destructive" size="sm" onclick={() => health && onRetryAuth(health.provider)}>
						Retry Auth
					</Button>
				{:else}
					<Button variant="outline" size="sm" disabled={polling} onclick={() => health && onPoll(health.provider)}>
						<RefreshCw class={`h-3.5 w-3.5 ${polling ? 'spin-sync' : ''}`} aria-hidden="true" />
						Poll Now
					</Button>
				{/if}
			</div>
		</div>
	{/if}
</dialog>
