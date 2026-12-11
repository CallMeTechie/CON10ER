<script lang="ts">
	// A document (CON10ER navigation icon for ConfigMaps and Secrets).
	let { class: cls = '', strokeWidth = 2 }: { class?: string; strokeWidth?: number } = $props();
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
	<path d="M6 3h9l4 4v14H6z" /><path d="M9 12h7M9 16h4" />
</svg>
