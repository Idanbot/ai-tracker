<script lang="ts">
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Card from '$lib/components/ui/card/Card.svelte';
	import Label from '$lib/components/ui/label/Label.svelte';
	import Select from '$lib/components/ui/select/Select.svelte';
	import { formatHours, formatRange, formatTokens, simulateHoursLeft } from '$lib/format';
	import {
		effortsForModel,
		findBucketForModel,
		findModelRow,
		uniqueModels,
		uniqueProviders
	} from '$lib/selectors';
	import type { BucketView, ModelRow } from '$lib/types';

	interface Props {
		models: ModelRow[];
		buckets: BucketView[];
	}

	let { models, buckets }: Props = $props();

	let simProvider = $state<string>('');
	let simModel = $state<string>('');
	let simEffort = $state<string>('');

	const providerOptions = $derived(uniqueProviders(models));
	const modelOptions = $derived(uniqueModels(models, simProvider || 'all'));
	const effortOptions = $derived.by(() => {
		if (!simModel) return [];
		const sep = simModel.indexOf('|');
		if (sep < 0) return [];
		return effortsForModel(models, simModel.slice(0, sep), simModel.slice(sep + 1));
	});

	function syncSelection(rows = models) {
		const provs = uniqueProviders(rows);
		if (provs.length === 0) {
			simProvider = '';
			simModel = '';
			simEffort = '';
			return;
		}
		if (!provs.includes(simProvider)) {
			simProvider = provs[0];
		}
		const mOpts = uniqueModels(rows, simProvider);
		if (mOpts.length === 0) {
			simModel = '';
			simEffort = '';
			return;
		}
		if (!mOpts.some((m) => m.key === simModel)) {
			simModel = mOpts[0].key;
		}
		const sep = simModel.indexOf('|');
		const eOpts = sep >= 0 ? effortsForModel(rows, simModel.slice(0, sep), simModel.slice(sep + 1)) : [];
		if (eOpts.length === 0) {
			simEffort = '';
		} else if (!eOpts.includes(simEffort)) {
			simEffort = eOpts[0];
		}
	}

	$effect(() => {
		syncSelection(models);
	});

	const selectedModel = $derived(findModelRow(models, simModel, simEffort));
	const selectedBucket = $derived(
		selectedModel ? findBucketForModel(buckets, selectedModel.provider, selectedModel.model) : null
	);
	const hours5h = $derived(
		selectedModel && selectedBucket?.has_5h_window
			? simulateHoursLeft(100 - selectedBucket.estimated_5h_pct, selectedModel.pct_5h_per_hour)
			: 0
	);
	const hoursWeekly = $derived(
		selectedModel && selectedBucket?.has_weekly_window
			? simulateHoursLeft(
					100 - selectedBucket.estimated_weekly_pct,
					selectedModel.pct_weekly_per_hour
				)
			: 0
	);
	const weeklyDepleteRange = $derived.by(() => {
		const p = selectedBucket?.planner;
		if (!p?.has_5h_planner || !(p.full_deplete_5h_blocks_mid ?? 0)) return '';
		return `${formatRange(p.full_deplete_5h_blocks_low ?? p.full_deplete_5h_blocks_mid ?? 0, p.full_deplete_5h_blocks_high ?? p.full_deplete_5h_blocks_mid ?? 0, 1)}× 5h`;
	});
</script>

<Card class="p-3.5">
	<div class="flex flex-wrap items-center justify-between gap-2">
		<div class="flex flex-wrap items-baseline gap-2">
			<h2 id="simulator-heading" class="text-sm font-semibold text-foreground">
				What-If Work Simulator
			</h2>
			<span class="text-xs text-muted-foreground">
				Active coding hours left by observed model &amp; effort
			</span>
		</div>
		{#if selectedModel}
			<div class="flex flex-wrap items-center gap-2 text-xs tabular-nums text-muted-foreground">
				{#if selectedBucket}
					<Badge variant="outline">{selectedBucket.bucket_group}</Badge>
				{/if}
				<span>
					<strong class="text-foreground">{formatTokens(selectedModel.tokens_per_hour)}/h</strong>
					· {selectedModel.pct_5h_per_hour.toFixed(1)}% 5h/h
				</span>
			</div>
		{/if}
	</div>

	{#if models.length > 0}
		<div class="mt-2.5 grid gap-2.5 md:grid-cols-12 md:items-end">
			<div class="md:col-span-2">
				<Label for="sim-provider-select">Provider</Label>
				<Select
					id="sim-provider-select"
					name="sim-provider"
					bind:value={simProvider}
					onchange={() => syncSelection()}
					class="mt-1 h-8 min-h-0 w-full px-2.5 py-1 text-xs capitalize"
				>
					{#each providerOptions as p (p)}
						<option value={p}>{p}</option>
					{/each}
				</Select>
			</div>
			<div class="md:col-span-4">
				<Label for="sim-model-select">Model</Label>
				<Select
					id="sim-model-select"
					name="sim-model"
					bind:value={simModel}
					onchange={() => syncSelection()}
					class="mt-1 h-8 min-h-0 w-full px-2.5 py-1 text-xs"
				>
					{#each modelOptions as opt (opt.key)}
						<option value={opt.key}>{opt.model}</option>
					{/each}
				</Select>
			</div>
			<div class="md:col-span-2">
				<Label for="sim-effort-select">Effort</Label>
				<Select
					id="sim-effort-select"
					name="sim-effort"
					bind:value={simEffort}
					class="mt-1 h-8 min-h-0 w-full px-2.5 py-1 text-xs"
				>
					{#each effortOptions as eff (eff)}
						<option value={eff}>{eff}</option>
					{/each}
				</Select>
			</div>
			<div class="flex items-center justify-between rounded-lg border border-border bg-surface px-3 py-1.5 md:col-span-2">
				<span class="text-[11px] text-muted-foreground">5h left</span>
				<span class="text-sm font-semibold tabular-nums text-foreground">
					{selectedBucket?.has_5h_window ? formatHours(hours5h) : 'None'}
				</span>
			</div>
			<div class="flex items-center justify-between rounded-lg border border-border bg-surface px-3 py-1.5 md:col-span-2">
				<div>
					<div class="text-[11px] text-muted-foreground">Weekly left</div>
					{#if weeklyDepleteRange}
						<div class="text-[10px] tabular-nums text-muted-foreground">≈ {weeklyDepleteRange}</div>
					{/if}
				</div>
				<span class="text-sm font-semibold tabular-nums text-accent">
					{formatHours(hoursWeekly)}
				</span>
			</div>
		</div>
	{:else}
		<p class="mt-2 text-xs text-muted-foreground">
			Model names and 1-hour estimates populate automatically once usage events are ingested.
		</p>
	{/if}
</Card>
