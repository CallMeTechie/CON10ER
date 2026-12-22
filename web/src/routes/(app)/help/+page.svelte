<script lang="ts">
	import AboutCard from '#lib/components/help/AboutCard.svelte';
	import ContactCard from '#lib/components/help/ContactCard.svelte';
	import HandbookCard from '#lib/components/help/HandbookCard.svelte';
	import PackageCard from '#lib/components/help/PackageCard.svelte';
	import RemoteCard from '#lib/components/help/RemoteCard.svelte';
	import StatusList from '#lib/components/help/StatusList.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canBundle, canRemote } from '#lib/help-support.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => []);
</script>

<svelte:head><title>{m.ia06_nav_help()} · CON10ER</title></svelte:head>

<div class="grid items-start gap-4 @main-lg:grid-cols-2">
	<div class="flex flex-col gap-4">
		<HandbookCard />
		{#if canBundle()}<PackageCard />{/if}
		<AboutCard />
	</div>
	<div class="flex flex-col gap-4">
		{#if !meCloud()}<StatusList />{/if}
		<ContactCard />
		{#if canRemote()}<RemoteCard />{/if}
	</div>
</div>
