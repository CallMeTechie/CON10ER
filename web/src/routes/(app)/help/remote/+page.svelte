<script lang="ts">
	import RemoteSupportPanel from '#lib/components/help/RemoteSupportPanel.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_remote() }]);
</script>

<svelte:head><title>{m.ia06_remote()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-4">
	<RemoteSupportPanel />
</div>
