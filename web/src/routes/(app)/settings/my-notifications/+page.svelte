<script lang="ts">
	import AccountPanel from '#lib/components/AccountPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_s_my_notifications() }]);
</script>

<svelte:head><title>{m.ia06_s_my_notifications()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_my_notifications()} subtitle={m.ia06_my_notifications_subtitle()} />
	<AccountPanel part="notifications" />
</div>
