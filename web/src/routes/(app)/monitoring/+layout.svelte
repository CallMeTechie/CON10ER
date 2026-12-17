<script lang="ts">
	import { page } from '$app/state';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import MonitoringNav from '#lib/components/monitoring/MonitoringNav.svelte';
	import PrometheusDialog from '#lib/components/monitoring/PrometheusDialog.svelte';
	import { m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import { meTenant } from '#lib/tenants.ts';
	import type { LayoutProps } from './$types';

	// Monitoring (M32): history of hosts and containers, uptime checks, alert rules and
	// status pages. One header and the tabs for every page of the area.
	let { children }: LayoutProps = $props();
	let promOpen = $state(false);

	const tenant = $derived(meTenant()?.activeName);
</script>

<div class="flex flex-col gap-5">
	<PageHeader
		title={m.mon_title()}
		subtitle={tenant ? m.mon_subtitle_tenant({ tenant }) : m.mon_subtitle()}
	>
		{#snippet actions()}
			{#if page.url.pathname === '/monitoring' && session.can('settings:manage')}
				<button type="button" class="btn btn-neutral" onclick={() => (promOpen = true)}>
					{m.mon_prom_button()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>
	<MonitoringNav />
	{@render children()}
</div>

<PrometheusDialog bind:open={promOpen} />
