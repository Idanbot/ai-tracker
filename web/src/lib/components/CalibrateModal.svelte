<script lang="ts">
	import { SlidersHorizontal, X } from '@lucide/svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Input from '$lib/components/ui/input/Input.svelte';
	import Label from '$lib/components/ui/label/Label.svelte';

	interface Props {
		dialog: HTMLDialogElement | null;
		provider: string;
		bucket: string;
		val5h: string;
		valWeekly: string;
		valMonthly: string;
		submitting: boolean;
		onSubmit: (e: SubmitEvent) => void;
	}

	let {
		dialog = $bindable(null),
		provider,
		bucket,
		val5h = $bindable(''),
		valWeekly = $bindable(''),
		valMonthly = $bindable(''),
		submitting,
		onSubmit
	}: Props = $props();

	function handleBackdropClick(e: MouseEvent) {
		if (e.target === dialog) dialog?.close();
	}
</script>

<dialog
	bind:this={dialog}
	onclick={handleBackdropClick}
	aria-labelledby="cal-dialog-title"
	class="app-dialog m-auto w-[min(94vw,28rem)] rounded-2xl border border-border bg-card text-card-foreground shadow-2xl"
>
	<form onsubmit={onSubmit} class="flex min-h-0 flex-1 flex-col">
		<div class="flex items-start justify-between gap-3 border-b border-border px-5 py-3.5">
			<div>
				<h2 id="cal-dialog-title" class="flex items-center gap-2 text-base font-semibold text-foreground">
					<SlidersHorizontal class="h-4 w-4 text-accent" aria-hidden="true" />
					Calibrate {provider}
					<span class="text-xs font-normal text-muted-foreground">({bucket})</span>
				</h2>
				<p class="mt-0.5 text-[11px] text-muted-foreground">
					Match percentages shown in your provider console (zero scraper footprint).
				</p>
			</div>
			<Button variant="ghost" size="icon" aria-label="Close calibration modal" onclick={() => dialog?.close()}>
				<X class="h-4 w-4" aria-hidden="true" />
			</Button>
		</div>

		<div class="grid gap-3 px-5 py-4 sm:grid-cols-2">
			<div>
				<Label for="cal-5h">5-Hour Used (%)</Label>
				<Input id="cal-5h" type="number" min="0" max="100" step="0.1" bind:value={val5h} class="mt-1" />
			</div>
			<div>
				<Label for="cal-weekly">Weekly Used (%)</Label>
				<Input id="cal-weekly" type="number" min="0" max="100" step="0.1" bind:value={valWeekly} class="mt-1" />
			</div>
			{#if provider === 'opencode'}
				<div class="sm:col-span-2">
					<Label for="cal-monthly">Monthly Used (%)</Label>
					<Input id="cal-monthly" type="number" min="0" max="100" step="0.1" bind:value={valMonthly} class="mt-1" />
				</div>
			{/if}
		</div>

		<div class="flex justify-end gap-2 border-t border-border bg-surface/60 px-5 py-3">
			<Button variant="outline" size="sm" onclick={() => dialog?.close()}>Cancel</Button>
			<Button type="submit" size="sm" disabled={submitting}>
				{submitting ? 'Saving…' : 'Apply Calibration'}
			</Button>
		</div>
	</form>
</dialog>
