<script lang="ts">
	import { page } from '$app/state';
	import { ArrowRight, ExternalLink } from '@lucide/svelte';
	import HandbookAsk from '#lib/components/HandbookAsk.svelte';
	import HandbookContent from '#lib/components/HandbookContent.svelte';
	import HandbookNav from '#lib/components/HandbookNav.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		handbookHref,
		loadHandbookArticle,
		loadHandbookIndex,
		type HandbookArticle,
		type HandbookIndex
	} from '#lib/handbook.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const slug = $derived(`${page.params.chapter}/${page.params.article}`);

	let index = $state<HandbookIndex | undefined>();
	let article = $state<HandbookArticle | undefined>();
	let failure = $state('');
	let feedback = $state<'' | 'sent' | 'failed'>('');
	let activeId = $state('');

	$effect(() => {
		loadHandbookIndex().then(
			(i) => (index = i),
			() => undefined
		);
	});

	$effect(() => {
		const s = slug;
		failure = '';
		feedback = '';
		loadHandbookArticle(s).then(
			(a) => {
				if (s !== slug) return;
				article = a;
				activeId = a.toc.find((t) => t.level === 2)?.id ?? '';
				// Jump to the section of the link once the article is there.
				requestAnimationFrame(() => {
					const id = decodeURIComponent(page.url.hash.slice(1));
					if (id) document.getElementById(id)?.scrollIntoView();
				});
			},
			(err) => {
				article = undefined;
				failure = errorMessage(err);
			}
		);
	});

	useBreadcrumbs(() => [
		{ label: m.hb_nav(), href: '/handbook' },
		...(article
			? [
					{ label: article.chapterTitle, href: `/handbook#${article.chapter}` },
					{ label: article.title }
				]
			: [])
	]);

	// Marks the section in view in "Auf dieser Seite".
	$effect(() => {
		if (!article) return;
		const heads = article.toc
			.filter((t) => t.level === 2)
			.map((t) => document.getElementById(t.id))
			.filter((e): e is HTMLElement => !!e);
		if (!heads.length) return;
		const onScroll = () => {
			let cur = heads[0]?.id ?? '';
			for (const h of heads) if (h.getBoundingClientRect().top < 140) cur = h.id;
			activeId = cur;
		};
		window.addEventListener('scroll', onScroll, { passive: true });
		return () => window.removeEventListener('scroll', onScroll);
	});

	async function sendFeedback(helpful: boolean) {
		if (!article) return;
		try {
			await call(api.POST('/handbook/feedback', { body: { ref: article.slug, helpful } }));
			feedback = 'sent';
		} catch {
			feedback = 'failed';
		}
	}

	const runtimeChip: Record<string, string> = {
		docker: 'bg-select text-brand-blue',
		podman: 'bg-[#f3eefc] text-[#5b21b6]',
		swarm: 'bg-chip-info text-[#075985]',
		kubernetes: 'bg-chip-ok text-success-ink'
	};
	const runtimeName: Record<string, string> = {
		docker: 'Docker',
		podman: 'Podman',
		swarm: 'Swarm',
		kubernetes: 'Kubernetes'
	};
	const sections = $derived(article?.toc.filter((t) => t.level === 2) ?? []);
	const canAsk = $derived(session.can('assistant:use'));
</script>

<svelte:head><title>{article?.title ?? m.hb_nav()} · CON10ER</title></svelte:head>

<div
	class="grid items-start gap-6 @main-lg:grid-cols-[220px_minmax(0,1fr)] @main-xl:grid-cols-[220px_minmax(0,1fr)_250px]"
