<script lang="ts">
	import { ChevronDown, ChevronUp } from '@lucide/svelte';
	import { stepDecimalValue } from '$lib/format';
	import { cn } from '$lib/utils';
	import type { HTMLInputAttributes } from 'svelte/elements';

	interface Props extends HTMLInputAttributes {
		value?: string | number;
	}

	let {
		value = $bindable(''),
		type,
		step,
		min,
		max,
		disabled,
		class: className = '',
		...rest
	}: Props = $props();

	const decimalsForStep = $derived.by(() => {
		if (step === undefined || step === null || step === '' || step === 'any') return 0;
		const s = String(step);
		if (s.includes('e-')) return Number(s.split('e-')[1]) || 0;
		return s.split('.')[1]?.length ?? 0;
	});

	function bump(delta: 1 | -1) {
		if (disabled) return;
		const next = stepDecimalValue(value, delta, step, min, max);
		if (typeof value === 'string') {
			value = decimalsForStep > 0 ? next.toFixed(decimalsForStep) : String(next);
		} else {
			value = next;
		}
	}
</script>

{#if type === 'number'}
	<div class={cn('stepper-wrap min-h-9 w-full', disabled ? 'opacity-50' : '', className)}>
		<input
			type="number"
			{step}
			{min}
			{max}
			{disabled}
			bind:value
			class="no-native-spin min-h-9 min-w-0 flex-1 bg-transparent px-3 py-1.5 text-sm tabular-nums text-foreground placeholder:text-muted-foreground focus:outline-none disabled:cursor-not-allowed"
			{...rest}
		/>
		<div class="stepper-rail">
			<button
				type="button"
				tabindex="-1"
				{disabled}
				aria-label="Increment value"
				class="stepper-btn"
				onclick={() => bump(1)}
			>
				<ChevronUp class="h-3 w-3" aria-hidden="true" />
			</button>
			<button
				type="button"
				tabindex="-1"
				{disabled}
				aria-label="Decrement value"
				class="stepper-btn"
				onclick={() => bump(-1)}
			>
				<ChevronDown class="h-3 w-3" aria-hidden="true" />
			</button>
		</div>
	</div>
{:else}
	<input
		{type}
		{step}
		{min}
		{max}
		{disabled}
		bind:value
		class={cn(
			'min-h-9 w-full rounded-[0.625rem] border border-border bg-surface px-3 py-1.5 text-sm text-foreground transition-[border-color,box-shadow,background-color] duration-150 placeholder:text-muted-foreground hover:border-border-strong focus-visible:border-ring focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring disabled:opacity-50',
			className
		)}
		{...rest}
	/>
{/if}
