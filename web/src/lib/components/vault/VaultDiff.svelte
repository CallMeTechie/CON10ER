<script lang="ts">
	/** The changed lines of one file, as in the 0.5 designs (file · line, - and + lines). */
	import type { FileChange } from '#lib/vaultai.ts';
	import { m } from '#lib/i18n.ts';

	let { change }: { change: FileChange } = $props();

	/** "- image: …": the sign, then the line without its indentation. */
	const show = (t: string) => t.slice(0, 1) + ' ' + t.slice(1).trimStart();
</script>

<div
	class="overflow-hidden rounded-lg border border-line bg-card font-mono text-[12px] leading-[1.65]"
>
	<div class="px-2.5 pt-2 pb-1 text-ink">
		{change.path} · {change.isNew ? m.vai_new_file() : m.vai_line({ n: change.line })}
	</div>
	{#each change.lines as l, i (i)}
		<div
			class="px-2.5 break-all whitespace-pre-wrap {l.kind === 'add'
				? 'bg-[#e9f7ee] text-[#166534]'
				: 'bg-[#fdecec] text-[#b42318]'}"
		>
			{show(l.text)}
		</div>
	{/each}
	{#if change.more}
		<div class="px-2.5 py-1 text-ink-muted">{m.vai_more_lines({ count: change.more })}</div>
	{/if}
	<div class="h-1.5"></div>
</div>
