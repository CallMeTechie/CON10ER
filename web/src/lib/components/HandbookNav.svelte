<script lang="ts">
	import { ChevronDown, ChevronRight } from '@lucide/svelte';
	import { handbookHref, handbookOnlineUrl, type HandbookIndex } from '#lib/handbook.ts';
	import { m } from '#lib/i18n.ts';

	/** Chapters and articles of the handbook; the current chapter is open. */
	let { index, current = '' }: { index: HandbookIndex | undefined; current?: string } = $props();

	const currentChapter = $derived(current.split('/')[0] ?? '');
	let toggled = $state<Record<string, boolean>>({});
	const isOpen = (slug: string) => toggled[slug] ?? slug === currentChapter;
</script>

<div class="no-print flex flex-col gap-2.5">
	<nav aria-label={m.hb_chapters()} class="flex flex-col gap-0.5">
		{#each index?.chapters ?? [] as c (c.slug)}
			{@const single = c.articles.length === 1}
			{@const open = isOpen(c.slug)}
			{#if single}
				<a
					href={handbookHref(c.articles[0]?.slug ?? '')}
					class="flex items-center gap-1.5 rounded-md px-2 py-1.5 text-[13px] text-ink hover:bg-white
						{c.slug === currentChapter ? 'font-semibold' : 'font-medium'}"
					aria-current={c.articles[0]?.slug === current ? 'page' : undefined}
				>
					<span class="w-3"></span>{c.title}
				</a>
			{:else}
				<button
					type="button"
					class="flex items-center gap-1.5 rounded-md px-2 py-1.5 text-left text-[13px] text-ink hover:bg-white
						{c.slug === currentChapter ? 'font-semibold' : 'font-medium'}"
					aria-expanded={open}
					onclick={() => (toggled = { ...toggled, [c.slug]: !open })}
				>
					{#if open}
						<ChevronDown
							class="size-3 shrink-0 text-ink-faint"
							strokeWidth={2.4}
							aria-hidden="true"
						/>
					{:else}
						<ChevronRight
							class="size-3 shrink-0 text-ink-faint"
							strokeWidth={2.4}
							aria-hidden="true"
						/>
					{/if}
					{c.title}
				</button>
				{#if open}
					{#each c.articles as a (a.slug)}
						<a
							href={handbookHref(a.slug)}
							class="ml-[18px] block rounded-md px-2.5 py-[5px] text-[13px]
								{a.slug === current
								? 'bg-select font-semibold text-brand-blue shadow-[inset_2px_0_0_var(--color-brand-blue)]'
								: 'text-ink-muted hover:bg-white hover:text-ink'}"
							aria-current={a.slug === current ? 'page' : undefined}
						>
							{a.title}
						</a>
					{/each}
				{/if}
			{/if}
		{/each}
	</nav>
	<div class="mt-2.5 flex flex-col gap-1.5 border-t border-line pt-3 text-xs text-ink-muted">
		<button
			type="button"
			class="self-start font-semibold text-brand-blue hover:underline"
			onclick={() => window.print()}
		>
			{m.hb_pdf()}
		</button>
		<span>
			{m.hb_online()}
			<a
				href={handbookOnlineUrl}
				target="_blank"
				rel="noopener noreferrer"
				class="text-brand-blue hover:underline"
			>
				GitHub
			</a>
		</span>
	</div>
</div>
