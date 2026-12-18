<script lang="ts">
	import EditionBadge from '#lib/components/EditionBadge.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import NetworkPanel from '#lib/components/tenants/NetworkPanel.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Own IPs of the tenants (0.4.0); only the operator changes them.
	useBreadcrumbs(() => [{ label: m.ia06_s_network() }]);
</script>

<svelte:head><title>{m.ia06_s_network()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_network()}>
		<p class="mt-1.5 flex flex-wrap items-center gap-1.5 text-sm text-ink-muted">
			{m.ten_net_subtitle()}
			<EditionBadge edition="provider" />
		</p>
	</PageHeader>
	<NetworkPanel />
</div>
