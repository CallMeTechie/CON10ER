<script lang="ts">
	import CompanyLoginPanel from '#lib/components/cloud/CompanyLoginPanel.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Sign-in providers of a CON10ER Cloud tenant, set up by its administrators.
	useBreadcrumbs(() => [{ label: m.csso_nav() }]);
</script>

<svelte:head><title>{m.csso_nav()} · CON10ER</title></svelte:head>

<CompanyLoginPanel />
