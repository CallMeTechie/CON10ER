<script lang="ts">
	// Spark of the AI assistant; `small` adds the second, smaller spark.
	let {
		class: cls = '',
		strokeWidth = 2,
		small = false
	}: { class?: string; strokeWidth?: number; small?: boolean } = $props();
</script>

<svg
	class={cls}
	viewBox="0 0 24 24"
	fill="none"
	stroke="currentColor"
	stroke-width={strokeWidth}
	stroke-linecap="round"
	stroke-linejoin="round"
	aria-hidden="true"
>
	<path d="M12 3l1.9 5.8L20 10l-6.1 1.2L12 17l-1.9-5.8L4 10l6.1-1.2z" />
	{#if small}
		<path d="M19 15l.8 2.2L22 18l-2.2.8L19 21l-.8-2.2L16 18l2.2-.8z" />
	{/if}
</svg>
