<script lang="ts">
	import type { Component, Snippet } from 'svelte';

	// Card of Hilfe & Support: icon tile, title, a line of text, then the content.
	let {
		icon,
		title,
		text,
		id,
		children
	}: {
		icon: Component<{ class?: string; strokeWidth?: number }>;
		title: string;
		text?: string;
		id: string;
		children?: Snippet;
	} = $props();
	const Icon = $derived(icon);
</script>

<section class="card flex flex-col gap-3 p-5" aria-labelledby={id}>
	<div class="flex items-center gap-2.5">
		<span
			class="grid size-[34px] shrink-0 place-items-center rounded-lg bg-select"
			aria-hidden="true"
		>
			<Icon class="size-[18px] text-brand-blue" strokeWidth={2} />
		</span>
		<h2 {id} class="font-display text-base font-bold">{title}</h2>
	</div>
	{#if text}<p class="text-[13px] leading-relaxed text-ink-muted">{text}</p>{/if}
	{#if children}{@render children()}{/if}
</section>
