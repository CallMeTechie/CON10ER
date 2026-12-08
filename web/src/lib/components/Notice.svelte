<script lang="ts">
	import { CircleAlert, CircleCheck, Info, TriangleAlert } from '@lucide/svelte';
	import type { Snippet } from 'svelte';

	let {
		kind = 'info',
		title,
		children
	}: {
		kind?: 'info' | 'success' | 'warning' | 'error';
		title?: string;
		children?: Snippet;
	} = $props();

	const styles = {
		info: 'border-select-line bg-select',
		success: 'border-dot-ok/50 bg-chip-ok',
		warning: 'border-status-warning/50 bg-chip-warn',
		error: 'border-status-danger/50 bg-chip-error'
	};
	const iconColor = {
		info: 'text-brand-blue',
		success: 'text-success-ink',
		warning: 'text-warning-ink',
		error: 'text-danger-ink'
	};
	const Icon = $derived(
		{ info: Info, success: CircleCheck, warning: TriangleAlert, error: CircleAlert }[kind]
	);
</script>

<div
	class="flex gap-3 rounded-lg border px-4 py-3 text-sm text-ink {styles[kind]}"
	role={kind === 'error' ? 'alert' : 'status'}
>
	<Icon class="mt-0.5 size-4 shrink-0 {iconColor[kind]}" aria-hidden="true" />
	<div class="min-w-0">
		{#if title}<p class="font-semibold">{title}</p>{/if}
		{#if children}<div class={title ? 'mt-0.5' : ''}>{@render children()}</div>{/if}
	</div>
</div>
