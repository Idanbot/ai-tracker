<script lang="ts">
	import { Pencil, Plus, Save, Trash2, X } from '@lucide/svelte';
	import Badge from '$lib/components/ui/badge/Badge.svelte';
	import Button from '$lib/components/ui/button/Button.svelte';
	import Input from '$lib/components/ui/input/Input.svelte';
	import Label from '$lib/components/ui/label/Label.svelte';
	import Select from '$lib/components/ui/select/Select.svelte';
	import Switch from '$lib/components/ui/switch/Switch.svelte';
	import { formatUSD } from '$lib/format';
	import type { BillingSummary, SubscriptionPlan } from '$lib/types';

	interface Props {
		dialog: HTMLDialogElement | null;
		plans: SubscriptionPlan[];
		summary?: BillingSummary;
		onCreate: (plan: Omit<SubscriptionPlan, 'id' | 'updated_at'>) => Promise<void>;
		onUpdate: (plan: SubscriptionPlan) => Promise<void>;
		onTogglePresent: (plan: SubscriptionPlan) => Promise<void>;
		onDelete: (id: number) => Promise<void>;
	}

	let {
		dialog = $bindable(null),
		plans,
		summary,
		onCreate,
		onUpdate,
		onTogglePresent,
		onDelete
	}: Props = $props();

	const currentYM = new Date().toISOString().slice(0, 7);
	let editingId = $state<number | null>(null);
	let provider = $state<string>('codex');
	let planName = $state<string>('Plus');
	let monthlyPrice = $state<string>('20.00');
	let startMonth = $state<string>(currentYM);
	let endMonth = $state<string>('');
	let isPresent = $state<boolean>(true);
	let note = $state<string>('');
	let submitting = $state<boolean>(false);

	function resetForm() {
		editingId = null;
		provider = 'codex';
		planName = 'Plus';
		monthlyPrice = '20.00';
		startMonth = currentYM;
		endMonth = '';
		isPresent = true;
		note = '';
	}

	function startEdit(pl: SubscriptionPlan) {
		editingId = pl.id;
		provider = pl.provider;
		planName = pl.plan_name;
		monthlyPrice = pl.monthly_price_usd.toFixed(2);
		startMonth = pl.start_month;
		endMonth = pl.end_month;
		isPresent = pl.is_present;
		note = pl.note;
	}

	function closeDialog() {
		resetForm();
		dialog?.close();
	}

	async function handleDelete(id: number) {
		if (editingId === id) resetForm();
		await onDelete(id);
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		submitting = true;
		try {
			const payload = {
				provider,
				plan_name: planName.trim() || provider,
				monthly_price_usd: Math.max(0, Number(monthlyPrice) || 0),
				start_month: startMonth.trim(),
				end_month: isPresent ? '' : endMonth.trim(),
				is_present: isPresent,
				note: note.trim()
			};
			if (editingId !== null) {
				await onUpdate({ id: editingId, ...payload });
				resetForm();
			} else {
				await onCreate(payload);
				note = '';
			}
		} finally {
			submitting = false;
		}
	}
</script>

<dialog
	bind:this={dialog}
	onclose={() => resetForm()}
	aria-labelledby="billing-dialog-title"
	class="m-auto w-full max-w-3xl rounded-2xl border border-border bg-card p-6 text-card-foreground shadow-2xl"
