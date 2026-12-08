<script lang="ts">
	import { page } from '$app/state';
	import { m } from '#lib/i18n.ts';
</script>

<svelte:head><title>{page.status} · CON10ER</title></svelte:head>

<main class="mx-auto mt-24 max-w-md px-4 text-center">
	<p class="font-display text-6xl font-bold text-brand-blue">{page.status}</p>
	<h1 class="mt-4 font-display text-2xl font-semibold">
		{page.status === 404
			? m.error_page_not_found()
			: page.status === 403
				? m.error_page_forbidden()
				: m.error_page_generic()}
	</h1>
	<p class="mt-2 text-ink-muted">{page.error?.message}</p>
	<a href="/" class="btn btn-primary mt-8">{m.error_page_back()}</a>
</main>
