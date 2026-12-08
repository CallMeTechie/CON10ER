<script lang="ts">
	import logo from '#lib/assets/brand/logo.svg';
	import { m } from '#lib/i18n.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
</script>

<div class="flex min-h-screen flex-col items-center justify-center bg-page px-4 py-10">
	<main class="card w-full max-w-md p-8 sm:p-10">
		<img src={logo} alt="CON10ER" class="mx-auto mb-8 h-9 w-auto" />
		{@render children()}
	</main>
	<p class="mt-6 text-xs text-ink-faint">{m.nav_claim()}</p>
</div>
