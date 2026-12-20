<script lang="ts">
	import { cn } from '$lib/utils';

	interface Props {
		id?: string;
		checked: boolean;
		label: string;
		class?: string;
	}

	let { id, checked = $bindable(false), label, class: className = '' }: Props = $props();
</script>

<button
	{id}
	type="button"
	role="switch"
	aria-checked={checked}
	aria-label={label}
	onclick={() => (checked = !checked)}
	class={cn(
		'relative inline-flex h-6 w-11 shrink-0 cursor-pointer items-center rounded-full border border-border transition-colors',
		checked ? 'bg-primary' : 'bg-muted',
		className
	)}
>
	<span
		aria-hidden="true"
		class={cn(
			'inline-block h-4 w-4 rounded-full transition-transform',
			checked ? 'translate-x-5.5 bg-primary-foreground' : 'translate-x-1 bg-foreground'
		)}
	></span>
</button>
