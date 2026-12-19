<script lang="ts">
	import { page } from '$app/state';
	import { ExternalLink } from '@lucide/svelte';
	import HandbookAsk from '#lib/components/HandbookAsk.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		handbookHref,
		searchHandbook,
		type HandbookHit,
		type HandbookSearchResult
	} from '#lib/handbook.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const q = $derived((page.url.searchParams.get('q') ?? '').trim());

	let result = $state<HandbookSearchResult | undefined>();
	let loading = $state(false);
	let failure = $state('');
	let filter = $state<'all' | 'articles' | 'glossary'>('all');

	useBreadcrumbs(() => [{ label: m.hb_nav(), href: '/handbook' }, { label: m.hb_search_crumb() }]);

	$effect(() => {
		const query = q;
		if (!query) {
			result = undefined;
			return;
		}
		loading = true;
		searchHandbook(query).then(
			(r) => {
				if (query !== q) return;
				result = r;
				failure = '';
				loading = false;
			},
			(err) => {
				failure = errorMessage(err);
				loading = false;
			}
		);
	});

	/** Hits grouped by chapter, in the order of their best hit. */
	const groups = $derived.by(() => {
		const out: { chapter: string; title: string; hits: HandbookHit[] }[] = [];
		for (const h of result?.hits ?? []) {
			let g = out.find((x) => x.chapter === h.chapter);
			if (!g) {
				g = { chapter: h.chapter, title: h.chapterTitle, hits: [] };
				out.push(g);
			}
			g.hits.push(h);
		}
		return out;
	});
	const nArticles = $derived(result?.hits.length ?? 0);
	const nGlossary = $derived(result?.glossary.length ?? 0);
	const best = $derived(result?.hits[0]?.ref);
	/** Pages of CON10ER the found articles are about. */
	const direct = $derived.by(() => {
		const seen = new Map<string, string>();
		for (const h of result?.hits ?? []) {
			if (h.openIn && h.openInLabel && !seen.has(h.openIn)) seen.set(h.openIn, h.openInLabel);
		}
		return [...seen].slice(0, 4);
	});
	const showArticles = $derived(filter !== 'glossary');
	const showGlossary = $derived(filter !== 'articles');
	const quote = (s: string) => m.hb_quoted({ text: s });

	/** A hit title split into plain parts and parts matching a search word. */
	function titleParts(title: string): { text: string; match: boolean }[] {
		const words = q
			.split(/\s+/)
			.filter((w) => w.length >= 3)
			.map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
		if (!words.length) return [{ text: title, match: false }];
		const split = new RegExp(`(${words.join('|')})`, 'gi');
		const whole = new RegExp(`^(?:${words.join('|')})$`, 'i');
		return title
			.split(split)
			.filter((t) => t)
			.map((t) => ({ text: t, match: whole.test(t) }));
	}
</script>

<svelte:head><title>{m.hb_search_crumb()} · {m.hb_nav()} · CON10ER</title></svelte:head>

