<script lang="ts">
	import { cn } from '$lib/utils';
	import type { HTMLAttributes } from 'svelte/elements';

	interface Props extends HTMLAttributes<HTMLSpanElement> {
		variant?: 'default' | 'success' | 'warning' | 'danger' | 'info' | 'outline';
	}

	let { variant = 'default', class: className = '', children, ...rest }: Props = $props();

	const variants: Record<NonNullable<Props['variant']>, string> = {
		default: 'bg-secondary text-secondary-foreground border border-border',
		outline: 'bg-transparent text-muted-foreground border border-border',
		info: 'semantic-info border',
		success: 'semantic-success border',
		warning: 'semantic-warning border',
		danger: 'semantic-danger border'
	};
</script>

<span
	class={cn(
		'inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs font-medium whitespace-nowrap',
		variants[variant],
		className
	)}
	{...rest}
>
	{@render children?.()}
</span>
