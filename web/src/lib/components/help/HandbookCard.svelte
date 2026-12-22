<script lang="ts">
	import { BookOpen, BookText } from '@lucide/svelte';
	import HelpCard from './HelpCard.svelte';
	import { handbookHref, loadHandbookIndex, type HandbookIndex } from '#lib/handbook.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// The articles people ask for most, with their titles from the handbook itself.
	const FEATURED = [
		meCloud() ? 'erste-schritte/cloud' : 'hosts/docker',
		'backups/grundlagen',
		'backups/wiederherstellen',
		'zugriff/benutzer-und-rollen',
		'zugriff/api-token-automatisierung',
		'tresor/ueberblick'
	];
	let index = $state<HandbookIndex | undefined>();
	$effect(() => {
		loadHandbookIndex().then(
			(i) => (index = i),
			() => undefined
		);
	});
	const articles = $derived(
		FEATURED.map((slug) =>
			index?.chapters.flatMap((c) => c.articles).find((a) => a.slug === slug)
		).filter((a) => !!a)
	);
</script>

<HelpCard icon={BookOpen} id="help-handbook" title={m.hb_nav()}>
	<p class="text-[13px] leading-relaxed text-ink-muted">
		{m.ia06_hb_text_before()}
		<kbd class="rounded border border-line-kbd px-1.5 font-mono text-[11px]">?</kbd>
		{m.ia06_hb_text_after()}
	</p>
	<ul class="flex flex-col">
		{#each articles as a (a.slug)}
			<li>
				<a
					href={handbookHref(a.slug)}
					class="flex items-center gap-2 py-1.5 text-[13px] text-ink hover:text-brand-blue"
				>
					<BookText class="size-3.5 shrink-0 text-ink-faint" aria-hidden="true" />{a.title}
				</a>
			</li>
		{/each}
	</ul>
	<a href="/handbook" class="text-[13px] font-semibold text-brand-blue hover:underline">
		{m.ia06_hb_open()}
	</a>
</HelpCard>
