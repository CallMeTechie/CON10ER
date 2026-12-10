<script lang="ts">
	import { BookOpen, ExternalLink, Sparkles, X } from '@lucide/svelte';
	import HandbookContent from './HandbookContent.svelte';
	import Spinner from './Spinner.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import {
		handbookHref,
		loadHandbookArticle,
		splitRef,
		type HandbookArticle
	} from '#lib/handbook.ts';
	import { helpPanel } from '#lib/helppanel.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * The docked context help: a handbook section next to the page. Opened from a
	 * modal dialog it opens modally on top of it (everything else is inert then).
	 */
	let { docked = $bindable(false) }: { docked?: boolean } = $props();

	let dialog: HTMLDialogElement | undefined = $state();
	let article = $state<HandbookArticle | undefined>();
	let failure = $state('');

	const target = $derived(splitRef(helpPanel.ref));
	const section = $derived(
		article ? article.sections.find((s) => s.id === target.anchor) : undefined
	);

	$effect(() => {
		const slug = target.slug;
		if (!helpPanel.open || !slug) return;
		failure = '';
		loadHandbookArticle(slug).then(
			(a) => (article = a),
			(err) => {
				article = undefined;
				failure = errorMessage(err);
			}
		);
	});

	$effect(() => {
		if (!dialog) return;
		if (helpPanel.open && !dialog.open) {
			const modal = !!document.querySelector('dialog:modal');
			if (modal) dialog.showModal();
			else dialog.show();
			docked = !modal;
		}
		if (!helpPanel.open && dialog.open) dialog.close();
		if (!helpPanel.open) docked = false;
	});

	// A non-modal dialog does not close on Escape by itself.
	$effect(() => {
		if (!helpPanel.open) return;
		const onKey = (e: KeyboardEvent) => {
			if (e.key === 'Escape' && docked) helpPanel.close();
		};
		window.addEventListener('keydown', onKey);
		return () => window.removeEventListener('keydown', onKey);
	});

	const title = $derived(section && section.id ? section.title : (article?.title ?? ''));
	const crumb = $derived(article ? `${article.chapterTitle} › ${article.title}` : '');
	const askHref = $derived(
		`/assistant?prompt=${encodeURIComponent(m.hb_ask_about({ title: title || article?.title || '' }))}`
	);
</script>

<dialog
	bind:this={dialog}
	class="no-print fixed top-16 right-0 bottom-0 left-auto z-40 m-0 flex h-auto max-h-none w-[440px] max-w-full flex-col border-0 border-l border-line bg-card p-0 text-ink shadow-[-12px_0_32px_rgba(16,24,40,0.10)] backdrop:bg-transparent [&:not([open])]:hidden"
	aria-labelledby="help-title"
	onclose={() => helpPanel.close()}
>
	<div class="flex items-center justify-between gap-3 border-b border-line px-5 py-3.5">
		<span class="flex items-center gap-2 text-[13px] font-semibold text-brand-blue">
			<BookOpen class="size-4" aria-hidden="true" />
			{m.hb_help()}
		</span>
		<span class="min-w-0 flex-1 truncate text-xs text-ink-muted">{crumb}</span>
		<button
			type="button"
			class="grid size-[30px] place-items-center rounded-md border border-line bg-white hover:bg-page"
			aria-label={m.hb_help_close()}
			onclick={() => helpPanel.close()}
		>
			<X class="size-4" aria-hidden="true" />
		</button>
	</div>
	<div class="flex flex-1 flex-col gap-3.5 overflow-auto p-5">
		{#if failure}
			<p class="text-sm text-danger-ink">{failure}</p>
		{:else if !article}
			<Spinner label={m.common_loading()} />
		{:else}
			<h2 id="help-title" class="font-display text-xl font-bold">{title}</h2>
			<HandbookContent html={section?.html ?? article.sections[0]?.html ?? ''} compact />
			{#if article.related.length}
				<div class="flex flex-col gap-1.5 pt-1">
					<b class="text-[13px] font-semibold">{m.hb_more()}</b>
					{#each article.related as r (r.ref)}
						<a
							href={handbookHref(r.ref)}
							class="text-[13px] text-brand-blue hover:underline"
							onclick={() => helpPanel.close()}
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
			href={handbookHref(helpPanel.ref)}
			class="btn btn-primary h-[38px] flex-1 text-[13px]"
			onclick={() => helpPanel.close()}
		>
			{m.hb_open_in_handbook()}
			<ExternalLink class="size-3.5" aria-hidden="true" />
		</a>
		{#if session.can('assistant:use')}
			<a
				href={askHref}
				class="btn btn-secondary h-[38px] flex-1 text-[13px]"
				onclick={() => helpPanel.close()}
			>
				<Sparkles class="size-3.5" aria-hidden="true" />
				{m.hb_ask_assistant()}
			</a>
		{/if}
	</div>
</dialog>
