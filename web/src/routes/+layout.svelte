<script lang="ts">
	import '../app.css';
	import logo from '#lib/assets/brand/logo-white.svg';
	import NavLink from '#lib/components/NavLink.svelte';
	import { primaryNav, secondaryNav } from '#lib';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
</script>

<div class="flex min-h-screen">
	<aside
		class="sticky top-0 hidden h-screen w-60 shrink-0 flex-col border-r border-line bg-surface-raised md:flex"
	>
		<a href="/" class="flex h-16 items-center px-5" aria-label="CON10ER – Dashboard">
			<img src={logo} alt="CON10ER" class="h-7 w-auto" />
		</a>
		<nav class="flex flex-1 flex-col gap-1 overflow-y-auto px-3 py-2" aria-label="Hauptnavigation">
			{#each primaryNav as item (item.href)}
				<NavLink {item} />
			{/each}
			<div class="my-3 border-t border-line"></div>
			{#each secondaryNav as item (item.href)}
				<NavLink {item} />
			{/each}
		</nav>
	</aside>

	<div class="flex min-w-0 flex-1 flex-col">
		<header class="flex h-16 items-center border-b border-line px-6 md:hidden">
			<img src={logo} alt="CON10ER" class="h-6 w-auto" />
		</header>
		<main class="flex-1 p-6 md:p-8">
			{@render children()}
		</main>
	</div>
</div>
