<script lang="ts">
	import { FileText } from '@lucide/svelte';

	/**
	 * A unified diff with line numbers, as the plan card of the dock shows a
	 * compose change (0.8.0): removed lines red with the old number, added lines
	 * green with the new one.
	 */
	let { diff, file, meta, label }: { diff: string; file: string; meta?: string; label: string } =
		$props();

	type Line = { kind: 'add' | 'del' | 'ctx' | 'hunk'; n?: number; text: string };
	const lines = $derived.by(() => {
		const out: Line[] = [];
		let o = 0;
		let n = 0;
		for (const l of diff.replace(/\n$/, '').split('\n')) {
			if (l.startsWith('---') || l.startsWith('+++')) continue;
			const h = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(l);
			if (h) {
				o = Number(h[1]);
				n = Number(h[2]);
				if (out.length) out.push({ kind: 'hunk', text: '…' });
				continue;
			}
			if (l.startsWith('-')) out.push({ kind: 'del', n: o++, text: l.slice(1) });
			else if (l.startsWith('+')) out.push({ kind: 'add', n: n++, text: l.slice(1) });
			else {
				out.push({ kind: 'ctx', n: n, text: l.slice(1) });
				o++;
				n++;
			}
		}
		return out;
	});
	const row = {
		add: 'bg-[#eaf8ef] text-[#166534]',
		del: 'bg-[#fef0ef] text-[#9f1c1c]',
		ctx: 'text-ink',
		hunk: 'bg-[#f1f5fb] text-ink-muted'
	};
	const num = {
		add: 'bg-[#d3f0dd]',
		del: 'bg-[#fce0de]',
		ctx: '',
		hunk: ''
	};
	const sign = { add: '+', del: '-', ctx: ' ', hunk: ' ' };
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div
	class="max-h-64 overflow-auto rounded-lg border border-line bg-card font-mono text-[11.5px] leading-[1.65]"
	tabindex="0"
	role="region"
	aria-label={label}
	data-testid="compose-diff"
>
	<div
		class="sticky top-0 flex items-center gap-1.5 border-b border-line bg-[#f8fafc] px-2 py-1 font-sans text-[11.5px] text-ink-muted"
	>
		<FileText class="size-3.5" aria-hidden="true" />
		<b class="font-semibold text-ink">{file}</b>
		{#if meta}<span class="ml-auto">{meta}</span>{/if}
	</div>
	{#each lines as l, i (i)}
		<div class="flex whitespace-pre {row[l.kind]}">
			<span class="w-8 flex-none pr-1.5 text-right text-ink-faint select-none {num[l.kind]}">
				{l.n ?? ''}
			</span>
			<span class="w-3 flex-none select-none" aria-hidden="true">{sign[l.kind]}</span>
			<span class="min-w-0 pr-2">
				{#if l.kind === 'add'}<span class="sr-only">+</span>{:else if l.kind === 'del'}<span
						class="sr-only"
					>
						-
					</span>{/if}{l.text || ' '}
			</span>
		</div>
	{/each}
</div>
