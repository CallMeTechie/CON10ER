<script lang="ts">
	import { page } from '$app/state';
</script>

<svelte:head><title>{page.status} · CON10ER</title></svelte:head>

<div class="mx-auto mt-24 max-w-md text-center">
	<p class="font-display text-6xl font-bold text-brand-cyan">{page.status}</p>
	<h1 class="mt-4 font-display text-2xl font-semibold">
		{page.status === 404 ? 'Seite nicht gefunden' : 'Etwas ist schiefgelaufen'}
	</h1>
	<p class="mt-2 text-ink-muted">{page.error?.message}</p>
	<a
		href="/"
		class="mt-8 inline-block rounded-lg bg-brand-blue px-4 py-2 font-medium text-white hover:bg-brand-blue/80"
	>
		Zum Dashboard
	</a>
</div>
