<script lang="ts">
	import { ChevronRight, Menu as MenuIcon } from '@lucide/svelte';
	import ApprovalBell from './ApprovalBell.svelte';
	import UserMenu from './UserMenu.svelte';
	import { breadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { onmenu, menuOpen = false }: { onmenu: () => void; menuOpen?: boolean } = $props();
</script>

<header
	class="sticky top-0 z-30 flex h-16 shrink-0 items-center gap-4 border-b border-line bg-card px-4 md:px-7"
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
		<ol class="flex items-center gap-1.5 truncate text-sm text-ink-muted">
			{#each breadcrumbs.items as crumb, i (i)}
				{#if i > 0}
					<li aria-hidden="true"><ChevronRight class="size-3.5 text-ink-faint" /></li>
				{/if}
				<li class="truncate">
					{#if crumb.href && i < breadcrumbs.items.length - 1}
						<a href={crumb.href} class="hover:text-brand-blue hover:underline">{crumb.label}</a>
					{:else}
						<span
							class={i === breadcrumbs.items.length - 1 ? 'font-medium text-ink' : ''}
							aria-current={i === breadcrumbs.items.length - 1 ? 'page' : undefined}
						>
							{crumb.label}
						</span>
					{/if}
				</li>
			{/each}
		</ol>
	</nav>
	<ApprovalBell />
	<UserMenu />
</header>
