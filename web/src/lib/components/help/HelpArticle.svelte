<script lang="ts">
	import { ExternalLink, Sparkles } from '@lucide/svelte';
	import HandbookContent from '../HandbookContent.svelte';
	import Spinner from '../Spinner.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import {
		handbookHref,
		loadHandbookArticle,
		splitRef,
		type HandbookArticle
	} from '#lib/handbook.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * A handbook section for the context help: crumb, title, text, related links
	 * and the buttons "Im Handbuch öffnen" and "Assistent dazu fragen". Used by the
	 * dock's "Hilfe" tab and by the modal help over dialogs.
	 */
	let {
		ref,
		titleId,
		hint = '',
		onleave,
		onask
	}: {
		ref: string;
		titleId: string;
		/** "passt zu: Dienste" – what the section fits on the page. */
		hint?: string;
		/** A link leaves the help (closes it). */
		onleave?: () => void;
		/** "Assistent dazu fragen" (with the question); absent: link to /assistant. */
		onask?: (question: string) => void;
	} = $props();

	let article = $state<HandbookArticle | undefined>();
	let failure = $state('');

	const target = $derived(splitRef(ref));
	const section = $derived(
		article ? article.sections.find((s) => s.id === target.anchor) : undefined
	);

	$effect(() => {
		const slug = target.slug;
		if (!slug) return;
		failure = '';
		loadHandbookArticle(slug).then(
			(a) => (article = a),
			(err) => {
				article = undefined;
				failure = errorMessage(err);
			}
		);
	});

	const title = $derived(section && section.id ? section.title : (article?.title ?? ''));
	const question = $derived(m.hb_ask_about({ title: title || article?.title || '' }));
	const askHref = $derived(`/assistant?prompt=${encodeURIComponent(question)}`);
</script>

{#if article}
	<div
		class="flex flex-wrap items-center gap-x-1 gap-y-0.5 border-b border-line px-5 py-2.5 text-xs text-ink-muted"
	>
		<span class="truncate">{article.chapterTitle} › {article.title}</span>
		{#if hint}
			<span
				class="ml-auto rounded-md bg-[#eaf1fc] px-2 py-0.5 text-[11px] font-semibold text-brand-blue"
			>
				{hint}
			</span>
		{/if}
	</div>
{/if}
<div class="flex min-h-0 flex-1 flex-col gap-3.5 overflow-auto p-5">
	{#if failure}
		<p class="text-sm text-danger-ink">{failure}</p>
	{:else if !article}
		<Spinner label={m.common_loading()} />
	{:else}
		<h2 id={titleId} class="font-display text-xl font-bold">{title}</h2>
		<HandbookContent html={section?.html ?? article.sections[0]?.html ?? ''} compact />
		{#if article.related.length}
			<div class="flex flex-col gap-1.5 pt-1">
				<b class="text-[13px] font-semibold">{m.hb_more()}</b>
				{#each article.related as r (r.ref)}
					<a
						href={handbookHref(r.ref)}
						class="text-[13px] text-brand-blue hover:underline"
						onclick={() => onleave?.()}
					>
						{r.ref.startsWith('glossar/') ? m.hb_glossary_link({ term: r.title }) : r.title}
					</a>
				{/each}
			</div>
		{/if}
	{/if}
</div>
<div class="flex gap-2 border-t border-line bg-[#f8fafc] px-5 py-3.5">
	<a
		href={handbookHref(ref)}
		class="btn btn-primary h-[38px] flex-1 text-[13px]"
		onclick={() => onleave?.()}
	>
		{m.hb_open_in_handbook()}
		<ExternalLink class="size-3.5" aria-hidden="true" />
	</a>
	{#if session.can('assistant:use') && !session.view}
		{#if onask}
			<button
				type="button"
				class="btn btn-secondary h-[38px] flex-1 text-[13px]"
				onclick={() => onask(question)}
			>
				<Sparkles class="size-3.5" aria-hidden="true" />
				{m.hb_ask_assistant()}
			</button>
		{:else}
			<a
				href={askHref}
				class="btn btn-secondary h-[38px] flex-1 text-[13px]"
				onclick={() => onleave?.()}
			>
				<Sparkles class="size-3.5" aria-hidden="true" />
				{m.hb_ask_assistant()}
			</a>
		{/if}
	{/if}
</div>
