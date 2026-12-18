<script lang="ts">
	import logo from '#lib/assets/brand/logo-white.svg';
	import AssistantCard from './AssistantCard.svelte';
	import EnvSwitcher from './EnvSwitcher.svelte';
	import TenantSwitcher from './tenants/TenantSwitcher.svelte';
	import NavLink from './NavLink.svelte';
	import UserMenu from './UserMenu.svelte';
	import ViewAsSidebarCard from './viewas/ViewAsSidebarCard.svelte';
	import {
		bottomNav,
		currentNavRuntime,
		navForRuntime,
		secondaryNav,
		visibleNav
	} from '#lib/nav.ts';
	import { kubeNav, selectedKubernetesEnv } from '#lib/kubernetes-nav.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { updateHint } from '#lib/sysupdate.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { DEFAULT_TENANT, isPlatformAdmin, meTenant } from '#lib/tenants.ts';

	// Sidebar (0.6.0): daily work only. Upper block by runtime, operations below, Einstellungen
	// and Hilfe & Support at the bottom; the old "Verwaltung" block moved into Einstellungen.
	// The dot on "Einstellungen" when a newer, verified version exists.
	usePolling(() => updateHint.refresh(), 10 * 60_000);

	let { onnavigate }: { onnavigate?: () => void } = $props();

	// The upper block follows the runtime of the environment chosen in the switcher.
	const runtime = $derived(currentNavRuntime());
	const primary = $derived(visibleNav(navForRuntime(runtime)));
	const bottom = $derived(visibleNav(bottomNav));

	// Counters of the Kubernetes set (workloads, pods, nodes) from the cluster overview.
	const kubeEnv = $derived(selectedKubernetesEnv());
	usePolling(() => kubeNav.refresh(), 60_000);
	$effect(() => {
		if (kubeEnv?.id && kubeEnv.id !== kubeNav.envId) void kubeNav.refresh();
	});
</script>

<div class="on-dark flex h-full flex-col bg-nav px-3.5 pt-5 pb-[18px] text-nav-ink">
	<a
		href="/"
		class="block px-2 pt-1 pb-[18px]"
		aria-label={m.nav_home_label()}
		onclick={onnavigate}
	>
		<img src={logo} alt="CON10ER" class="h-7 w-auto" />
	</a>
	<!-- Mandant (M35): platform administrators switch; others see their tenant (not the default one). -->
	{#if isPlatformAdmin() || session.view || meTenant()?.providerId || (meTenant()?.activeId ?? DEFAULT_TENANT) !== DEFAULT_TENANT}
		<TenantSwitcher {onnavigate} />
	{/if}
	{#if session.can('environment:read')}
		<EnvSwitcher {onnavigate} />
	{/if}
	<nav
		class="-mx-1 flex flex-1 flex-col gap-1 overflow-y-auto px-1"
		aria-label={m.nav_main_label()}
	>
		{#each primary as item (item.href)}
			<NavLink {item} {onnavigate} />
		{/each}
		<div class="mx-1 my-3 h-px shrink-0 bg-nav-line" role="presentation"></div>
		{#each visibleNav(secondaryNav) as item (item.href)}
			<NavLink {item} {onnavigate} dimmed={!!item.dockerOnly && runtime !== 'docker'} />
		{/each}
		<!-- Fades out the entries below the visible area while the list can still scroll. -->
		<div
			class="pointer-events-none sticky bottom-0 -mb-1 h-5 shrink-0 bg-linear-to-t from-nav to-transparent"
			aria-hidden="true"
		></div>
	</nav>
	<div class="mx-1 mt-1 h-px shrink-0 bg-nav-line" role="presentation"></div>
	<nav class="flex flex-col gap-1 pt-3" aria-label={m.ia06_nav_bottom()}>
		{#each bottom as item (item.href)}
			<NavLink {item} {onnavigate} />
		{/each}
	</nav>
	<div class="flex flex-col gap-2.5 pt-3">
		{#if session.view}
			<!-- A borrowed view (0.6.0): no assistant, no own user menu, the way back instead. -->
			<ViewAsSidebarCard view={session.view} />
		{:else}
			<AssistantCard {onnavigate} />
			<UserMenu sidebar {onnavigate} />
		{/if}
	</div>
</div>
