<script lang="ts">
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
</script>

<dialog
	bind:this={dialog}
	aria-labelledby="cal-dialog-title"
	class="m-auto w-full max-w-md rounded-xl border border-border bg-card p-6 text-card-foreground shadow-2xl"
>
	<form onsubmit={onSubmit} class="space-y-4">
		<div>
			<h2 id="cal-dialog-title" class="text-lg font-semibold text-foreground">
				Calibrate {provider} ({bucket})
			</h2>
			<p class="mt-1 text-xs text-muted-foreground">
				Enter the used percentages shown in your provider console. Leaves zero scraper footprint.
			</p>
		</div>
		<div class="grid gap-3 sm:grid-cols-2">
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
		<div class="flex justify-end gap-2 pt-2">
			<Button variant="outline" onclick={() => dialog?.close()}>Cancel</Button>
			<Button type="submit" disabled={submitting}>
				{submitting ? 'Saving...' : 'Apply Calibration'}
			</Button>
		</div>
	</form>
</dialog>
