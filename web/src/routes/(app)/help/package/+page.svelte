<script lang="ts">
	import PackageCard from '#lib/components/help/PackageCard.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_help_tab_package() }]);
</script>

<svelte:head><title>{m.ia06_help_tab_package()} · CON10ER</title></svelte:head>

<div class="max-w-[760px]">
	<PackageCard />
</div>
