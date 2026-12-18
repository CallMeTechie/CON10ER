<script lang="ts">
	import { page } from '$app/state';
	import RequestsPage from '#lib/components/requests/RequestsPage.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const number = $derived(page.params.number ?? '');
	useBreadcrumbs(() => [
		{ label: m.sr06_tab_requests(), href: '/help/requests' },
		{ label: `#${number}` }
	]);
</script>

<svelte:head><title>#{number} · {m.sr06_tab_requests()} · CON10ER</title></svelte:head>

<RequestsPage {number} />
