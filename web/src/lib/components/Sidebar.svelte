<script lang="ts">
	import { ChevronDown } from '@lucide/svelte';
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
	import { shellData } from '#lib/shell.svelte.ts';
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

	// On low screens the main list scrolls inside the sidebar (0.8.0): its entries keep their
	// height, a thin scrollbar and a button under the list show that more entries follow.
	let list: HTMLElement | undefined = $state();
	let more = $state(false);
	function measure() {
		if (list) more = list.scrollTop + list.clientHeight < list.scrollHeight - 2;
	}
	$effect(() => {
		if (!list) return;
		measure();
		const ro = new ResizeObserver(measure);
		ro.observe(list);
		for (const c of list.children) ro.observe(c);
		return () => ro.disconnect();
	});
</script>

<div
	class="on-dark flex h-full min-h-0 flex-col bg-nav px-3.5 pt-5 pb-[18px] text-nav-ink [@media(max-height:960px)]:pt-4 [@media(max-height:960px)]:pb-3"
>
	<a
		href="/"
		class="block shrink-0 px-2 pt-1 pb-[18px] [@media(max-height:960px)]:pb-3"
		aria-label={m.nav_home_label()}
		onclick={onnavigate}
	>
		<img src={logo} alt="CON10ER" class="h-7 w-auto" />
	</a>
	<!-- Mandant (M35): platform administrators switch; others see their tenant (not the default one). -->
	{#if isPlatformAdmin() || session.view || meTenant()?.providerId || (meTenant()?.activeId ?? DEFAULT_TENANT) !== DEFAULT_TENANT}
		<TenantSwitcher {onnavigate} />
	{/if}
	{#if session.can('environment:read') && !shellData.cloudOnly}
		<EnvSwitcher {onnavigate} />
	{/if}
	<nav
		bind:this={list}
		class="nav-scroll -mx-1 flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto overscroll-contain px-1 [@media(max-height:960px)]:gap-0.5"
		aria-label={m.nav_main_label()}
		onscroll={measure}
	>
		{#each primary as item (item.href)}
			<NavLink {item} {onnavigate} />
		{/each}
		<div
			class="mx-1 my-3 h-px shrink-0 bg-nav-line [@media(max-height:960px)]:my-2"
			role="presentation"
		></div>
		{#each visibleNav(secondaryNav) as item (item.href)}
			<NavLink {item} {onnavigate} dimmed={!!item.dockerOnly && runtime !== 'docker'} />
		{/each}
	</nav>
	<!-- Below the list: while entries are hidden below, the line carries a button that scrolls
	     on (0.8.0); nothing lies over the entries themselves. -->
	{#if more}
		<div class="mx-1 mt-1 flex h-5 shrink-0 items-center gap-2" data-testid="nav-more">
			<span class="h-px flex-1 bg-nav-line" aria-hidden="true"></span>
			<button
				type="button"
				class="grid h-5 w-9 place-items-center rounded-full border border-nav-line bg-nav-raised text-nav-muted hover:text-white"
				aria-label={m.nav_more()}
				title={m.nav_more()}
				onclick={() => list?.scrollBy({ top: 160, behavior: 'smooth' })}
			>
				<ChevronDown class="size-3.5" aria-hidden="true" />
			</button>
			<span class="h-px flex-1 bg-nav-line" aria-hidden="true"></span>
		</div>
	{:else}
		<div class="mx-1 mt-1 h-px shrink-0 bg-nav-line" role="presentation"></div>
	{/if}
	<nav
		class="flex shrink-0 flex-col gap-1 pt-3 [@media(max-height:960px)]:gap-0.5 [@media(max-height:960px)]:pt-2"
		aria-label={m.ia06_nav_bottom()}
	>
		{#each bottom as item (item.href)}
			<NavLink {item} {onnavigate} />
		{/each}
	</nav>
	<div
		class="flex shrink-0 flex-col gap-2.5 pt-3 [@media(max-height:960px)]:gap-2 [@media(max-height:960px)]:pt-2"
	>
		{#if session.view}
			<!-- A borrowed view (0.6.0): no assistant, no own user menu, the way back instead. -->
			<ViewAsSidebarCard view={session.view} />
		{:else}
			<AssistantCard {onnavigate} />
			<UserMenu sidebar {onnavigate} />
		{/if}
	</div>
</div>
