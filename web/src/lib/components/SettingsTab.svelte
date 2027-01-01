<script lang="ts">
	import { AlertTriangle, Plus, RefreshCw, RotateCcw, Send, Trash2 } from '@lucide/svelte';
	import { api } from '$lib/api';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import Input from '$lib/components/ui/input/Input.svelte';
	import Label from '$lib/components/ui/label/Label.svelte';
	import Select from '$lib/components/ui/select/Select.svelte';
	import Switch from '$lib/components/ui/switch/Switch.svelte';
	import { formatRange } from '$lib/format';
	import { parseTelegramPreviewBlocks, type PreviewLinePart } from '$lib/settings';
	import type { MorningBriefPreview, RatiosPayload, RuntimeSettings, UnpricedModel } from '$lib/types';

	interface Props {
		settings: RuntimeSettings | null;
		unpricedModels: UnpricedModel[];
		dirty?: boolean;
		briefDirty?: boolean;
		saveState?: 'idle' | 'dirty' | 'saving' | 'saved' | 'error';
		saveError?: string;
		onSave: (e: SubmitEvent) => void;
		onDiscard?: () => void;
		onSendMorningBrief: () => void;
		onAddPricingRow: (provider?: string, model?: string) => void;
		onRemovePricingRow: (idx: number) => void;
		onRatiosMutated?: () => void;
		newPriceProvider: string;
		newPriceModel: string;
		newPriceIn: string;
		newPriceCached: string;
		newPriceOut: string;
	}

	let {
		settings = $bindable(null),
		unpricedModels,
		dirty = false,
		briefDirty = false,
		saveState = 'idle',
		saveError = '',
		onSave,
		onDiscard,
		onSendMorningBrief,
		onAddPricingRow,
		onRemovePricingRow,
		onRatiosMutated,
		newPriceProvider = $bindable('opencode'),
		newPriceModel = $bindable(''),
		newPriceIn = $bindable('0.5'),
		newPriceCached = $bindable('0.1'),
		newPriceOut = $bindable('2.0')
	}: Props = $props();

	let briefPreview = $state<MorningBriefPreview | null>(null);
	let briefPreviewLoading = $state(false);
	let briefPreviewError = $state('');
	let ratiosData = $state<RatiosPayload | null>(null);
	let ratiosLoading = $state(false);
	let ratiosError = $state('');
	let resettingBucket = $state('');
	let settingsSection = $state<'general' | 'alerts' | 'providers' | 'pricing' | 'ratios'>('general');

	const previewBlocks = $derived(
		briefPreview?.body ? parseTelegramPreviewBlocks(briefPreview.body) : []
	);
	const styleLabels: Record<string, string> = {
		executive: 'Executive Summary',
		color_blocks: 'Color-Block Meters',
		cards: 'Dashboard Cards',
		detailed: 'Detailed (Monospace)',
		compact: 'Compact'
	};

	async function loadRatios() {
		ratiosLoading = true;
		ratiosError = '';
		try {
			ratiosData = await api.ratios();
		} catch (e) {
			ratiosError = e instanceof Error ? e.message : String(e);
		} finally {
			ratiosLoading = false;
		}
	}

	async function resetRatioForBucket(provider: string, bucket: string) {
		const key = `${provider}|${bucket}`;
		resettingBucket = key;
		ratiosError = '';
		try {
			ratiosData = await api.resetBucketRatios(provider, bucket);
			onRatiosMutated?.();
		} catch (e) {
			ratiosError = e instanceof Error ? e.message : String(e);
		} finally {
			resettingBucket = '';
		}
	}

	$effect(() => {
		if (settings && !ratiosData && !ratiosLoading) {
			void loadRatios();
		}
	});

	async function refreshBriefPreview() {
		if (!settings?.alerts?.morning_brief) return;
		briefPreviewLoading = true;
		briefPreviewError = '';
		try {
			briefPreview = await api.previewMorningBrief(settings.alerts.morning_brief);
		} catch (e) {
			briefPreviewError = e instanceof Error ? e.message : String(e);
		} finally {
			briefPreviewLoading = false;
		}
	}

	$effect(() => {
		const mb = settings?.alerts?.morning_brief;
		if (!mb) return;
		const key = JSON.stringify(mb);
		const timer = window.setTimeout(() => {
			if (key) void refreshBriefPreview();
		}, 350);
		return () => window.clearTimeout(timer);
	});

	function toggleBriefProvider(prov: string) {
		if (!settings?.alerts?.morning_brief) return;
		const cur = settings.alerts.morning_brief.providers ?? [];
		if (cur.includes(prov)) {
			settings.alerts.morning_brief.providers = cur.filter((p) => p !== prov);
		} else {
			settings.alerts.morning_brief.providers = [...cur, prov];
		}
	}

	function clearBriefProviders() {
		if (!settings?.alerts?.morning_brief) return;
		settings.alerts.morning_brief.providers = [];
	}

	function applyAlertPreset(preset: 'minimal' | 'balanced' | 'verbose') {
		if (!settings) return;
		if (preset === 'minimal') {
			settings.alerts = {
				...settings.alerts,
				warn_5h_pct: 95,
				crit_5h_pct: 100,
				warn_weekly_pct: 90,
				weekly_underuse_lead_hours: 48,
				weekly_underuse_min_remaining_pct: 25,
				weekly_target_remaining_pct: 5,
				enable_weekly_monthly_reset_alerts: false,
				enable_special_reset_alerts: true,
				enable_5h_reset_alerts: false,
				enable_start_clock_nudge: false,
				enable_cli_update_alerts: true,
				same_rule_cooldown_minutes: 180,
				reset_group_window_minutes: 45,
				batch_window_seconds: 120,
				fast_unblock_threshold_pct: 90,
				idle_5h_threshold_pct: 5,
				idle_streak_resets: 3,
				silent_info_notifications: true
			};
			return;
		}
		if (preset === 'verbose') {
			settings.alerts = {
				...settings.alerts,
				warn_5h_pct: 70,
				crit_5h_pct: 90,
				warn_weekly_pct: 75,
				weekly_underuse_lead_hours: 48,
				weekly_underuse_min_remaining_pct: 20,
				weekly_target_remaining_pct: 5,
				enable_weekly_monthly_reset_alerts: true,
				enable_special_reset_alerts: true,
				enable_5h_reset_alerts: true,
				enable_start_clock_nudge: true,
				enable_cli_update_alerts: true,
				same_rule_cooldown_minutes: 60,
				reset_group_window_minutes: 15,
				batch_window_seconds: 30,
				fast_unblock_threshold_pct: 85,
				idle_5h_threshold_pct: 5,
				idle_streak_resets: 2,
				silent_info_notifications: false
			};
			return;
		}
		settings.alerts = {
			...settings.alerts,
			warn_5h_pct: 75,
			crit_5h_pct: 90,
			warn_weekly_pct: 80,
			weekly_underuse_lead_hours: 48,
			weekly_underuse_min_remaining_pct: 25,
			weekly_target_remaining_pct: 5,
			enable_weekly_monthly_reset_alerts: true,
			enable_special_reset_alerts: true,
			enable_5h_reset_alerts: true,
			enable_start_clock_nudge: true,
			enable_cli_update_alerts: true,
			same_rule_cooldown_minutes: 120,
			reset_group_window_minutes: 45,
			batch_window_seconds: 60,
			fast_unblock_threshold_pct: 90,
			idle_5h_threshold_pct: 5,
			idle_streak_resets: 2,
			silent_info_notifications: true
		};
	}

	function providerAlertMode(key: string): string {
		const p = settings?.providers[key];
		if (!p) return 'all';
		if (p.mute_alerts) return 'mute_non_auth';
		if (p.mute_5h_alerts) return 'mute_5h';
		return 'all';
	}

	function setProviderAlertMode(key: string, mode: string) {
		if (!settings?.providers[key]) return;
		settings.providers[key].mute_alerts = mode === 'mute_non_auth';
		settings.providers[key].mute_5h_alerts = mode === 'mute_5h';
	}
