<script lang="ts">
	import logo from '#lib/assets/brand/logo-white.svg';
	import LanguageSwitch from '#lib/components/LanguageSwitch.svelte';
	import { api, call } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
	let version = $state('');
	$effect(() => {
		void call(api.GET('/system/info'))
			.then((i) => (version = i.version))
			.catch(() => undefined);
	});
</script>

<div class="min-h-screen bg-page">
	<header class="on-dark flex h-16 items-center justify-between bg-nav px-6 sm:px-8">
		<img src={logo} alt="CON10ER" class="h-7 w-auto" />
		<div class="flex items-center gap-3 text-sm text-nav-ink">
			<span>{m.fb_fresh_setup()}</span>
			{#if version}<span class="rounded border border-nav-line px-2 py-0.5 font-mono text-xs">
					{version}
				</span>{/if}
			<LanguageSwitch />
		</div>
	</header>
	<main class="mx-auto max-w-[1440px] px-6 py-8 sm:px-8">
		{@render children()}
	</main>
</div>
