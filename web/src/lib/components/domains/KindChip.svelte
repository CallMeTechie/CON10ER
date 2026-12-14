<script lang="ts">
	let { kind }: { kind: 'http' | 'tcp' | 'ui' } = $props();
	const cls = {
		ui: 'bg-brand-anthracite text-white',
		http: 'bg-select text-brand-blue',
		tcp: 'bg-[#f3eefc] text-[#5b21b6]'
	};
</script>

<span class="rounded-md px-2 py-0.5 text-xs whitespace-nowrap {cls[kind]}">
	{kind.toUpperCase()}
</span>
