<script lang="ts">
	import logo from '#lib/assets/brand/logo-white.svg';
	import AssistantCard from './AssistantCard.svelte';
	import EnvSwitcher from './EnvSwitcher.svelte';
	import NavLink from './NavLink.svelte';
	import { primaryNavFor, secondaryNav, visibleNav } from '#lib/nav.ts';
	import { kubeNav, selectedKubernetesEnv } from '#lib/kubernetes-nav.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { updateHint } from '#lib/sysupdate.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// The dot on "Einstellungen" when a newer, verified version exists.
	usePolling(() => updateHint.refresh(), 10 * 60_000);

	let { onnavigate }: { onnavigate?: () => void } = $props();

	// Kubernetes clusters have their own entries; backups and scans stay with Docker.
	const kubeEnv = $derived(selectedKubernetesEnv());
	usePolling(() => kubeNav.refresh(), 60_000);
	$effect(() => {
		if (kubeEnv?.id && kubeEnv.id !== kubeNav.envId) void kubeNav.refresh();
	});
</script>

<div class="on-dark flex h-full flex-col bg-nav px-3.5 pt-5 pb-4 text-nav-ink">
	<a
		href="/"
		class="block px-2 pt-1 pb-[18px]"
		aria-label={m.nav_home_label()}
		onclick={onnavigate}
	>
		<img src={logo} alt="CON10ER" class="h-7 w-auto" />
	</a>
	{#if session.can('environment:read')}
		<EnvSwitcher {onnavigate} />
	{/if}
	<nav
		class="-mx-1 flex flex-1 flex-col gap-1 overflow-y-auto px-1"
		aria-label={m.nav_main_label()}
	>
		{#each visibleNav(primaryNavFor(kubeEnv?.runtime)) as item (item.href)}
			<NavLink {item} {onnavigate} />
		{/each}
		<div class="mx-1 my-3 h-px shrink-0 bg-nav-line" role="presentation"></div>
		{#each visibleNav(secondaryNav) as item (item.href)}
			<NavLink {item} {onnavigate} dimmed={!!kubeEnv && !!item.dockerOnly} />
		{/each}
	</nav>
	<div class="flex flex-col gap-2.5 pt-4">
		<AssistantCard {onnavigate} />
		<p class="px-1.5 text-xs text-nav-muted">{m.nav_claim()}</p>
	</div>
</div>
