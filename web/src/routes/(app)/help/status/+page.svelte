<script lang="ts">
	import StatusList from '#lib/components/help/StatusList.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_help_tab_status() }]);
</script>

<svelte:head><title>{m.ia06_help_tab_status()} · CON10ER</title></svelte:head>

<div class="max-w-[760px]">
	<StatusList details />
</div>
