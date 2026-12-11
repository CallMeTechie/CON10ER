<script lang="ts">
	// Three nodes joined in a triangle (CON10ER navigation icon for Swarm and Kubernetes nodes).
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
	<circle cx="12" cy="5" r="2.5" />
	<circle cx="5" cy="18" r="2.5" />
	<circle cx="19" cy="18" r="2.5" />
	<path d="M10.5 7l-4 8.6M13.5 7l4 8.6M7.5 18h9" />
</svg>
