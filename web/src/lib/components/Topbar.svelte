<script lang="ts">
	import { Menu as MenuIcon, Search } from '@lucide/svelte';
	import CommandPalette from './CommandPalette.svelte';
	import LanguageSwitch from './LanguageSwitch.svelte';
	import Inbox from './Inbox.svelte';
	import UserMenu from './UserMenu.svelte';
	import AssistantIcon from './icons/AssistantIcon.svelte';
	import { page } from '$app/state';
	import { breadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { onmenu, menuOpen = false }: { onmenu: () => void; menuOpen?: boolean } = $props();

	let paletteOpen = $state(false);
	const dockOpen = $derived(assistantDock.open && !assistantDock.collapsed);
	let mac = $state(false);
	const shortcut = $derived(mac ? '⌘K' : `${m.shell_shortcut_ctrl()} K`);

	$effect(() => {
		mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
		const onKey = (e: KeyboardEvent) => {
			if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 'k') {
				e.preventDefault();
				paletteOpen = !paletteOpen;
			}
		};
		window.addEventListener('keydown', onKey);
		return () => window.removeEventListener('keydown', onKey);
	});
</script>

<header
	class="sticky top-0 z-30 flex h-16 shrink-0 items-center gap-3 border-b border-line bg-card px-4 md:gap-4 md:px-7"
>
	<button
		type="button"
		class="btn-ghost grid size-9 place-items-center rounded-lg md:hidden"
		aria-label={m.nav_open_menu()}
		aria-expanded={menuOpen}
		aria-controls="mobile-nav"
		onclick={onmenu}
	>
		<MenuIcon class="size-5" aria-hidden="true" />
	</button>
	<nav aria-label={m.breadcrumb_label()} class="min-w-0 flex-1">
		<ol class="flex items-center gap-1 truncate text-sm text-ink-muted">
			{#each breadcrumbs.all as crumb, i (i)}
				{#if i > 0}
					<li aria-hidden="true">/</li>
				{/if}
				<li class="truncate">
					{#if crumb.href && i < breadcrumbs.all.length - 1}
						<a href={crumb.href} class="hover:text-brand-blue hover:underline">{crumb.label}</a>
					{:else}
						<span aria-current={i === breadcrumbs.all.length - 1 ? 'page' : undefined}>
							{crumb.label}
						</span>
					{/if}
				</li>
			{/each}
		</ol>
	</nav>
	<button
		type="button"
		class="hidden h-[38px] w-[340px] max-w-[40%] shrink items-center gap-2.5 rounded-lg border border-line bg-brand-light px-3 text-left text-sm text-ink-faint hover:border-line-strong lg:flex"
		aria-label={m.shell_search_label({ shortcut })}
		aria-haspopup="dialog"
		onclick={() => (paletteOpen = true)}
		data-testid="search-trigger"
	>
		<Search class="size-4 shrink-0" strokeWidth={2} />
		<span class="min-w-0 flex-1 truncate">{m.shell_search_placeholder()}</span>
		<kbd
			class="rounded border border-line-kbd px-[5px] py-px font-mono text-[11px] leading-4 text-ink-faint"
		>
			{shortcut}
		</kbd>
	</button>
	<button
		type="button"
		class="btn-ghost grid size-9 place-items-center rounded-lg lg:hidden"
		aria-label={m.shell_search_label({ shortcut })}
		aria-haspopup="dialog"
		onclick={() => (paletteOpen = true)}
	>
		<Search class="size-5" />
	</button>
	{#if session.can('assistant:use') && !session.view}
		{#if page.url.pathname.startsWith('/assistant')}
			<a
				href="/assistant"
				class="hidden h-[38px] shrink-0 items-center gap-2 rounded-lg border border-brand-blue bg-brand-blue px-3.5 text-sm font-semibold whitespace-nowrap text-white sm:inline-flex"
				aria-current="page"
			>
				<AssistantIcon class="size-4 text-white" />
				{m.shell_assistant()}
			</a>
		{:else}
			<!-- Opens the dock on the right (0.8.0); filled while it is open. -->
			<button
				type="button"
				class="hidden h-[38px] shrink-0 items-center gap-2 rounded-lg border px-3.5 text-sm font-semibold whitespace-nowrap sm:inline-flex {dockOpen
					? 'border-brand-blue bg-brand-blue text-white hover:bg-brand-blue-dark'
					: 'border-chip-info-line bg-chip-info text-ink hover:border-brand-cyan'}"
				aria-pressed={dockOpen}
				aria-controls="assistant-dock"
				onclick={() => assistantDock.toggle()}
				data-testid="topbar-assistant"
			>
				<AssistantIcon class="size-4 {dockOpen ? 'text-white' : 'text-brand-blue'}" />
				{m.shell_assistant()}
			</button>
		{/if}
	{/if}
	<div class="hidden sm:block"><LanguageSwitch variant="topbar" /></div>
	<Inbox />
	<!-- From md up the user block sits at the bottom of the sidebar (language included). -->
	{#if !session.view}<div class="md:hidden"><UserMenu /></div>{/if}
</header>

<CommandPalette bind:open={paletteOpen} />
