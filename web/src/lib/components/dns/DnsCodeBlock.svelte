<script lang="ts">
	import type { Snippet } from 'svelte';
	import DnsCopy from './DnsCopy.svelte';

	/** Dark code block with a title bar and a copy button (records, commands, configs). */
	let { text, head, children }: { text: string; head: Snippet; children?: Snippet } = $props();
</script>

<div class="overflow-hidden rounded-[10px] bg-term-bar text-term-ink">
	<div
		class="flex items-center justify-between gap-3 border-b border-term-line bg-[#16213a] px-3.5 py-2 text-[12.5px]"
	>
		<span class="min-w-0">{@render head()}</span>
		<DnsCopy
			{text}
			class="btn btn-sm h-7 border border-[#3b4d73] bg-term-bar px-2.5 text-xs text-white hover:bg-[#1e2a40]"
		/>
	</div>
	<pre
		class="overflow-x-auto px-3.5 py-3.5 font-mono text-[12.5px] leading-[1.75] whitespace-pre">{#if children}{@render children()}{:else}{text}{/if}</pre>
</div>
