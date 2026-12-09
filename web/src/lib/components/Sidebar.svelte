<script lang="ts">
	import logo from '#lib/assets/brand/logo-white.svg';
	import NavLink from './NavLink.svelte';
	import { canAnywhere } from '#lib/git.ts';
	import { primaryNav, secondaryNav, type NavItem } from '#lib/nav.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let { onnavigate }: { onnavigate?: () => void } = $props();

	const visible = (items: NavItem[]) =>
		items.filter(
			(i) =>
				(!i.permission || session.can(i.permission)) &&
				(!i.anyPermission || session.canAny(i.anyPermission)) &&
				(!i.envPermission || canAnywhere(i.envPermission)) &&
				(!i.visible || i.visible())
		);
</script>

<div class="on-dark flex h-full flex-col bg-nav px-3.5 pt-5 pb-4 text-nav-ink">
	<a
		href="/"
		class="mb-4 block px-2 pt-1 pb-3"
		aria-label={m.nav_home_label()}
		onclick={onnavigate}
	>
		<img src={logo} alt="CON10ER" class="h-7 w-auto" />
	</a>
	<nav class="flex flex-1 flex-col gap-1 overflow-y-auto" aria-label={m.nav_main_label()}>
		{#each visible(primaryNav) as item (item.href)}
			<NavLink {item} {onnavigate} />
		{/each}
		<div class="mx-1 my-3 h-px bg-nav-line" role="presentation"></div>
		{#each visible(secondaryNav) as item (item.href)}
			<NavLink {item} {onnavigate} />
		{/each}
	</nav>
	<p class="px-3 pt-4 text-xs text-nav-muted">{m.nav_claim()}</p>
</div>
