<script lang="ts">
	import RemoteCard from '#lib/components/help/RemoteCard.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_remote() }]);
</script>

<svelte:head><title>{m.ia06_remote()} · CON10ER</title></svelte:head>

<div class="max-w-[760px]">
	<RemoteCard />
</div>
