<script lang="ts">
	import LicensePanel from '#lib/components/license/LicensePanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.lic_tab() }]);
</script>

<svelte:head><title>{m.lic_tab()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.lic_tab()} subtitle={m.ia06_license_subtitle()} />
	<LicensePanel />
</div>
