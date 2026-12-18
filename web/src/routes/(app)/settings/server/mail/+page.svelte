<script lang="ts">
	import SystemMailPanel from '#lib/components/SystemMailPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.ia06_s_mail() }]);
</script>

<svelte:head><title>{m.ia06_s_mail()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_mail()} subtitle={m.ia06_mail_subtitle()} />
	<SystemMailPanel />
</div>
