<script lang="ts">
	import PageHeader from '#lib/components/PageHeader.svelte';
	import FourEyesPanel from '#lib/components/tenants/FourEyesPanel.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Four-eyes rules of the tenant (0.4.3 under Freigaben › Regeln); the requests themselves
	// wait in the Eingang and on /approvals.
	useBreadcrumbs(() => [{ label: m.ia06_s_approvals() }]);
</script>

<svelte:head><title>{m.ia06_s_approvals()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_approvals()} subtitle={m.ia06_approvals_subtitle()}>
		{#snippet actions()}
			<a href="/approvals" class="btn btn-secondary">{m.ia06_approvals_open()}</a>
		{/snippet}
	</PageHeader>
	<FourEyesPanel />
</div>
