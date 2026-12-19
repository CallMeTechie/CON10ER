<script lang="ts">
	import { inlineMarkdown, textBlocks } from '#lib/assistantchat.ts';
	import type { Align } from '#lib/chatmarkdown.ts';
	import { handbookHref, splitCitations } from '#lib/handbook.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * One text of an assistant answer with its Markdown (0.8.1): headings, lists,
	 * task lists, tables (scrolling sideways inside the bubble), code blocks and
	 * quotes, built from Svelte elements only (no HTML from the answer), plus the
	 * handbook citations [hb:…]. Used by the dock and the assistant page.
	 */
	let {
		text,
		refs = [],
		size = 'dock'
	}: { text: string; refs?: string[]; size?: 'dock' | 'page' } = $props();

	const blocks = $derived(textBlocks(text));
	const alignClass: Record<Align, string> = {
		left: 'text-left',
		center: 'text-center',
		right: 'text-right',
		'': 'text-left'
	};
	const codeInline = $derived(
		size === 'dock'
			? 'rounded border border-line bg-page px-1 font-mono text-[12px]'
			: 'rounded bg-page px-[5px] py-px font-mono text-[13px]'
	);
</script>

{#snippet md(text: string)}{#each inlineMarkdown(text) as p, i (i)}{#if p.kind === 'bold'}<b
				class="font-semibold"
			>
				{p.text}
			</b>{:else if p.kind === 'italic'}<i>{p.text}</i>{:else if p.kind === 'code'}<code
				class={codeInline}
			>
				{p.text}
			</code>{:else}{p.text}{/if}{/each}{/snippet}
{#snippet rich(text: string)}{#each splitCitations(text, refs) as c, i (i)}{#if c.kind === 'cite'}<a
				href={handbookHref(c.ref)}
				class="mx-0.5 inline-grid h-[18px] min-w-[18px] place-items-center rounded bg-select px-1 align-[1px] text-[11px] leading-none font-bold text-brand-blue hover:bg-line-strong"
				aria-label={m.hb_source_n({ n: c.n })}
			>
				{c.n}
			</a>{:else}{@render md(c.text)}{/if}{/each}{/snippet}

{#each blocks as b, bi (bi)}
	{#if b.kind === 'h'}
		<!-- Answer headings sit below the headings of the page: # becomes h3. -->
		<svelte:element
			this={`h${Math.min(6, b.level + 2)}`}
			class="font-display font-bold text-ink {b.level <= 2 ? 'text-[15px]' : 'text-[14px]'}"
		>
			{@render rich(b.text)}
		</svelte:element>
	{:else if b.kind === 'ol'}
		<ol class="flex list-decimal flex-col gap-1 pl-5" start={b.start}>
			{#each b.items as item, ii (ii)}<li>{@render rich(item)}</li>{/each}
		</ol>
	{:else if b.kind === 'ul'}
		<ul
			class="flex flex-col gap-1 {b.items.some((x) => x.checked !== undefined)
				? ''
				: 'list-disc pl-5'}"
		>
			{#each b.items as item, ii (ii)}
				{#if item.checked !== undefined}
					<li class="flex items-start gap-2">
						<input
							type="checkbox"
							class="mt-[3px] size-3.5 shrink-0 accent-brand-blue"
							checked={item.checked}
							disabled
						/>
						<span class="min-w-0">{@render rich(item.text)}</span>
					</li>
				{:else}
					<li>{@render rich(item.text)}</li>
				{/if}
			{/each}
		</ul>
	{:else if b.kind === 'table'}
		<div
			class="max-w-full overflow-x-auto rounded-lg border border-line bg-card"
			data-testid="chat-table"
		>
			<table class="min-w-full border-collapse text-[12.5px] leading-[1.45]">
				<thead>
					<tr>
						{#each b.head as cell, ci (ci)}
							<th
								scope="col"
								class="min-w-20 border-b border-line bg-page px-2.5 py-1.5 font-semibold break-words {alignClass[
									b.align[ci] ?? ''
								]}"
							>
								{@render rich(cell)}
							</th>
						{/each}
					</tr>
				</thead>
				<tbody>
					{#each b.rows as row, ri (ri)}
						<tr>
							{#each row as cell, ci (ci)}
								<td
									class="min-w-20 border-t border-line-soft px-2.5 py-1.5 align-top break-words {alignClass[
										b.align[ci] ?? ''
									]}"
								>
									{@render rich(cell)}
								</td>
							{/each}
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{:else if b.kind === 'code'}
		<pre
			class="max-w-full overflow-x-auto rounded-lg bg-term px-3 py-2.5 font-mono text-[12px] leading-relaxed text-term-ink"
			data-lang={b.lang || undefined}><code>{b.text}</code></pre>
	{:else if b.kind === 'quote'}
		<blockquote class="border-l-[3px] border-line-strong pl-3 whitespace-pre-wrap text-ink-muted">
			{@render rich(b.text)}
		</blockquote>
	{:else if b.kind === 'hr'}
		<hr class="border-line" />
	{:else}
		<p class="whitespace-pre-wrap">{@render rich(b.text)}</p>
	{/if}
{/each}
