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
		info: 'bg-[#082f49] text-[#bae6fd] border border-[#0369a1]',
		success: 'bg-[#052e16] text-[#86efac] border border-[#15803d]',
		warning: 'bg-[#291a03] text-[#fde68a] border border-[#a16207]',
		danger: 'bg-[#3b0d0c] text-[#fca5a5] border border-[#b91c1c]'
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
