<script lang="ts">
	import AssistantRulesPanel from '#lib/components/AssistantRulesPanel.svelte';
	import ServerWideNote from '#lib/components/settings/ServerWideNote.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_s_maintenance() }]);
</script>

<svelte:head><title>{m.ia06_s_maintenance()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_maintenance()} subtitle={m.ia06_maintenance_subtitle()} />
	<ServerWideNote />
	<AssistantRulesPanel />
</div>
