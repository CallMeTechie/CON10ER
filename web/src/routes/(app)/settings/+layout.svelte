<script lang="ts">
	import { page } from '$app/state';
	import LevelBadge from '#lib/components/settings/LevelBadge.svelte';
	import SettingsNav from '#lib/components/settings/SettingsNav.svelte';
	import SettingsNavCompact from '#lib/components/settings/SettingsNavCompact.svelte';
	import { useCrumbPrefix } from '#lib/breadcrumbs.svelte.ts';
	import { settingsPage, tenantName } from '#lib/settings-nav.ts';
	import { m } from '#lib/i18n.ts';
	import type { LayoutProps } from './$types';

	// Einstellungen (0.6.0): sub-navigation by level on the left, the page with its level
	// badge on the right (on a narrow page area next to the dock: a selection on top). The pages keep their own header and trail after the prefix.
	let { children }: LayoutProps = $props();

	const hit = $derived(settingsPage(page.url.pathname));

	// Links with an anchor (#password from e-mails, #acc-email from banners): the sections
	// render once their data has loaded, so wait briefly for the anchor.
	$effect(() => {
		const id = page.url.hash.slice(1);
		if (!id) return;
		let tries = 0;
		const timer = setInterval(() => {
			const el = document.getElementById(id);
			if (el || ++tries > 40) {
				clearInterval(timer);
				el?.scrollIntoView({ block: 'start' });
			}
		}, 75);
		return () => clearInterval(timer);
	});

	useCrumbPrefix(() => {
		const crumbs = [{ label: m.nav_settings(), href: '/settings' }];
		if (!hit) return crumbs;
		const group =
			hit.group.level === 'tenant'
				? m.ia06_crumb_tenant({ name: tenantName() })
				: hit.group.level === 'server'
					? m.ia06_lv_server()
					: hit.group.level === 'provider'
						? m.vb06_lv_provider()
						: m.ia06_lv_me();
		return [...crumbs, { label: group, href: hit.group.items[0]?.href }];
	});
</script>

<div class="flex flex-col gap-6 @main-lg:flex-row @main-lg:items-start @main-lg:gap-5">
	<!-- A narrow page area on a wide window (the dock is open): one selection on top
	     instead of the column; small windows keep the full list as before. -->
	<div class="shrink-0 lg:@max-main-lg:hidden"><SettingsNav /></div>
	<div class="hidden lg:@max-main-lg:block"><SettingsNavCompact /></div>
	<div class="flex min-w-0 flex-1 flex-col gap-4">
		{#if hit}
			<div><LevelBadge level={hit.group.level} text={hit.group.badge()} /></div>
		{/if}
		{@render children()}
	</div>
</div>
