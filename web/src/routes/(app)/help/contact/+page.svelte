<script lang="ts">
	import ContactCard from '#lib/components/help/ContactCard.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_help_tab_contact() }]);
</script>

<svelte:head><title>{m.ia06_help_tab_contact()} · CON10ER</title></svelte:head>

<div class="max-w-[760px]">
	<ContactCard />
</div>
