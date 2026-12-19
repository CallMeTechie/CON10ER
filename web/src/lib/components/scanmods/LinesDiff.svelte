<script lang="ts">
	import { FileText } from '@lucide/svelte';

	/** A suggested change of a few lines: removed lines red, added lines green. */
	let {
		file,
		note,
		context,
		before = [],
		after = [],
		line
	}: {
		file: string;
		note?: string;
		/** Section line shown above (e.g. "services.server"). */
		context?: string;
		before?: string[];
		after?: string[];
		/** Line of the first changed line in the file. */
		line?: number;
	} = $props();
</script>

<div class="overflow-hidden rounded-lg border border-line font-mono text-[12px]">
	<div
		class="flex items-center justify-between gap-2 border-b border-line bg-[#f8fafc] px-2.5 py-1.5 font-sans text-[12px]"
	>
		<span class="flex min-w-0 items-center gap-1.5 font-semibold">
			<FileText class="size-3.5 shrink-0 text-ink-muted" aria-hidden="true" />
			<span class="truncate">{file}</span>
		</span>
		{#if note}<span class="shrink-0 text-ink-faint">{note}</span>{/if}
	</div>
	{#if context}
		<div class="bg-[#f8fafc] px-2.5 py-0.5 text-ink-faint">
			<span class="mr-2 inline-block w-6"></span>@@ {context}
		</div>
	{/if}
	{#each before as l, i (i)}
		<div class="flex bg-[#fdecec] text-[#b42318]">
			<span class="w-8 shrink-0 bg-[#fbd5d5] px-1 text-right text-[#b42318]/70">
				{line ? line + i : ''}
			</span>
			<span class="w-4 shrink-0 text-center">-</span>
			<span class="min-w-0 break-all whitespace-pre-wrap">{l}</span>
		</div>
	{/each}
	{#each after as l, i (i)}
		<div class="flex bg-[#e6faf0] text-[#05603a]">
			<span class="w-8 shrink-0 bg-[#c9f0dc] px-1 text-right text-[#05603a]/70">
				{line ? line + i : ''}
			</span>
			<span class="w-4 shrink-0 text-center">+</span>
			<span class="min-w-0 break-all whitespace-pre-wrap">{l}</span>
		</div>
	{/each}
</div>
