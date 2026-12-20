<script lang="ts">
	import Card from '$lib/components/ui/card/Card.svelte';
	import Label from '$lib/components/ui/label/Label.svelte';
	import { formatHours, formatTokens, simulateHoursLeft } from '$lib/format';
	import {
		effortsForModel,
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
		selectedModel ? (buckets.find((b) => b.provider === selectedModel.provider) ?? null) : null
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
</script>

<Card class="min-h-[11rem] p-5">
	<div class="flex flex-wrap items-baseline justify-between gap-2">
		<div>
			<h2 id="simulator-heading" class="text-lg font-semibold text-foreground">
				What-If Provider, Model &amp; Effort Simulator
			</h2>
			<p class="mt-0.5 text-sm text-muted-foreground">
				Uses only models observed in your real usage to estimate active coding hours remaining.
			</p>
		</div>
		{#if selectedModel}
			<span class="text-xs tabular-nums text-muted-foreground">
				Burn pace: <strong class="text-foreground">{formatTokens(selectedModel.tokens_per_hour)}/h</strong>
				· {selectedModel.pct_5h_per_hour.toFixed(1)}% 5h/h
			</span>
		{/if}
	</div>

	{#if models.length > 0}
		<div class="mt-4 grid gap-3 md:grid-cols-12 md:items-end">
			<div class="md:col-span-2">
				<Label for="sim-provider-select">Provider</Label>
				<select
					id="sim-provider-select"
					bind:value={simProvider}
					onchange={() => syncSelection()}
					class="mt-1.5 min-h-9 w-full rounded-md border border-border bg-surface px-3 py-1.5 text-sm capitalize text-foreground"
				>
					{#each providerOptions as p (p)}
						<option value={p}>{p}</option>
					{/each}
				</select>
			</div>
			<div class="md:col-span-4">
				<Label for="sim-model-select">Model</Label>
				<select
					id="sim-model-select"
					bind:value={simModel}
					onchange={() => syncSelection()}
					class="mt-1.5 min-h-9 w-full rounded-md border border-border bg-surface px-3 py-1.5 text-sm text-foreground"
				>
					{#each modelOptions as opt (opt.key)}
						<option value={opt.key}>{opt.model}</option>
					{/each}
				</select>
			</div>
			<div class="md:col-span-2">
				<Label for="sim-effort-select">Effort</Label>
				<select
					id="sim-effort-select"
					bind:value={simEffort}
					class="mt-1.5 min-h-9 w-full rounded-md border border-border bg-surface px-3 py-1.5 text-sm text-foreground"
				>
					{#each effortOptions as eff (eff)}
						<option value={eff}>{eff}</option>
					{/each}
				</select>
			</div>
			<div class="rounded-lg border border-border bg-surface p-3 md:col-span-2">
				<div class="text-[11px] text-muted-foreground">Left in 5h</div>
				<div class="mt-0.5 text-lg font-semibold tabular-nums text-foreground">
					{selectedBucket?.has_5h_window ? formatHours(hours5h) : 'No 5h cap'}
				</div>
			</div>
			<div class="rounded-lg border border-border bg-surface p-3 md:col-span-2">
				<div class="text-[11px] text-muted-foreground">Left in weekly</div>
				<div class="mt-0.5 text-lg font-semibold tabular-nums text-accent">
					{formatHours(hoursWeekly)}
				</div>
			</div>
		</div>
	{:else}
		<p class="mt-3 text-sm text-muted-foreground">
			Model names and 1-hour estimates populate automatically once usage events are ingested.
		</p>
	{/if}
</Card>
