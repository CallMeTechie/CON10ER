<script lang="ts">
	// Two stacked layers (CON10ER navigation icon for Kubernetes workloads).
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
	<path d="M12 3l9 5-9 5-9-5z" /><path d="M3 13l9 5 9-5" />
</svg>
