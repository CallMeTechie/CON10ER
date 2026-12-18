<script lang="ts">
	import { page } from '$app/state';
	import InboxPage from '#lib/components/requests/InboxPage.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const number = $derived(page.params.number ?? '');
	useBreadcrumbs(() => [
		{ label: m.sr06_tab_inbox(), href: '/help/inbox' },
		{ label: `#${number}` }
	]);
</script>

<svelte:head><title>#{number} · {m.sr06_tab_inbox()} · CON10ER</title></svelte:head>

<InboxPage {number} />
