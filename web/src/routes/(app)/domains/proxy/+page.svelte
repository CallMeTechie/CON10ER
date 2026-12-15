<script lang="ts">
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import type { GateControlConnection, Gateway } from '#lib/proxy.ts';

	// Placeholder of the GateControl page (M25, M29): connection and gateways, read only.
	// The full page follows the mockups GateControlSettings and GatewayWizard1–5.
	const uid = $props.id();
	let connection = $state<GateControlConnection | undefined>();
	let gateways = $state<Gateway[]>([]);
	let failure = $state('');

	useBreadcrumbs(() => [{ label: m.px_title(), href: '/domains' }, { label: m.px_tab_proxy() }]);

	async function load() {
		try {
			[connection, gateways] = await Promise.all([
				call(api.GET('/gatecontrol')),
				call(api.GET('/gatecontrol/gateways'))
			]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	usePolling(load, 20_000);
</script>

<svelte:head><title>{m.px_tab_proxy()} · {m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-[18px]">
	<PageHeader title={m.px_title()} subtitle={m.gcb_subtitle()} />
	<DomainsNav />
	{#if failure}
		<p class="text-sm text-danger-ink" role="alert">{failure}</p>
	{:else if !connection}
		<Spinner label={m.common_loading()} />
	{:else}
		<section class="card flex flex-col gap-2 rounded-xl p-5" aria-labelledby="{uid}-conn">
			<h2 id="{uid}-conn" class="font-display text-base font-bold">{m.gcb_connection()}</h2>
			{#if connection.connected}
				<p class="text-sm">
					{m.gcb_connected({ url: connection.url ?? '' })}
					{#if connection.publicIpv4 || connection.publicIpv6}
						<span class="font-mono text-xs">
							· {[connection.publicIpv4, connection.publicIpv6].filter(Boolean).join(' · ')}
						</span>
					{/if}
				</p>
				{#if connection.error}<p class="text-sm text-danger-ink">{connection.error}</p>{/if}
			{:else}
				<p class="text-sm text-ink-muted">{m.gcb_not_connected()}</p>
			{/if}
		</section>
		<section class="card overflow-x-auto rounded-xl" aria-labelledby="{uid}-gw">
			<h2 id="{uid}-gw" class="px-5 pt-4 pb-2 font-display text-base font-bold">
				{m.gcb_gateways()}
			</h2>
			<table class="data-table">
				<thead>
					<tr>
						<th scope="col">{m.px_col_host()}</th>
						<th scope="col">{m.gcb_col_mode()}</th>
						<th scope="col">{m.gcb_col_state()}</th>
						<th scope="col">{m.gcb_col_routes()}</th>
					</tr>
				</thead>
				<tbody>
					{#each gateways as g (g.environmentId)}
						<tr>
							<td class="font-semibold">{g.environmentName}</td>
							<td>{g.mode ?? '–'}</td>
							<td>{g.state}{g.message ? ` · ${g.message}` : ''}</td>
							<td>{g.routes}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</section>
	{/if}
</div>
