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
		default: 'bg-primary text-primary-foreground shadow-sm hover:opacity-92',
		secondary: 'bg-secondary text-secondary-foreground border border-border hover:bg-muted',
		outline: 'bg-card text-foreground border border-border hover:bg-muted hover:border-ring/40',
		destructive: 'semantic-danger border hover:opacity-90',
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
		'inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-lg font-medium transition-[background-color,border-color,color,transform,opacity] duration-150 ease-out active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-50',
		variants[variant],
		sizes[size],
		className
	)}
	{...rest}
>
	{@render children?.()}
</button>
