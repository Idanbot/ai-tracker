<script lang="ts">
	import { cn } from '$lib/utils';
	import { clampPercent } from '$lib/format';

	interface Props {
		value: number;
		official?: number;
		label: string;
		active?: boolean;
		limitHit?: boolean;
		class?: string;
	}

	let { value, official, label, active = false, limitHit = false, class: className = '' }: Props = $props();

	const est = $derived(clampPercent(value));
	const off = $derived(official !== undefined ? clampPercent(official) : est);
	const isHit = $derived(limitHit || est >= 99.5);
	const fillStyle = $derived(
		isHit || est >= 90
			? 'var(--destructive)'
			: est >= 75
				? 'var(--chart-reasoning)'
				: 'var(--primary)'
	);
</script>

<div
	role="progressbar"
	aria-label={label}
	aria-valuemin={0}
	aria-valuemax={100}
	aria-valuenow={Math.round(est)}
	class={cn('relative h-2.5 w-full overflow-hidden rounded-full', className)}
	style="background-color: var(--track-bg);"
>
	<div
		class={cn(
			'relative h-full rounded-full transition-[width] duration-300',
			isHit ? 'progress-limit-hit' : active ? 'progress-active-sheen' : ''
		)}
		style={`width: ${est}%; background-color: ${fillStyle};`}
	></div>
	{#if official !== undefined && off > 0 && Math.abs(est - off) >= 1}
		<div
			class="absolute top-0 h-full w-0.5 bg-foreground"
			style={`left: ${off}%;`}
			aria-hidden="true"
		></div>
	{/if}
</div>
