<script lang="ts">
	import { cn } from '$lib/utils';
	import type { HTMLButtonAttributes } from 'svelte/elements';

	interface Props extends HTMLButtonAttributes {
		variant?: 'default' | 'secondary' | 'outline' | 'destructive' | 'ghost';
		size?: 'sm' | 'md' | 'icon';
	}

	let {
		variant = 'default',
		size = 'md',
		class: className = '',
		type = 'button',
		children,
		...rest
	}: Props = $props();

	const variants: Record<NonNullable<Props['variant']>, string> = {
		default: 'bg-primary text-primary-foreground hover:bg-[#7dd3fc]',
		secondary: 'bg-secondary text-secondary-foreground border border-border hover:bg-[#2c2c36]',
		outline: 'bg-transparent text-foreground border border-border hover:bg-muted',
		destructive: 'bg-[#3b0d0c] text-[#fca5a5] border border-[#7f1d1d] hover:bg-[#4c1211]',
		ghost: 'bg-transparent text-muted-foreground hover:text-foreground hover:bg-muted'
	};

	const sizes: Record<NonNullable<Props['size']>, string> = {
		sm: 'min-h-8 px-3 text-xs',
		md: 'min-h-9 px-4 text-sm',
		icon: 'min-h-9 min-w-9 p-2'
	};
</script>

<button
	{type}
	class={cn(
		'inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-md font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50',
		variants[variant],
		sizes[size],
		className
	)}
	{...rest}
>
	{@render children?.()}
</button>