{#if !q}
	<p class="text-sm text-ink-muted">{m.hb_search_empty_query()}</p>
{:else if failure}
	<Notice kind="error" title={m.hb_search_failed()}>{failure}</Notice>
{:else if !result}
	<Spinner label={m.common_loading()} />
{:else}
	<div class="flex flex-wrap items-center gap-1.5">
		{#each [{ key: 'all', label: m.hb_filter_all( { count: nArticles + nGlossary } ) }, { key: 'articles', label: m.hb_filter_articles( { count: nArticles } ) }, { key: 'glossary', label: m.hb_filter_glossary( { count: nGlossary } ) }] as f (f.key)}
			<button
				type="button"
				class="h-8 rounded-full border px-3 text-[13px] {filter === f.key
					? 'border-brand-blue bg-select font-semibold text-brand-blue'
					: 'border-line bg-white font-medium text-ink hover:border-line-strong'}"
				aria-pressed={filter === f.key}
				onclick={() => (filter = f.key as typeof filter)}
			>
				{f.label}
			</button>
		{/each}
		<span class="ml-2 text-[13px] text-ink-muted" role="status">
			{nArticles + nGlossary === 1
				? m.hb_hits_for_one()
				: m.hb_hits_for({ count: nArticles + nGlossary })}
			<b class="font-semibold text-ink">{quote(q)}</b>
			{#if result.alsoFound.length}
				· {m.hb_also_found({ list: result.alsoFound.map(quote).join(', ') })}
			{/if}
			{#if loading}<Spinner />{/if}
		</span>
	</div>
	<div class="grid items-start gap-6 @main-xl:grid-cols-[minmax(0,1fr)_320px]">
		<div class="flex min-w-0 flex-col gap-[22px]">
			{#if showArticles}
				{#each groups as g (g.chapter)}
					<section class="flex flex-col gap-2.5" aria-labelledby="hbs-{g.chapter}">
						<h2
							id="hbs-{g.chapter}"
							class="text-[13px] font-semibold tracking-[0.04em] text-ink-muted uppercase"
						>
							{g.title} <span class="font-medium">· {g.hits.length}</span>
						</h2>
						{#each g.hits as h (h.ref)}
							<a
								href={handbookHref(h.ref)}
								class="flex flex-col gap-1.5 rounded-[10px] border bg-white px-4 py-3.5 text-ink hover:border-line-strong
									{h.ref === best
									? 'border-line-strong shadow-[inset_3px_0_0_var(--color-brand-blue)]'
									: 'border-line'}"
							>
								<span class="text-xs text-ink-muted">
									{m.hb_nav()} › {h.chapterTitle}{h.anchor ? ` › ${h.articleTitle}` : ''}
								</span>
								<span class="text-base font-semibold text-brand-blue">
									{#each titleParts(h.title) as t, i (i)}{#if t.match}<mark
												class="rounded-[3px] bg-chip-warn px-0.5 text-ink"
											>
												{t.text}
											</mark>{:else}{t.text}{/if}{/each}
								</span>
								<span class="text-sm leading-relaxed text-[#1f2937]">
									{#each h.snippet as s, i (i)}{#if s.match}<mark
												class="rounded-[3px] bg-chip-warn px-0.5 font-semibold text-ink"
											>
												{s.text}
											</mark>{:else}{s.text}{/if}{/each}
								</span>
								{#if h.ref === best}
									<span
										class="self-start rounded-full bg-chip-ok px-2 py-0.5 text-[11px] font-bold text-success-ink"
									>
										{m.hb_best_hit()}
									</span>
								{/if}
							</a>
						{/each}
					</section>
				{:else}
					<p class="text-sm text-ink-muted">{m.hb_no_hits()}</p>
				{/each}
			{/if}
		</div>
		<div class="flex flex-col gap-4">
			{#if showGlossary && nGlossary}
				<section class="flex flex-col gap-2.5" aria-labelledby="hbs-glossary">
					<h2
						id="hbs-glossary"
						class="text-[13px] font-semibold tracking-[0.04em] text-ink-muted uppercase"
					>
						{m.hb_glossary()} · {nGlossary}
					</h2>
					{#each result.glossary as g (g.ref)}
						<div class="flex flex-col gap-1 rounded-[10px] border border-line bg-white px-3.5 py-3">
							<b class="text-sm font-semibold">{g.term}</b>
							<span class="text-[13px] leading-normal text-[#1f2937]">{g.text}</span>
							<a
								href={handbookHref(g.ref)}
								class="text-xs font-semibold text-brand-blue hover:underline"
							>
								{m.hb_in_glossary()}
							</a>
						</div>
					{/each}
				</section>
			{/if}
			{#if direct.length}
				<section class="card flex flex-col gap-2 px-4 py-3.5">
					<b class="text-sm font-semibold">{m.hb_direct()}</b>
					{#each direct as [href, label] (href)}
						<a
							{href}
							class="flex items-center justify-between gap-2 text-[13px] font-semibold text-brand-blue hover:underline"
						>
							<span>{label}</span>
							<ExternalLink class="size-3.5 shrink-0" aria-hidden="true" />
						</a>
					{/each}
				</section>
			{/if}
			{#if session.can('assistant:use')}
				<HandbookAsk title={m.hb_ask_short()} question={m.hb_ask_search({ query: q })} />
			{/if}
		</div>
	</div>
{/if}
