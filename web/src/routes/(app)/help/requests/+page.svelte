<script lang="ts">
	import RequestsPage from '#lib/components/requests/RequestsPage.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.sr06_tab_requests() }]);
</script>

<svelte:head><title>{m.sr06_tab_requests()} · CON10ER</title></svelte:head>

<RequestsPage />
