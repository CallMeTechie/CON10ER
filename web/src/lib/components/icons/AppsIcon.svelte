<script lang="ts">
	// Three tiles and a plus (CON10ER navigation icon for the app catalog, M33).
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
	<rect x="3" y="3" width="8" height="8" rx="2" /><rect
		x="13"
		y="3"
		width="8"
		height="8"
		rx="2"
	/><rect x="3" y="13" width="8" height="8" rx="2" /><path d="M17 13v8M13 17h8" />
</svg>
