<script lang="ts">
	import { cn } from '$lib/utils';
	import type { HTMLSelectAttributes } from 'svelte/elements';

	interface Props extends HTMLSelectAttributes {
		value?: string | number;
	}

	let { value = $bindable(''), class: className = '', children, ...rest }: Props = $props();
</script>

<select bind:value class={cn('modern-select', className)} {...rest}>
	{@render children?.()}
</select>
