<script lang="ts">
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.scan2_registry_tab() }]);
</script>

<svelte:head><title>{m.scan2_registry_tab()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.scan2_registry_tab()} subtitle={m.ia06_registries_subtitle()} />
	<!-- 0.5.0: registry credentials belong to a tenant and live in its Tresor. -->
	<div class="card flex flex-col items-start gap-3 p-6">
		<h2 class="font-display text-base font-bold">{m.v050_settings_registries_title()}</h2>
		<p class="max-w-2xl text-sm text-ink-muted">{m.v050_settings_registries_text()}</p>
		<a class="btn btn-primary" href="/settings/tenant/tresor?art=registry">
			{m.v050_settings_registries_link()}
		</a>
	</div>
</div>
