<script lang="ts">
	import { cn } from '$lib/utils';
	import { clampPercent } from '$lib/format';

	interface Props {
		value: number;
		official?: number;
		label: string;
		class?: string;
	}

	let { value, official, label, class: className = '' }: Props = $props();

	const est = $derived(clampPercent(value));
	const off = $derived(official !== undefined ? clampPercent(official) : est);
	const fillClass = $derived(
		est >= 90 ? 'bg-[#f87171]' : est >= 75 ? 'bg-[#fbbf24]' : 'bg-[#38bdf8]'
	);
</script>

<div
	role="progressbar"
	aria-label={label}
	aria-valuemin={0}
	aria-valuemax={100}
	aria-valuenow={Math.round(est)}
	class={cn('relative h-2.5 w-full overflow-hidden rounded-full bg-[#24242c]', className)}
>
	<div
		class={cn('h-full rounded-full transition-[width] duration-300', fillClass)}
		style={`width: ${est}%`}
	></div>
	{#if official !== undefined && off > 0 && Math.abs(est - off) >= 1}
		<div
			class="absolute top-0 h-full w-0.5 bg-[#fafafa]"
			style={`left: ${off}%`}
			aria-hidden="true"
		></div>
	{/if}
</div>