>
	<div class="hidden @main-lg:block"><HandbookNav {index} current={slug} /></div>
	<article
		class="hb-print-article card flex min-w-0 flex-col gap-4 px-6 pt-7 pb-8 sm:px-9"
		aria-labelledby="hb-title"
	>
		{#if failure}
			<Notice kind="error" title={m.hb_load_failed()}>{failure}</Notice>
		{:else if !article}
			<Spinner label={m.common_loading()} />
		{:else}
			<div class="text-[13px] text-ink-muted">
				<a href="/handbook" class="hover:underline">{m.hb_nav()}</a> ›
				{article.chapterTitle} ›
				<span class="text-ink">{article.title}</span>
			</div>
			<h1 id="hb-title" class="font-display text-[30px] leading-tight font-bold">
				{article.title}
			</h1>
			<div class="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
				<span>
					{article.minutes === 1 ? m.hb_minutes_one() : m.hb_minutes({ count: article.minutes })}
				</span>
				{#if article.runtimes.length}
					<span aria-hidden="true">·</span>
					{#each article.runtimes as r (r)}
						<span class="rounded-md px-2 py-0.5 whitespace-nowrap {runtimeChip[r]}">
							{runtimeName[r]}
						</span>
					{/each}
				{/if}
				{#if article.updated}
					<span aria-hidden="true">·</span>
					<span>{m.hb_updated({ version: article.updated })}</span>
				{/if}
			</div>
			{#if article.planned}
				<Notice kind="info" title={m.hb_planned_title()}>{m.hb_planned_text()}</Notice>
			{/if}
			<div class="hb-lead-wrap">
				<HandbookContent html={article.html} />
			</div>
			<div
				class="no-print flex flex-wrap items-center justify-between gap-3 border-t border-line-soft pt-4"
			>
				<span class="flex items-center gap-2 text-[13px] text-ink-muted">
					{#if feedback === 'sent'}
						<span role="status">{m.hb_feedback_thanks()}</span>
					{:else}
						{m.hb_feedback_question()}
						<button
							type="button"
							class="h-[30px] rounded-md border border-line bg-white px-3 text-[13px] font-medium text-ink hover:bg-page"
							onclick={() => sendFeedback(true)}
						>
							{m.hb_feedback_yes()}
						</button>
						<button
							type="button"
							class="h-[30px] rounded-md border border-line bg-white px-3 text-[13px] font-medium text-ink hover:bg-page"
							onclick={() => sendFeedback(false)}
						>
							{m.hb_feedback_no()}
						</button>
						{#if feedback === 'failed'}<span class="text-danger-ink">
								{m.hb_feedback_failed()}
							</span>{/if}
					{/if}
				</span>
				{#if article.next}
					<a
						href={handbookHref(article.next.ref)}
						class="inline-flex items-center gap-1 text-sm font-semibold text-brand-blue hover:underline"
					>
						{m.hb_next({ title: article.next.title })}
						<ArrowRight class="size-3.5" aria-hidden="true" />
					</a>
				{/if}
			</div>
		{/if}
	</article>
	{#if article}
		<div class="no-print flex flex-col gap-4 @main-lg:col-span-2 @main-xl:col-span-1">
			{#if sections.length}
				<nav aria-label={m.hb_on_this_page()} class="flex flex-col gap-1.5 pt-1">
					<span class="text-[11px] font-semibold tracking-[0.06em] text-ink-muted uppercase">
						{m.hb_on_this_page()}
					</span>
					{#each sections as t (t.id)}
						<a
							href="#{t.id}"
							class="py-[3px] pl-2.5 text-[13px] {activeId === t.id
								? 'font-semibold text-brand-blue shadow-[inset_2px_0_0_var(--color-brand-blue)]'
								: 'text-ink-muted shadow-[inset_2px_0_0_var(--color-line)] hover:text-ink'}"
						>
							{t.title}
						</a>
					{/each}
				</nav>
			{/if}
			{#if article.openIn && article.openInLabel}
				<a href={article.openIn} class="btn btn-primary h-[38px] text-[13px]">
					{m.hb_open_in({ label: article.openInLabel })}
					<ExternalLink class="size-3.5" aria-hidden="true" />
				</a>
			{/if}
			{#if article.related.length}
				<section class="card flex flex-col gap-2 px-4 py-3.5">
					<b class="text-sm font-semibold">{m.hb_related()}</b>
					{#each article.related as r (r.ref)}
						<a href={handbookHref(r.ref)} class="text-[13px] text-brand-blue hover:underline">
							{r.ref.startsWith('glossar/') ? m.hb_glossary_link({ term: r.title }) : r.title}
						</a>
					{/each}
				</section>
			{/if}
			{#if canAsk}
				<HandbookAsk
					title={m.hb_ask_title()}
					text={m.hb_ask_text()}
					questions={article.questions}
				/>
			{/if}
		</div>
	{/if}
</div>
