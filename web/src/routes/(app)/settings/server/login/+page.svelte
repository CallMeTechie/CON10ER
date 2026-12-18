<script lang="ts">
	import LoginSettingsPanel from '#lib/components/LoginSettingsPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_s_login() }]);
</script>

<svelte:head><title>{m.ia06_s_login()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_login()} subtitle={m.ia06_login_subtitle()} />
	<LoginSettingsPanel />
</div>
