<script lang="ts">
	import UpdatesPanel from '#lib/components/UpdatesPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.upd_tab() }]);
</script>

<svelte:head><title>{m.upd_tab()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.upd_tab()} subtitle={m.ia06_updates_subtitle()} />
	<UpdatesPanel />
</div>