</script>

{#snippet renderPreviewLine(line: PreviewLinePart)}
	{#if line.kind === 'blank'}
		<div class="h-1.5"></div>
	{:else if line.kind === 'summary'}
		<div class="rounded-md bg-surface/90 px-2 py-1 text-[11px] font-semibold text-foreground">
			{line.rest}
		</div>
	{:else if line.kind === 'header'}
		<div class="flex flex-wrap items-center gap-1 pt-0.5 text-foreground">
			<span class="font-semibold">{line.icon} {line.bold}</span>
			{#if line.code}
				<span class="text-muted-foreground">·</span>
				<code class="rounded bg-surface px-1.5 py-0.5 font-mono text-[11px] text-foreground">{line.code}</code>
			{/if}
			{#if line.rest}
				<span class="text-muted-foreground">{line.rest}</span>
			{/if}
		</div>
	{:else if line.kind === 'color_bar'}
		<div class="flex flex-wrap items-center gap-1 {line.indented ? 'pl-3' : ''}">
			{#if line.code && line.code2}
				<code class="rounded bg-surface px-1 py-0.5 font-mono text-[11px] text-foreground">{line.code}</code>
				<span class="tracking-tight">{line.bars}</span>
				<code class="rounded bg-surface px-1 py-0.5 font-mono text-[11px] tabular-nums text-foreground">{line.code2}</code>
			{:else}
				<span class="tracking-tight">{line.bars}</span>
				{#if line.code}
					<code class="rounded bg-surface px-1.5 py-0.5 font-mono text-[11px] tabular-nums text-foreground">{line.code}</code>
				{/if}
			{/if}
			{#if line.rest}
				<span class="text-muted-foreground">· {line.rest}</span>
			{/if}
		</div>
	{:else if line.kind === 'bar'}
		<div class="flex flex-wrap items-center gap-1 {line.indented ? 'pl-3' : ''}">
			{#if line.icon}<span>{line.icon}</span>{/if}
			<code class="rounded bg-surface px-1.5 py-0.5 font-mono text-[11px] text-foreground">{line.code}</code>
			{#if line.rest}
				<span class="text-muted-foreground">· {line.rest}</span>
			{/if}
		</div>
	{:else if line.kind === 'plan'}
		<div class="text-[11px] text-muted-foreground {line.indented ? 'pl-3' : ''}">
			↳ {#if line.bold}<strong class="text-foreground">{line.bold}</strong> {/if}{line.rest}
		</div>
	{:else if line.kind === 'bullet'}
		<div class={line.indented ? 'pl-3' : ''}>
			• <strong class="text-foreground">{line.bold}</strong>{#if line.rest}<span class="text-muted-foreground"> {line.rest}</span>{/if}
		</div>
	{:else if line.kind === 'callout'}
		<div class="mt-1 rounded-r-md border-l-2 border-accent/70 bg-surface/80 px-2.5 py-1 text-[11px] text-muted-foreground">
			{line.rest}
		</div>
	{:else}
		<div class="text-muted-foreground {line.indented ? 'pl-3' : ''}">{line.rest}</div>
	{/if}
{/snippet}

<section aria-labelledby="settings-heading" class="space-y-3">
	{#if settings}
		<form class="space-y-4" onsubmit={onSave}>
			<div class="flex flex-wrap items-center justify-between gap-2.5">
				<div class="flex flex-wrap items-center gap-2.5">
					<h2 id="settings-heading" class="text-base font-semibold text-foreground">Settings</h2>
					<div
						class="flex flex-wrap items-center gap-0.5 rounded-full border border-border bg-surface p-0.5"
						role="tablist"
						aria-label="Settings sections"
					>
						<button
							type="button"
							role="tab"
							aria-selected={settingsSection === 'general'}
							onclick={() => (settingsSection = 'general')}
							class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
								settingsSection === 'general'
									? 'bg-primary text-primary-foreground'
									: 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Schedule &amp; Poll
						</button>
						<button
							type="button"
							role="tab"
							aria-selected={settingsSection === 'alerts'}
							onclick={() => (settingsSection = 'alerts')}
							class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
								settingsSection === 'alerts'
									? 'bg-primary text-primary-foreground'
									: 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Alerts &amp; Brief
						</button>
						<button
							type="button"
							role="tab"
							aria-selected={settingsSection === 'providers'}
							onclick={() => (settingsSection = 'providers')}
							class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
								settingsSection === 'providers'
									? 'bg-primary text-primary-foreground'
									: 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Providers
						</button>
						<button
							type="button"
							role="tab"
							aria-selected={settingsSection === 'pricing'}
							onclick={() => (settingsSection = 'pricing')}
							class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
								settingsSection === 'pricing'
									? 'bg-primary text-primary-foreground'
									: 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Model Pricing
							{#if unpricedModels.length > 0}
								<span class="ml-1 text-[10px] opacity-85">({unpricedModels.length})</span>
							{/if}
						</button>
						<button
							type="button"
							role="tab"
							aria-selected={settingsSection === 'ratios'}
							onclick={() => (settingsSection = 'ratios')}
							class={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium transition-colors ${
								settingsSection === 'ratios'
									? 'bg-primary text-primary-foreground'
									: 'text-muted-foreground hover:text-foreground'
							}`}
						>
							Learned Ratios
						</button>
					</div>
				</div>
			</div>

			{#if saveState === 'error' && saveError}
				<div
					role="alert"
					class="semantic-danger flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3.5 py-2 text-xs"
				>
					<span class="flex items-center gap-1.5">
						<AlertTriangle class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
						{saveError}
					</span>
					{#if dirty && onDiscard}
						<Button variant="outline" size="sm" onclick={onDiscard}>Revert</Button>
					{/if}
				</div>
			{/if}

			{#if settingsSection === 'general'}
			<Card class="space-y-4 p-4">
				<h3 class="text-sm font-semibold text-foreground">Schedule, Poll Rates, Timezone &amp; Jitter</h3>
				<div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
					<div>
						<Label for="set-poll-interval">Global poll interval (min)</Label>
						<Input id="set-poll-interval" type="number" min="5" max="1440" bind:value={settings.polling.interval_minutes} class="mt-1" />
					</div>
					<div>
						<Label for="set-jitter-min">Jitter min (minutes)</Label>
						<Input id="set-jitter-min" type="number" min="0" max="30" bind:value={settings.polling.jitter_min_minutes} class="mt-1" />
					</div>
					<div>
						<Label for="set-jitter-max">Jitter max (minutes)</Label>
						<Input id="set-jitter-max" type="number" min="0" max="59" bind:value={settings.polling.jitter_max_minutes} class="mt-1" />
					</div>
					<div class="flex items-end gap-3 pb-1">
						<Switch id="set-waking" bind:checked={settings.polling.waking_hours_only} label="Poll during waking hours only" />
						<Label for="set-waking">Waking-hours-only polling</Label>
					</div>
					<div>
						<Label for="set-post-min">Post-reset delay min (min)</Label>
						<Input id="set-post-min" type="number" min="0" max="30" bind:value={settings.polling.post_reset_delay_min_minutes} class="mt-1" />
					</div>
					<div>
						<Label for="set-post-max">Post-reset delay max (min)</Label>
						<Input id="set-post-max" type="number" min="0" max="60" bind:value={settings.polling.post_reset_delay_max_minutes} class="mt-1" />
					</div>
					<div>
						<Label for="set-ver-hours">CLI version check (hours)</Label>
						<Input id="set-ver-hours" type="number" min="1" max="168" bind:value={settings.polling.version_check_interval_hours} class="mt-1" />
					</div>
					<div>
						<Label for="set-tz">Timezone (IANA)</Label>
						<Input id="set-tz" bind:value={settings.timezone} class="mt-1" />
					</div>
					<div>
						<Label for="set-active-start">Active start hour</Label>
						<Input id="set-active-start" type="number" min="0" max="23" bind:value={settings.active_hours.start_hour} class="mt-1" />
					</div>
					<div>
						<Label for="set-active-end">Active end hour (24 = midnight)</Label>
						<Input id="set-active-end" type="number" min="1" max="24" bind:value={settings.active_hours.end_hour} class="mt-1" />
					</div>
					<div>
						<Label for="set-quiet-start">Quiet start hour</Label>
						<Input id="set-quiet-start" type="number" min="0" max="23" bind:value={settings.quiet_hours.start_hour} class="mt-1" />
					</div>
					<div>
						<Label for="set-quiet-end">Quiet end hour (brief trigger)</Label>
						<Input id="set-quiet-end" type="number" min="0" max="24" bind:value={settings.quiet_hours.end_hour} class="mt-1" />
					</div>
					<div>
						<Label for="set-tg-chat">Telegram Chat ID</Label>
						<Input id="set-tg-chat" bind:value={settings.telegram.chat_id} class="mt-1" />
					</div>
					<div class="flex items-end gap-3 pb-1">
						<Switch id="set-tg-enabled" bind:checked={settings.telegram.enabled} label="Enable Telegram outbound alerts" />
						<Label for="set-tg-enabled">Telegram enabled</Label>
					</div>
				</div>
				<p class="text-[11px] text-muted-foreground">
					Poll intervals accept 5–1440 minutes (with random jitter to avoid synchronized hits). Click Save Settings in the header to persist to SQLite and apply immediately.
				</p>
			</Card>
			{/if}

			{#if settingsSection === 'alerts'}
			<Card class="space-y-4 p-4">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<h3 class="text-sm font-semibold text-foreground">Alert Thresholds &amp; Planner Goals</h3>
					<div class="flex flex-wrap items-center gap-1.5" role="group" aria-label="Alert presets">
						<Button variant="outline" size="sm" onclick={() => applyAlertPreset('minimal')}>Minimal</Button>
						<Button variant="outline" size="sm" onclick={() => applyAlertPreset('balanced')}>Balanced</Button>
						<Button variant="outline" size="sm" onclick={() => applyAlertPreset('verbose')}>Verbose</Button>
					</div>
				</div>
				<div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
					<div>
						<Label for="set-warn5">5h Warning (%)</Label>
						<Input id="set-warn5" type="number" min="1" max="100" bind:value={settings.alerts.warn_5h_pct} class="mt-1" />
					</div>
					<div>
						<Label for="set-crit5">5h Critical (%)</Label>
						<Input id="set-crit5" type="number" min="1" max="100" bind:value={settings.alerts.crit_5h_pct} class="mt-1" />
					</div>
					<div>
						<Label for="set-warnw">Weekly Warning (%)</Label>
						<Input id="set-warnw" type="number" min="1" max="100" bind:value={settings.alerts.warn_weekly_pct} class="mt-1" />
					</div>
					<div>
						<Label for="set-lead">Weekly underuse lead (hours)</Label>
						<Input id="set-lead" type="number" min="1" max="168" bind:value={settings.alerts.weekly_underuse_lead_hours} class="mt-1" />
					</div>
					<div>
						<Label for="set-target">Target weekly remaining (%)</Label>
						<Input id="set-target" type="number" min="0" max="50" bind:value={settings.alerts.weekly_target_remaining_pct} class="mt-1" />
					</div>
					<div>
						<Label for="set-minrem">Min remaining for alert (%)</Label>
						<Input id="set-minrem" type="number" min="0" max="100" bind:value={settings.alerts.weekly_underuse_min_remaining_pct} class="mt-1" />
					</div>
					<div>
						<Label for="set-cooldown">Same-rule cooldown (min)</Label>
						<Input id="set-cooldown" type="number" min="0" max="1440" bind:value={settings.alerts.same_rule_cooldown_minutes} class="mt-1" />
					</div>
					<div>
						<Label for="set-reset-group">Reset group window (min)</Label>
						<Input id="set-reset-group" type="number" min="0" max="240" bind:value={settings.alerts.reset_group_window_minutes} class="mt-1" />
					</div>
					<div>
						<Label for="set-fast-unblock">Fast-unblock threshold (%)</Label>
						<Input id="set-fast-unblock" type="number" min="0" max="100" bind:value={settings.alerts.fast_unblock_threshold_pct} class="mt-1" />
					</div>
					<div>
						<Label for="set-idle-pct">Idle 5h threshold (%)</Label>
						<Input id="set-idle-pct" type="number" min="0" max="50" bind:value={settings.alerts.idle_5h_threshold_pct} class="mt-1" />
					</div>
					<div>
						<Label for="set-idle-streak">Idle cycles before notice</Label>
						<Input id="set-idle-streak" type="number" min="1" max="20" bind:value={settings.alerts.idle_streak_resets} class="mt-1" />
					</div>
					<div>
						<Label for="set-batch-sec">Alert batch window (sec)</Label>
						<Input id="set-batch-sec" type="number" min="0" max="600" bind:value={settings.alerts.batch_window_seconds} class="mt-1" />
					</div>
				</div>
				<div class="grid gap-3 pt-2 sm:grid-cols-2 lg:grid-cols-3">
					<div class="flex items-center gap-2.5">
						<Switch id="tog-wm" bind:checked={settings.alerts.enable_weekly_monthly_reset_alerts} label="Weekly and monthly reset alerts" />
						<Label for="tog-wm">Weekly/monthly resets</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="tog-special-reset" bind:checked={settings.alerts.enable_special_reset_alerts} label="Sudden goodwill and consumed credit reset alerts" />
						<Label for="tog-special-reset">Goodwill &amp; credit resets</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="tog-5h" bind:checked={settings.alerts.enable_5h_reset_alerts} label="5-hour reset alerts" />
						<Label for="tog-5h">5-hour resets</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="tog-clock" bind:checked={settings.alerts.enable_start_clock_nudge} label="Start-the-clock nudge" />
						<Label for="tog-clock">Start-the-clock nudge</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="tog-upd" bind:checked={settings.alerts.enable_cli_update_alerts} label="Daily CLI update alerts" />
						<Label for="tog-upd">Daily CLI update alerts</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="tog-silent-info" bind:checked={settings.alerts.silent_info_notifications} label="Silent info pushes" />
						<Label for="tog-silent-info">Silent info pushes</Label>
					</div>
				</div>
			</Card>

			<Card class="space-y-4 p-5">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<div class="flex items-center gap-3">
						<Switch id="tog-mb-enabled" bind:checked={settings.alerts.morning_brief.enabled} label="Enable morning status summary" />
						<div>
							<h3 class="text-sm font-semibold text-foreground">Morning / Start-of-Active-Hours Summary</h3>
							<p class="text-xs text-muted-foreground">
								Grouped provider status sent when active hours start. Selected Telegram style also applies to quota &amp; reset alerts.
							</p>
						</div>
					</div>
					<div class="flex flex-wrap items-center gap-2">
						<Button variant="outline" size="sm" onclick={() => void refreshBriefPreview()} disabled={briefPreviewLoading}>
							<RefreshCw class="h-3.5 w-3.5 {briefPreviewLoading ? 'animate-spin' : ''}" aria-hidden="true" />
							Refresh Preview
						</Button>
						<Button
							variant="secondary"
							size="sm"
							title={briefDirty ? 'Send the current unsaved draft preview to Telegram' : 'Send the morning brief to Telegram now'}
							onclick={onSendMorningBrief}
						>
							<Send class="h-3.5 w-3.5" aria-hidden="true" />
							{briefDirty ? 'Send Draft Now' : 'Send Now'}
						</Button>
					</div>
				</div>

				<div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
					<div>
						<Label for="mb-mode">Schedule</Label>
						<Select id="mb-mode" name="mb-mode" bind:value={settings.alerts.morning_brief.schedule_mode} class="mt-1 w-full bg-card text-xs">
							<option value="quiet_end">When quiet hours end</option>
							<option value="custom_time">Custom time</option>
						</Select>
					</div>
					<div>
						<Label for="mb-time">Custom time (HH:MM)</Label>
						<Input
							id="mb-time"
							placeholder="09:00"
							bind:value={settings.alerts.morning_brief.custom_time}
							disabled={settings.alerts.morning_brief.schedule_mode !== 'custom_time'}
							class="mt-1"
						/>
					</div>
					<div>
						<Label for="mb-delay">Delay after trigger (min)</Label>
						<Input id="mb-delay" type="number" min="0" max="180" bind:value={settings.alerts.morning_brief.delay_minutes} class="mt-1" />
					</div>
					<div>
						<Label for="mb-format">Telegram style</Label>
						<Select id="mb-format" name="mb-format" bind:value={settings.alerts.morning_brief.format} class="mt-1 w-full bg-card text-xs">
							<option value="executive">Executive Summary + Collapsible (Default)</option>
							<option value="color_blocks">Color-Block Meters (8-block emoji)</option>
							<option value="cards">Dashboard Cards (blockquotes + pill bars)</option>
							<option value="detailed">Detailed (monospace progress bars)</option>
							<option value="compact">Compact (minimal text)</option>
						</Select>
					</div>
				</div>

				<div class="grid gap-3 pt-1 sm:grid-cols-2 lg:grid-cols-4">
					<div class="flex items-center gap-2.5">
						<Switch id="mb-silent" bind:checked={settings.alerts.morning_brief.silent} label="Send morning brief silently" />
						<Label for="mb-silent">Silent push</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="mb-merge" bind:checked={settings.alerts.morning_brief.merge_overnight_alerts} label="Merge overnight alerts" />
						<Label for="mb-merge">Merge overnight alerts</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="mb-hide-idle" bind:checked={settings.alerts.morning_brief.hide_inactive_buckets} label="Hide unactivated 0% buckets" />
						<Label for="mb-hide-idle">Hide unactivated 0% buckets</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="mb-inc-5h" bind:checked={settings.alerts.morning_brief.include_5h} label="Include 5h window status" />
						<Label for="mb-inc-5h">Show 5h status</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="mb-inc-wk" bind:checked={settings.alerts.morning_brief.include_weekly_plan} label="Include weekly 5h-block plan" />
						<Label for="mb-inc-wk">Weekly 5h-block plan</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="mb-inc-mo" bind:checked={settings.alerts.morning_brief.include_monthly_plan} label="Include monthly weekly-chunk plan" />
						<Label for="mb-inc-mo">Monthly weekly-chunk plan</Label>
					</div>
					<div class="flex items-center gap-2.5">
						<Switch id="mb-inc-hrs" bind:checked={settings.alerts.morning_brief.include_work_hours} label="Include active coding hours estimate" />
						<Label for="mb-inc-hrs">Active coding hours</Label>
					</div>
				</div>

				<div class="space-y-2">
					<span class="text-xs font-medium text-muted-foreground">Included Providers</span>
					<div class="flex flex-wrap gap-2">
						<button
							type="button"
							onclick={clearBriefProviders}
							class="cursor-pointer rounded-full border px-3 py-1 text-xs font-medium transition {(settings.alerts.morning_brief.providers ?? []).length === 0 ? 'border-accent bg-accent text-accent-foreground' : 'border-border bg-surface text-muted-foreground hover:text-foreground'}"
						>
							All enabled
						</button>
						{#each Object.keys(settings.providers).filter((k) => settings?.providers[k].enabled) as key (key)}
							<button
								type="button"
								onclick={() => toggleBriefProvider(key)}
								class="cursor-pointer rounded-full border px-3 py-1 text-xs font-medium capitalize transition {(settings.alerts.morning_brief.providers ?? []).includes(key) ? 'border-accent bg-accent text-accent-foreground' : 'border-border bg-surface text-muted-foreground hover:text-foreground'}"
							>
								{settings.providers[key].display_name || key}
							</button>
						{/each}
					</div>
				</div>

				<div class="space-y-2 rounded-xl border border-border bg-surface p-4">
					<div class="flex items-center justify-between text-[11px] font-medium text-muted-foreground">
						<span>
							Live Telegram Preview ({styleLabels[settings.alerts.morning_brief.format] ?? settings.alerts.morning_brief.format}{briefDirty ? ' · unsaved draft' : ''})
						</span>
						<span>{settings.alerts.morning_brief.silent ? 'silent push' : 'audible push'}</span>
					</div>
					{#if briefPreviewError}
						<p class="text-xs text-danger-fg">{briefPreviewError}</p>
					{:else if briefPreview?.has_content}
						<div class="space-y-1.5 rounded-lg border border-border/70 bg-card/60 p-3 text-xs text-foreground">
							<div class="text-[11px] text-muted-foreground">
								🤖 <strong class="text-foreground">AI-Tracker</strong> · <em>Morning Brief</em>
							</div>
							<div class="font-semibold text-foreground">🌅 {briefPreview.title}</div>
							<div class="space-y-1 pt-1">
								{#each previewBlocks as block, bIdx (bIdx)}
									{#if block.kind === 'card'}
										<div class="space-y-0.5 rounded-r-lg border-l-[3px] border-accent/75 bg-surface/75 px-2.5 py-2">
											{#each block.lines as line, lIdx (lIdx)}
												{@render renderPreviewLine(line)}
											{/each}
										</div>
									{:else if block.kind === 'expandable'}
										<details open class="rounded-r-lg border-l-[3px] border-primary/70 bg-surface/70 px-2.5 py-1.5 text-[11px]">
											<summary class="cursor-pointer font-medium text-foreground select-none">
												<strong>{block.headerBold}</strong>{#if block.headerRest}<span class="font-normal text-muted-foreground"> {block.headerRest}</span>{/if}
											</summary>
											{#if block.lines.length > 0}
												<div class="mt-1 space-y-0.5">
													{#each block.lines as line, lIdx (lIdx)}
														{@render renderPreviewLine(line)}
													{/each}
												</div>
											{/if}
										</details>
									{:else}
										{@render renderPreviewLine(block.line)}
									{/if}
								{/each}
							</div>
						</div>
					{:else}
						<p class="text-xs text-muted-foreground">No matching active provider snapshots to preview yet.</p>
					{/if}
				</div>
			</Card>
			{/if}

			{#if settingsSection === 'providers'}
			<Card class="space-y-4 p-4">
				<h3 class="text-sm font-semibold text-foreground">Providers, Monthly Plans &amp; Poll Overrides</h3>
				<div class="grid gap-4 md:grid-cols-2">
					{#each Object.keys(settings.providers) as key (key)}
						<div class="space-y-3 rounded-xl border border-border bg-surface p-4">
							<div class="flex items-center justify-between">
								<span class="font-medium capitalize text-foreground">{settings.providers[key].display_name || key}</span>
								<Switch id={`prov-en-${key}`} bind:checked={settings.providers[key].enabled} label={`Enable ${key} provider`} />
							</div>
							<div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
								<div>
									<Label for={`prov-price-${key}`}>Monthly ($)</Label>
									<Input id={`prov-price-${key}`} type="number" min="0" step="0.01" bind:value={settings.providers[key].monthly_price_usd} class="mt-1" />
								</div>
								<div>
									<Label for={`prov-day-${key}`}>Billing day</Label>
									<Input id={`prov-day-${key}`} type="number" min="1" max="28" bind:value={settings.providers[key].billing_reset_day} class="mt-1" />
								</div>
								<div>
									<Label for={`prov-poll-${key}`}>Poll (min, 0=global)</Label>
									<Input id={`prov-poll-${key}`} type="number" min="0" max="1440" bind:value={settings.providers[key].poll_interval_minutes} class="mt-1" />
								</div>
								<div>
									<Label for={`prov-5h-${key}`}>5h cap</Label>
									<Select
										id={`prov-5h-${key}`}
										name={`prov-5h-${key}`}
										bind:value={settings.providers[key].has_5h_limit_override}
										class="mt-1 w-full bg-card text-xs"
									>
										<option value="auto">Auto</option>
										<option value="true">Has 5h cap</option>
										<option value="false">No 5h cap</option>
									</Select>
								</div>
								<div>
									<Label for={`prov-5h-share-${key}`}>5h → Wk prior (%)</Label>
									<Input
										id={`prov-5h-share-${key}`}
										type="number"
										min="0"
										max="100"
										step="0.5"
										bind:value={settings.providers[key].five_hour_share_pct}
										class="mt-1"
									/>
								</div>
								<div>
									<Label for={`prov-wk-share-${key}`}>Wk → Mo prior (%)</Label>
									<Input
										id={`prov-wk-share-${key}`}
										type="number"
										min="0"
										max="100"
										step="1"
										bind:value={settings.providers[key].weekly_share_pct}
										class="mt-1"
									/>
								</div>
								<div class="sm:col-span-2">
									<Label for={`prov-alerts-${key}`}>Alerts</Label>
									<Select
										id={`prov-alerts-${key}`}
										name={`prov-alerts-${key}`}
										value={providerAlertMode(key)}
										onchange={(e) => setProviderAlertMode(key, (e.currentTarget as HTMLSelectElement).value)}
										class="mt-1 w-full bg-card text-xs"
									>
										<option value="all">All alerts</option>
										<option value="mute_5h">Mute 5h alerts</option>
										<option value="mute_non_auth">Mute non-auth</option>
									</Select>
								</div>
							</div>
						</div>
					{/each}
				</div>
			</Card>
			{/if}

			{#if settingsSection === 'pricing'}
			<Card class="space-y-4 p-4">
				<div>
					<h3 class="text-sm font-semibold text-foreground">Model API List Pricing ($ per 1M tokens)</h3>
					<p class="mt-1 text-xs text-muted-foreground">
						Unlisted observed models automatically fall back to their provider's <code>default</code> row.
					</p>
				</div>
				{#if unpricedModels.length > 0}
					<div class="semantic-warning flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-xs">
						<span>Observed models using default pricing:</span>
						{#each unpricedModels as um (`${um.provider}:${um.model}`)}
							<button
								type="button"
								onclick={() => onAddPricingRow(um.provider, um.model)}
								class="inline-flex cursor-pointer items-center gap-1 rounded-full border border-current/40 bg-card/50 px-2.5 py-0.5 font-medium hover:opacity-85"
							>
								<Plus class="h-3 w-3" aria-hidden="true" />
								Add {um.provider}/{um.model}
							</button>
						{/each}
					</div>
				{/if}
				<div class="overflow-x-auto">
					<table class="w-full text-left text-xs">
						<caption class="sr-only">Editable reference API list pricing per 1M tokens for each provider and model.</caption>
						<thead class="border-b border-border bg-surface text-muted-foreground">
							<tr>
								<th scope="col" class="px-3 py-2 font-medium">Provider</th>
								<th scope="col" class="px-3 py-2 font-medium">Model</th>
								<th scope="col" class="px-3 py-2 font-medium">Input ($/1M)</th>
								<th scope="col" class="px-3 py-2 font-medium">Cached In ($/1M)</th>
								<th scope="col" class="px-3 py-2 font-medium">Output ($/1M)</th>
								<th scope="col" class="px-3 py-2 font-medium">Reasoning ($/1M)</th>
								<th scope="col" class="px-3 py-2 text-right font-medium">Action</th>
							</tr>
						</thead>
						<tbody class="divide-y divide-border">
							{#each settings.model_pricing as row, i (`${row.provider}:${row.model}:${i}`)}
								<tr>
									<td class="px-3 py-2 capitalize text-muted-foreground">{row.provider}</td>
									<td class="px-3 py-2 font-medium text-foreground">{row.model}</td>
									<td class="px-3 py-2"><Input type="number" step="0.001" min="0" aria-label={`${row.provider} ${row.model} input price per 1M`} bind:value={row.input_per_1m} class="min-w-20" /></td>
									<td class="px-3 py-2"><Input type="number" step="0.001" min="0" aria-label={`${row.provider} ${row.model} cached input price per 1M`} bind:value={row.cached_input_per_1m} class="min-w-20" /></td>
									<td class="px-3 py-2"><Input type="number" step="0.001" min="0" aria-label={`${row.provider} ${row.model} output price per 1M`} bind:value={row.output_per_1m} class="min-w-20" /></td>
									<td class="px-3 py-2"><Input type="number" step="0.001" min="0" aria-label={`${row.provider} ${row.model} reasoning price per 1M`} bind:value={row.reasoning_per_1m} class="min-w-20" /></td>
									<td class="px-3 py-2 text-right">
										{#if row.model !== 'default'}
											<Button variant="ghost" size="icon" aria-label={`Remove ${row.provider} ${row.model} pricing row`} onclick={() => onRemovePricingRow(i)}>
												<Trash2 class="h-3.5 w-3.5 text-danger-fg" aria-hidden="true" />
											</Button>
										{:else}
											<span class="text-[11px] text-muted-foreground">fallback</span>
										{/if}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
				<div class="grid gap-3 rounded-lg border border-border bg-surface p-3 sm:grid-cols-6 sm:items-end">
					<div>
						<Label for="new-price-prov">Provider</Label>
						<Select id="new-price-prov" name="new-price-prov" bind:value={newPriceProvider} class="mt-1 w-full bg-card text-xs">
							<option value="codex">codex</option>
							<option value="antigravity">antigravity</option>
							<option value="opencode">opencode</option>
							<option value="claude">claude</option>
						</Select>
					</div>
					<div>
						<Label for="new-price-model">Model ID</Label>
						<Input id="new-price-model" placeholder="e.g. model-name" bind:value={newPriceModel} class="mt-1" />
					</div>
					<div>
						<Label for="new-price-in">In ($/1M)</Label>
						<Input id="new-price-in" type="number" step="0.001" min="0" bind:value={newPriceIn} class="mt-1" />
					</div>
					<div>
						<Label for="new-price-cached">Cached ($/1M)</Label>
						<Input id="new-price-cached" type="number" step="0.001" min="0" bind:value={newPriceCached} class="mt-1" />
					</div>
					<div>
						<Label for="new-price-out">Out ($/1M)</Label>
						<Input id="new-price-out" type="number" step="0.001" min="0" bind:value={newPriceOut} class="mt-1" />
					</div>
					<div>
						<Button variant="secondary" class="w-full" onclick={() => onAddPricingRow()}>
							<Plus class="h-3.5 w-3.5" aria-hidden="true" />
							Add model
						</Button>
					</div>
				</div>
			</Card>
			{/if}
		</form>

		{#if settingsSection === 'ratios'}
		<Card class="space-y-4 p-4">
			<div class="flex flex-wrap items-center justify-between gap-2">
				<div>
					<h3 class="text-sm font-semibold text-foreground">Learned Window Ratios &amp; Model Weights</h3>
					<p class="mt-0.5 text-xs text-muted-foreground">
						Empirical low / mid / high conversion bands (5h : weekly : monthly). Reset a bucket if you upgrade or change subscription tiers.
					</p>
				</div>
				<Button variant="outline" size="sm" onclick={() => void loadRatios()} disabled={ratiosLoading}>
					<RefreshCw class="h-3.5 w-3.5 {ratiosLoading ? 'animate-spin' : ''}" aria-hidden="true" />
					Refresh
				</Button>
			</div>

			{#if ratiosError}
				<p class="text-xs text-danger-fg">{ratiosError}</p>
			{:else if ratiosData && ratiosData.buckets.length > 0}
				<div class="grid gap-3 md:grid-cols-2">
					{#each ratiosData.buckets as rb (`${rb.provider}:${rb.bucket_group}`)}
						<div class="space-y-2 rounded-xl border border-border bg-surface p-3.5 text-xs tabular-nums">
							<div class="flex items-center justify-between gap-2">
								<div>
									<span class="font-semibold text-foreground">{rb.display_name}</span>
									<span class="ml-1 text-muted-foreground">({rb.bucket_group})</span>
								</div>
								<Button
									variant="outline"
									size="sm"
									disabled={resettingBucket === `${rb.provider}|${rb.bucket_group}`}
									onclick={() => void resetRatioForBucket(rb.provider, rb.bucket_group)}
								>
									<RotateCcw class="h-3 w-3" aria-hidden="true" />
									Reset learned
								</Button>
							</div>
							{#if rb.five_h_to_weekly}
								<div class="flex flex-wrap items-center justify-between gap-1 text-[11px]">
									<span class="text-muted-foreground">
										1 full 5h → <strong class="text-foreground">{rb.five_h_to_weekly.mid_pct.toFixed(1)}% wk</strong>
										({formatRange(rb.five_h_to_weekly.low_pct, rb.five_h_to_weekly.high_pct, 1, '%')})
										· 1 wk ≈ {formatRange(rb.five_h_to_weekly.inverse_low, rb.five_h_to_weekly.inverse_high, 1, '×')} 5h
									</span>
									<Badge variant={rb.five_h_to_weekly.source === 'learned' ? 'success' : 'outline'}>
										{rb.five_h_to_weekly.source} · {rb.five_h_to_weekly.samples_seen}s
									</Badge>
								</div>
							{/if}
							{#if rb.weekly_to_monthly}
								<div class="flex flex-wrap items-center justify-between gap-1 text-[11px]">
									<span class="text-muted-foreground">
										1 full wk → <strong class="text-foreground">{rb.weekly_to_monthly.mid_pct.toFixed(1)}% mo</strong>
										({formatRange(rb.weekly_to_monthly.low_pct, rb.weekly_to_monthly.high_pct, 1, '%')})
									</span>
									<Badge variant={rb.weekly_to_monthly.source === 'learned' ? 'success' : 'outline'}>
										{rb.weekly_to_monthly.source} · {rb.weekly_to_monthly.samples_seen}s
									</Badge>
								</div>
							{/if}
							{#if rb.five_h_to_monthly}
								<div class="flex flex-wrap items-center justify-between gap-1 text-[11px]">
									<span class="text-muted-foreground">
										1 full 5h → <strong class="text-foreground">{rb.five_h_to_monthly.mid_pct.toFixed(1)}% mo</strong>
										({formatRange(rb.five_h_to_monthly.low_pct, rb.five_h_to_monthly.high_pct, 1, '%')})
									</span>
									<Badge variant="outline">{rb.five_h_to_monthly.source}</Badge>
								</div>
							{/if}
							{#if rb.triangle_warning}
								<p class="text-[11px] text-warning-fg">
									Direct 5h→mo diverges {rb.triangle_divergence_pct?.toFixed(0)}% from implied 5h→wk→mo ({rb.implied_5h_to_monthly?.toFixed(1)}%).
								</p>
							{/if}
						</div>
					{/each}
				</div>
			{:else if !ratiosLoading}
				<p class="text-xs text-muted-foreground">No authoritative quota buckets yet.</p>
			{/if}

			{#if ratiosData && ratiosData.model_weights.length > 0}
				<div class="overflow-x-auto pt-1">
					<table class="w-full text-left text-xs tabular-nums">
						<caption class="sr-only">Learned model quota weights per 1M weighted tokens.</caption>
						<thead class="border-b border-border bg-surface text-muted-foreground">
							<tr>
								<th scope="col" class="px-3 py-2 font-medium">Provider</th>
								<th scope="col" class="px-3 py-2 font-medium">Model</th>
								<th scope="col" class="px-3 py-2 font-medium">Effort</th>
								<th scope="col" class="px-3 py-2 text-right font-medium">5h % / 1M wt</th>
								<th scope="col" class="px-3 py-2 text-right font-medium">Wk % / 1M wt</th>
								<th scope="col" class="px-3 py-2 text-right font-medium">Samples</th>
							</tr>
						</thead>
						<tbody class="divide-y divide-border">
							{#each ratiosData.model_weights as mw (`${mw.provider}:${mw.model}:${mw.effort}`)}
								<tr class="hover-row">
									<td class="px-3 py-1.5 capitalize text-muted-foreground">{mw.provider}</td>
									<td class="px-3 py-1.5 font-medium text-foreground">{mw.model}</td>
									<td class="px-3 py-1.5 text-muted-foreground">{mw.effort}</td>
									<td class="px-3 py-1.5 text-right text-foreground">{mw.pct_5h_per_1m_weighted.toFixed(1)}%</td>
									<td class="px-3 py-1.5 text-right text-foreground">{mw.pct_weekly_per_1m_weighted.toFixed(2)}%</td>
									<td class="px-3 py-1.5 text-right text-muted-foreground">{mw.samples_seen} ({Math.round(mw.confidence * 100)}%)</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</Card>
		{/if}
	{:else}
		<Card class="flex items-center gap-2 p-6 text-sm text-muted-foreground">
			<span class="buffer-ring" aria-hidden="true"></span>
			Loading settings...
		</Card>
	{/if}
</section>
