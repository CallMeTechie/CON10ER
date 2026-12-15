<script lang="ts">
	/** Small dark chip with the GateControl mark: "optional" or "GateControl". */
	let { label }: { label: string } = $props();
</script>

<span
	class="inline-flex items-center gap-[5px] rounded bg-brand-anthracite px-[7px] py-0.5 text-[11px] font-bold whitespace-nowrap text-white"
>
	<svg
		width="11"
		height="11"
		viewBox="0 0 24 24"
		fill="none"
		stroke="#22C1F1"
		stroke-width="2.6"
		stroke-linecap="round"
		aria-hidden="true"
	>
		<path d="M4 21V9l8-6 8 6v12" /><path d="M9 21v-7h6v7" />
	</svg>{label}
</span>
