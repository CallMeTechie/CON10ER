<script lang="ts">
	import AboutCard from '#lib/components/help/AboutCard.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_help_tab_about() }]);
</script>

<svelte:head><title>{m.ia06_help_tab_about()} · CON10ER</title></svelte:head>

<div class="max-w-[760px]">
	<AboutCard details />
</div>
