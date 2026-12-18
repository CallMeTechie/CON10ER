<script lang="ts">
	import InboxPage from '#lib/components/requests/InboxPage.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.sr06_tab_inbox() }]);
</script>

<svelte:head><title>{m.sr06_tab_inbox()} · CON10ER</title></svelte:head>

<InboxPage />