>
	<div class="space-y-5">
		<div class="flex items-start justify-between gap-3">
			<div>
				<h2 id="billing-dialog-title" class="text-lg font-semibold text-foreground">
					Subscription History &amp; Total Spent
				</h2>
				<p class="mt-0.5 text-xs text-muted-foreground">
					Log past and active monthly plans in <code>$0.01</code> increments. Plans marked <strong>Present</strong>
					keep counting into Total Spent and annual run-rate forecasts automatically.
				</p>
			</div>
			<Button variant="outline" size="sm" onclick={closeDialog}>Close</Button>
		</div>

		{#if summary}
			<div class="grid gap-3 text-xs tabular-nums sm:grid-cols-3">
				<div class="rounded-xl border border-border bg-surface p-3">
					<div class="text-muted-foreground">Total Spent</div>
					<div class="mt-0.5 text-lg font-semibold text-accent">
						{formatUSD(summary.total_spent_usd)}
					</div>
				</div>
				<div class="rounded-xl border border-border bg-surface p-3">
					<div class="text-muted-foreground">Current Monthly Run-Rate</div>
					<div class="mt-0.5 text-lg font-semibold text-foreground">
						{formatUSD(summary.current_monthly_usd)}/mo
					</div>
				</div>
				<div class="rounded-xl border border-border bg-surface p-3">
					<div class="text-muted-foreground">Projected Annual</div>
					<div class="mt-0.5 text-lg font-semibold text-success-fg">
						{formatUSD(summary.projected_annual_usd)}/yr
					</div>
				</div>
			</div>
		{/if}

		<form class="space-y-3 rounded-xl border border-border bg-surface p-4" onsubmit={submit}>
			<div class="flex items-center justify-between gap-2">
				<div class="text-xs font-semibold text-foreground">
					{editingId !== null ? 'Edit subscription period' : 'Add subscription period'}
				</div>
				{#if editingId !== null}
					<button
						type="button"
						onclick={resetForm}
						class="inline-flex cursor-pointer items-center gap-1 text-[11px] font-medium text-muted-foreground hover:text-foreground"
					>
						<X class="h-3 w-3" aria-hidden="true" />
						Cancel edit
					</button>
				{/if}
			</div>
			<div class="grid gap-3 sm:grid-cols-3">
				<div>
					<Label for="bp-provider">Provider</Label>
					<Select
						id="bp-provider"
						name="bp-provider"
						bind:value={provider}
						class="mt-1 w-full bg-card text-xs"
					>
						<option value="codex">codex</option>
						<option value="antigravity">antigravity</option>
						<option value="opencode">opencode</option>
						<option value="claude">claude</option>
					</Select>
				</div>
				<div>
					<Label for="bp-plan">Plan name</Label>
					<Input id="bp-plan" bind:value={planName} placeholder="Plus / Pro / Go" class="mt-1" />
				</div>
				<div>
					<Label for="bp-price">Monthly ($)</Label>
					<Input
						id="bp-price"
						type="number"
						step="0.01"
						min="0"
						bind:value={monthlyPrice}
						class="mt-1"
					/>
				</div>
				<div>
					<Label for="bp-start">Start month (YYYY-MM)</Label>
					<Input id="bp-start" type="month" bind:value={startMonth} required class="mt-1" />
				</div>
				<div>
					<Label for="bp-end">End month (YYYY-MM)</Label>
					<Input
						id="bp-end"
						type="month"
						bind:value={endMonth}
						disabled={isPresent}
						class="mt-1"
					/>
				</div>
				<div class="flex items-end gap-2.5 pb-1.5">
					<Switch
						id="bp-present"
						bind:checked={isPresent}
						label="Mark subscription as currently active"
					/>
					<Label for="bp-present">Present (forecast active)</Label>
				</div>
			</div>
			<div class="flex flex-wrap items-end gap-3">
				<div class="min-w-48 flex-1">
					<Label for="bp-note">Note (optional)</Label>
					<Input id="bp-note" bind:value={note} placeholder="e.g. upgraded tier" class="mt-1" />
				</div>
				{#if editingId !== null}
					<Button variant="outline" size="sm" onclick={resetForm}>Cancel</Button>
				{/if}
				<Button type="submit" size="sm" disabled={submitting}>
					{#if editingId !== null}
						<Save class="h-3.5 w-3.5" aria-hidden="true" />
						{submitting ? 'Saving...' : 'Save Changes'}
					{:else}
						<Plus class="h-3.5 w-3.5" aria-hidden="true" />
						{submitting ? 'Adding...' : 'Add Plan Period'}
					{/if}
				</Button>
			</div>
		</form>

		<div class="max-h-64 overflow-y-auto rounded-xl border border-border">
			<table class="w-full text-left text-xs">
				<thead class="border-b border-border bg-surface text-muted-foreground">
					<tr>
						<th scope="col" class="px-3 py-2 font-medium">Provider / Plan</th>
						<th scope="col" class="px-3 py-2 font-medium">Period</th>
						<th scope="col" class="px-3 py-2 text-right font-medium">$/mo</th>
						<th scope="col" class="px-3 py-2 font-medium">Status</th>
						<th scope="col" class="px-3 py-2 text-right font-medium">Action</th>
					</tr>
				</thead>
				<tbody class="divide-y divide-border">
					{#each plans as pl (pl.id)}
						<tr class={`hover-row transition-colors ${editingId === pl.id ? 'bg-info-bg/40' : ''}`}>
							<td class="px-3 py-2 font-medium text-foreground">
								<span class="capitalize">{pl.provider}</span> · {pl.plan_name}
								{#if pl.note}
									<div class="text-[11px] font-normal text-muted-foreground">{pl.note}</div>
								{/if}
							</td>
							<td class="px-3 py-2 tabular-nums text-muted-foreground">
								{pl.start_month} → {pl.is_present ? 'Present' : pl.end_month || 'Present'}
							</td>
							<td class="px-3 py-2 text-right tabular-nums text-foreground">
								{formatUSD(pl.monthly_price_usd)}
							</td>
							<td class="px-3 py-2">
								<button
									type="button"
									class="cursor-pointer"
									onclick={() => void onTogglePresent(pl)}
									title="Click to toggle Present status"
								>
									<Badge variant={pl.is_present ? 'success' : 'outline'}>
										{pl.is_present ? 'Present' : 'Ended'}
									</Badge>
								</button>
							</td>
							<td class="px-3 py-2 text-right whitespace-nowrap">
								<Button
									variant="ghost"
									size="icon"
									aria-label={`Edit ${pl.provider} ${pl.plan_name} plan`}
									title="Edit period"
									onclick={() => startEdit(pl)}
								>
									<Pencil class="h-3.5 w-3.5 text-accent" aria-hidden="true" />
								</Button>
								<Button
									variant="ghost"
									size="icon"
									aria-label={`Delete ${pl.provider} ${pl.plan_name} plan`}
									title="Delete period"
									onclick={() => void handleDelete(pl.id)}
								>
									<Trash2 class="h-3.5 w-3.5 text-danger-fg" aria-hidden="true" />
								</Button>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="5" class="px-3 py-6 text-center text-muted-foreground">
								No manual subscription periods saved yet — using each enabled provider's default 1-month plan price.
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</div>
</dialog>
