<script lang="ts">
	import {
		ChevronLeft,
		ChevronRight,
		CreditCard,
		Pencil,
		Plus,
		Save,
		Trash2,
		X
	} from '@lucide/svelte';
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

	const PAGE_SIZE = 6;
	const currentYM = new Date().toISOString().slice(0, 7);
	let page = $state<number>(1);
	let editingId = $state<number | null>(null);
	let provider = $state<string>('codex');
	let planName = $state<string>('Plus');
	let monthlyPrice = $state<string>('20.00');
	let startMonth = $state<string>(currentYM);
	let endMonth = $state<string>('');
	let isPresent = $state<boolean>(true);
	let note = $state<string>('');
	let submitting = $state<boolean>(false);

	const totalPages = $derived(Math.max(1, Math.ceil(plans.length / PAGE_SIZE)));
	const pagedPlans = $derived(plans.slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE));

	$effect(() => {
		if (page > totalPages) page = totalPages;
	});

	function handleBackdropClick(e: MouseEvent) {
		if (e.target === dialog) closeDialog();
	}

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
	onclick={handleBackdropClick}
	onclose={() => resetForm()}
	aria-labelledby="billing-dialog-title"
	class="app-dialog m-auto w-[min(95vw,64rem)] rounded-2xl border border-border bg-card text-card-foreground shadow-2xl"
>
	<!-- Pinned compact header with inline KPI summary -->
	<div class="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-2.5">
		<div class="flex flex-wrap items-center gap-2.5">
			<h2 id="billing-dialog-title" class="flex items-center gap-1.5 text-sm font-semibold text-foreground sm:text-base">
				<CreditCard class="h-4 w-4 text-accent" aria-hidden="true" />
				Subscription History
			</h2>
			{#if summary}
				<div class="flex flex-wrap items-center gap-1.5 text-[11px] tabular-nums">
					<span class="rounded-full border border-border bg-surface px-2.5 py-0.5 text-muted-foreground">
						Total: <strong class="text-accent">{formatUSD(summary.total_spent_usd)}</strong>
					</span>
					<span class="rounded-full border border-border bg-surface px-2.5 py-0.5 text-muted-foreground">
						Now: <strong class="text-foreground">{formatUSD(summary.current_monthly_usd)}/mo</strong>
					</span>
					<span class="rounded-full border border-border bg-surface px-2.5 py-0.5 text-muted-foreground">
						Annual: <strong class="text-success-fg">{formatUSD(summary.projected_annual_usd)}/yr</strong>
					</span>
				</div>
			{/if}
		</div>
		<Button variant="ghost" size="icon" aria-label="Close subscription history modal" onclick={closeDialog}>
			<X class="h-4 w-4" aria-hidden="true" />
		</Button>
	</div>

	<!-- Zero-scroll side-by-side body: paginated table left, compact form right -->
	<div class="grid gap-3 overflow-hidden p-4 lg:grid-cols-12">
		<div class="flex flex-col justify-between overflow-hidden rounded-xl border border-border bg-card lg:col-span-7">
			<table class="w-full text-left text-xs">
				<thead class="border-b border-border bg-surface text-[11px] text-muted-foreground">
					<tr>
						<th scope="col" class="px-3 py-2 font-medium">Provider / Plan</th>
						<th scope="col" class="px-2.5 py-2 font-medium">Period</th>
						<th scope="col" class="px-2.5 py-2 text-right font-medium">$/mo</th>
						<th scope="col" class="px-2.5 py-2 font-medium">Status</th>
						<th scope="col" class="px-2.5 py-2 text-right font-medium">Action</th>
					</tr>
				</thead>
				<tbody class="divide-y divide-border">
					{#each pagedPlans as pl (pl.id)}
						<tr class={`hover-row transition-colors ${editingId === pl.id ? 'bg-info-bg/40' : ''}`}>
							<td class="px-3 py-1.5 font-medium text-foreground">
								<span class="capitalize">{pl.provider}</span> · {pl.plan_name}
								{#if pl.note}
									<div class="truncate text-[10px] font-normal text-muted-foreground">{pl.note}</div>
								{/if}
							</td>
							<td class="px-2.5 py-1.5 tabular-nums text-muted-foreground whitespace-nowrap">
								{pl.start_month} → {pl.is_present ? 'Now' : pl.end_month || 'Now'}
							</td>
							<td class="px-2.5 py-1.5 text-right tabular-nums text-foreground">
								{formatUSD(pl.monthly_price_usd)}
							</td>
							<td class="px-2.5 py-1.5">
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
							<td class="px-2.5 py-1.5 text-right whitespace-nowrap">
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
								No manual subscription periods saved yet — using configured monthly plan prices.
							</td>
						</tr>
					{/each}
				</tbody>
			</table>

			{#if totalPages > 1}
				<div class="flex items-center justify-between border-t border-border bg-surface/60 px-3 py-1.5 text-[11px] tabular-nums text-muted-foreground">
					<span>{(page - 1) * PAGE_SIZE + 1}–{Math.min(page * PAGE_SIZE, plans.length)} of {plans.length}</span>
					<div class="flex items-center gap-1">
						<Button variant="outline" size="sm" disabled={page <= 1} onclick={() => (page -= 1)}>
							<ChevronLeft class="h-3.5 w-3.5" aria-hidden="true" />
						</Button>
						<span class="px-1 text-foreground">{page} / {totalPages}</span>
						<Button variant="outline" size="sm" disabled={page >= totalPages} onclick={() => (page += 1)}>
							<ChevronRight class="h-3.5 w-3.5" aria-hidden="true" />
						</Button>
					</div>
				</div>
			{/if}
		</div>

		<form class="space-y-2.5 self-start rounded-xl border border-border bg-surface p-3.5 lg:col-span-5" onsubmit={submit}>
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
						Cancel
					</button>
				{/if}
			</div>

			<div class="grid gap-2 sm:grid-cols-2">
				<div>
					<Label for="bp-provider">Provider</Label>
					<Select
						id="bp-provider"
						name="bp-provider"
						bind:value={provider}
						class="mt-1 h-8 min-h-0 w-full bg-card px-2 py-1 text-xs"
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
				<div class="flex items-end gap-2 pb-1">
					<Switch
						id="bp-present"
						bind:checked={isPresent}
						label="Mark subscription as currently active"
					/>
					<Label for="bp-present">Active</Label>
				</div>
				<div>
					<Label for="bp-start">Start month</Label>
					<Input id="bp-start" type="month" bind:value={startMonth} required class="mt-1" />
				</div>
				<div>
					<Label for="bp-end">End month</Label>
					<Input
						id="bp-end"
						type="month"
						bind:value={endMonth}
						disabled={isPresent}
						class="mt-1"
					/>
				</div>
				<div class="sm:col-span-2">
					<Label for="bp-note">Note (optional)</Label>
					<Input id="bp-note" bind:value={note} placeholder="e.g. upgraded tier" class="mt-1" />
				</div>
			</div>

			<div class="flex justify-end gap-2 pt-0.5">
				{#if editingId !== null}
					<Button variant="outline" size="sm" onclick={resetForm}>Cancel</Button>
				{/if}
				<Button type="submit" size="sm" disabled={submitting}>
					{#if editingId !== null}
						<Save class="h-3.5 w-3.5" aria-hidden="true" />
						{submitting ? 'Saving…' : 'Save'}
					{:else}
						<Plus class="h-3.5 w-3.5" aria-hidden="true" />
						{submitting ? 'Adding…' : 'Add Period'}
					{/if}
				</Button>
			</div>
		</form>
	</div>
</dialog>
