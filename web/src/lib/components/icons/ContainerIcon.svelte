<script lang="ts">
	// Side view of a shipping container (CON10ER navigation icon).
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
	<rect x="3" y="6" width="18" height="12" rx="2" />
	<path d="M7 9v6M10.5 9v6M14 9v6M17.5 9v6" />
</svg>
