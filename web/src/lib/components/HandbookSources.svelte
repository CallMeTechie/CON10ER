<script lang="ts">
	import { BookText } from '@lucide/svelte';
	import { handbookHref, loadHandbookArticle, splitRef } from '#lib/handbook.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Handbook sources the assistant cited ([hb:…]): chips under the answer or the
	 * "Quellen dieser Antwort" list with a short quote of each section.
	 */
	let { refs, variant = 'chips' }: { refs: string[]; variant?: 'chips' | 'list' } = $props();

	interface Source {
		ref: string;
		chapter: string;
		title: string;
		quote: string;
	}
	let sources = $state<Record<string, Source>>({});

	$effect(() => {
		for (const ref of refs) {
			if (sources[ref]) continue;
			const { slug, anchor } = splitRef(ref);
			loadHandbookArticle(slug).then(
				(a) => {
					const s = a.sections.find((x) => x.id === anchor) ?? a.sections[0];
					const text = (s?.text ?? a.summary).replace(/\s+/g, ' ').trim();
					const quote = text.length > 110 ? `${text.slice(0, 110).replace(/\s+\S*$/, '')} …` : text;
					sources = {
						...sources,
						[ref]: {
							ref,
							chapter: a.chapterTitle,
							title: anchor && s?.title ? s.title : a.title,
							quote
						}
					};
				},
				() => undefined
			);
		}
	});

	const label = (ref: string) => {
		const s = sources[ref];
		return s ? `${s.chapter} › ${s.title}` : ref;
	};
</script>

{#snippet badge(n: number)}
	<span
		class="inline-grid h-[18px] min-w-[18px] place-items-center rounded bg-select px-1 text-[11px] font-bold text-brand-blue"
	>
		{n}
	</span>
{/snippet}

{#if variant === 'chips'}
	<div class="flex flex-wrap gap-1.5" data-testid="chat-sources">
		{#each refs as ref, i (ref)}
			<a
				href={handbookHref(ref)}
				class="inline-flex items-center gap-1.5 rounded-lg border border-line-strong bg-white px-2.5 py-[5px] text-xs font-semibold text-brand-blue hover:bg-select"
			>
				{@render badge(i + 1)}
				<BookText class="size-3.5" aria-hidden="true" />
				{m.hb_source_chip({ label: label(ref) })}
			</a>
		{/each}
	</div>
{:else}
	<ol class="flex flex-col gap-2.5">
		{#each refs as ref, i (ref)}
			<li class="flex flex-col gap-1.5 rounded-lg border border-line p-3">
				<a
					href={handbookHref(ref)}
					class="flex items-center gap-1.5 text-[13px] font-semibold text-brand-blue hover:underline"
				>
					{@render badge(i + 1)}
					{label(ref)}
				</a>
				{#if sources[ref]?.quote}
					<span class="border-l-2 border-line-strong pl-2 text-xs leading-normal text-ink-muted">
						{m.hb_quoted({ text: sources[ref]?.quote ?? '' })}
					</span>
				{/if}
			</li>
		{/each}
	</ol>
{/if}
