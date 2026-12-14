<script lang="ts">
	import { richParts } from '#lib/dns.ts';

	/** A message whose placeholders are shown bold or monospaced. */
	let {
		render,
		values,
		mono = []
	}: {
		render: (marks: Record<string, string>) => string;
		values: Record<string, string>;
		mono?: string[];
	} = $props();

	const parts = $derived(richParts(render, Object.keys(values)));
</script>

{#each parts as p, i (i)}{#if p.key}{#if mono.includes(p.key)}<code class="font-mono text-[0.95em]">
				{values[p.key]}
			</code>{:else}<b class="font-semibold">{values[p.key]}</b>{/if}{:else}{p.text}{/if}{/each}
