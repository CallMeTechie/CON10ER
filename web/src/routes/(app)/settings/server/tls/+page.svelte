<script lang="ts">
	import ServerTlsPanel from '#lib/components/ServerTlsPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_s_tls() }]);
</script>

<svelte:head><title>{m.ia06_s_tls()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_tls()} subtitle={m.ia06_tls_subtitle()} />
	<ServerTlsPanel />
</div>
