<script lang="ts">
	import AccountPanel from '#lib/components/AccountPanel.svelte';
	import MyRolesCard from '#lib/components/settings/MyRolesCard.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_s_profile() }]);
</script>

<svelte:head><title>{m.ia06_s_profile()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_profile()} subtitle={m.ia06_profile_subtitle()} />
	<AccountPanel part="profile" />
	<MyRolesCard />
</div>
