<script lang="ts">
	import type { HTMLInputAttributes } from 'svelte/elements';

	let {
		label,
		value = $bindable(''),
		hint,
		error,
		...rest
	}: {
		label: string;
		value?: string;
		hint?: string;
		error?: string;
	} & Omit<HTMLInputAttributes, 'value'> = $props();

	const id = $props.id();
</script>

<div class="flex flex-col gap-1.5">
	<label for={id} class="text-sm font-medium">{label}</label>
	<input
		{id}
		class="input"
		bind:value
		aria-invalid={error ? 'true' : undefined}
		aria-describedby={[hint ? `${id}-hint` : '', error ? `${id}-err` : ''].join(' ').trim() ||
			undefined}
		{...rest}
	/>
	{#if hint}<p id="{id}-hint" class="text-xs text-ink-faint">{hint}</p>{/if}
	{#if error}<p id="{id}-err" class="text-xs font-medium text-danger-ink">{error}</p>{/if}
</div>
