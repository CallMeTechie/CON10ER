<script lang="ts">
	import logo from '#lib/assets/brand/logo.svg';
	import LanguageSwitch from '#lib/components/LanguageSwitch.svelte';
	import { m } from '#lib/i18n.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
</script>

<svelte:head><title>{m.oauth_page_title()} · CON10ER</title></svelte:head>

<div class="relative flex min-h-screen flex-col items-center justify-center bg-page px-4 py-16">
	<div class="absolute top-4 right-4 sm:top-6 sm:right-6"><LanguageSwitch /></div>
	<main class="card w-full max-w-xl p-8 sm:p-10">
		<img src={logo} alt="CON10ER" class="mx-auto mb-8 h-9 w-auto" />
		{@render children()}
	</main>
	<p class="mt-6 text-xs text-ink-faint">{m.nav_claim()}</p>
</div>
