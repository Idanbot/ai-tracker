<script lang="ts">
	import { cn } from '$lib/utils';
	import type { HTMLAttributes } from 'svelte/elements';

	let { class: className = '', children, ...rest }: HTMLAttributes<HTMLDivElement> = $props();
</script>

<div class={cn('modern-card rounded-2xl border border-border bg-card text-card-foreground', className)} {...rest}>
	{@render children?.()}
</div>
