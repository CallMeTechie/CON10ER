<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Search } from '@lucide/svelte';
	import HelpHeader from '#lib/components/help/HelpHeader.svelte';
	import { useCrumbPrefix } from '#lib/breadcrumbs.svelte.ts';
	import { loadHandbookIndex, type HandbookIndex } from '#lib/handbook.ts';
	import { getLocale, m } from '#lib/i18n.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();

	// The handbook is the tab "Handbuch" of Hilfe & Support (0.6.0).
	useCrumbPrefix(() => [{ label: m.ia06_nav_help(), href: '/help' }]);

	let index = $state<HandbookIndex | undefined>();
	let input: HTMLInputElement | undefined = $state();
	let query = $state('');

	$effect(() => {
		loadHandbookIndex().then(
			(i) => (index = i),
			() => undefined
		);
	});

	// The search field shows the query of the search page.
	$effect(() => {
		if (page.url.pathname === '/handbook/search') query = page.url.searchParams.get('q') ?? '';
	});

	// "/" jumps into the search field.
	$effect(() => {
		const onKey = (e: KeyboardEvent) => {
			if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey) return;
			const t = e.target as HTMLElement | null;
			if (t?.closest('input, textarea, select, [contenteditable="true"]')) return;
			e.preventDefault();
			input?.focus();
		};
		window.addEventListener('keydown', onKey);
		return () => window.removeEventListener('keydown', onKey);
	});

	function submit() {
		const q = query.trim();
		if (q) void goto(`/handbook/search?q=${encodeURIComponent(q)}`);
	}
</script>

<div class="flex flex-col gap-5">
	<HelpHeader search={false} />
	<div class="no-print flex flex-wrap items-center gap-3">
		<form
			role="search"
			class="flex h-[46px] min-w-0 flex-[1_1_420px] items-center gap-2.5 rounded-[10px] border border-line-strong bg-white px-3.5 focus-within:border-brand-blue"
			onsubmit={(e) => {
				e.preventDefault();
				submit();
			}}
		>
			<Search class="size-[18px] shrink-0 text-ink-faint" aria-hidden="true" />
			<input
				bind:this={input}
				bind:value={query}
				type="search"
				class="min-w-0 flex-1 bg-transparent text-[15px] outline-none placeholder:text-ink-faint"
				placeholder={m.hb_search_placeholder()}
				aria-label={m.hb_search_label()}
				autocomplete="off"
				data-testid="handbook-search"
			/>
			<kbd
				class="rounded border border-line-kbd px-1.5 py-px font-mono text-[11px] leading-4 text-ink-faint"
			>
				/
			</kbd>
		</form>
		<span class="text-[13px] text-ink-muted">
			{m.hb_language()}
			<b class="font-semibold text-ink">
				{getLocale() === 'en' ? m.shell_language_en() : m.shell_language_de()}
			</b>
			· {m.hb_language_follows()}
		</span>
		{#if index}
			<span class="text-[13px] text-ink-muted">{m.hb_version({ version: index.version })}</span>
		{/if}
	</div>
	{@render children()}
</div>
