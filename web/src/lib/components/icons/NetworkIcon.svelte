<script lang="ts">
	// One node branching to two (CON10ER navigation icon for networks).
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
	<circle cx="12" cy="5" r="2" />
	<circle cx="5" cy="19" r="2" />
	<circle cx="19" cy="19" r="2" />
	<path d="M12 7v4M12 11l-6 6M12 11l6 6" />
</svg>
