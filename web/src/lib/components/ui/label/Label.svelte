<script lang="ts">
	import { cn } from '$lib/utils';
	import type { HTMLLabelAttributes } from 'svelte/elements';

	let { class: className = '', children, ...rest }: HTMLLabelAttributes = $props();
</script>

<label class={cn('block text-xs font-medium text-muted-foreground', className)} {...rest}>
	{@render children?.()}
</label>
