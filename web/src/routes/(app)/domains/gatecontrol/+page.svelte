<script lang="ts">
	import { WILDCARD_HANDBOOK } from '#lib/wildcards.ts';
	import { Info } from '@lucide/svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import RouteDialog from '#lib/components/domains/RouteDialog.svelte';
	import AccessLog from '#lib/components/gatecontrol/AccessLog.svelte';
	import ConnectForm from '#lib/components/gatecontrol/ConnectForm.svelte';
	import ConnectionCard from '#lib/components/gatecontrol/ConnectionCard.svelte';
	import DefaultsCard from '#lib/components/gatecontrol/DefaultsCard.svelte';
	import GatewayDetailsDialog from '#lib/components/gatecontrol/GatewayDetailsDialog.svelte';
	import GatewayTable from '#lib/components/gatecontrol/GatewayTable.svelte';
	import LicenseCard from '#lib/components/gatecontrol/LicenseCard.svelte';
	import OriginCard from '#lib/components/gatecontrol/OriginCard.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { gcHandbook, type GateControlConflict } from '#lib/gatecontrol.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { handbookHref } from '#lib/handbook.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import type {
		GateControlConnection,
		Gateway,
		ProxyAccessEntry,
		ProxyRoute,
		ProxySettings
	} from '#lib/proxy.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	let conn = $state<GateControlConnection | undefined>();
	let gateways = $state<Gateway[]>([]);
	let settings = $state<ProxySettings | undefined>();
	let conflicts = $state<GateControlConflict[]>([]);
	let routes = $state<ProxyRoute[]>([]);
	let log = $state<ProxyAccessEntry[]>([]);
	let logError = $state<string | undefined>();
	let failure = $state('');
	let syncing = $state(false);
	let detailsEnv = $state('');
	let detailsOpen = $state(false);
	let routeOpen = $state(false);
	let editing = $state<ProxyRoute | undefined>();

	const canSync = $derived(canAnywhere('proxy:manage'));
	const managed = $derived(
		routes.filter((r) => r.sync.status === 'applied' || r.sync.status === 'unchanged').length
	);
	const gcHost = $derived(conn?.url ?? '');

	useBreadcrumbs(() => [{ label: m.px_title(), href: '/domains' }, { label: m.gc_tab() }]);

	async function load() {
		try {
			const c = await call(api.GET('/gatecontrol'));
			const [g, s, r] = await Promise.all([
				call(api.GET('/gatecontrol/gateways')),
				call(api.GET('/proxy/settings')),
				call(api.GET('/proxy/routes'))
			]);
			[conn, gateways, settings, routes] = [c, g, s, r];
			if (c.connected) {
				const [cf, l] = await Promise.all([
					call(api.GET('/gatecontrol/conflicts')).catch(() => []),
					call(api.GET('/gatecontrol/access-log', { params: { query: { limit: 8 } } })).catch(
						(err) => ({ entries: [], error: errorMessage(err) })
					)
				]);
				conflicts = cf;
				log = l.entries;
				logError = l.error;
			} else {
				conflicts = [];
				log = [];
			}
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 10_000);

	async function sync() {
		syncing = true;
		try {
			const r = await call(api.POST('/gatecontrol/sync', { body: {} }));
			toasts.success(m.gc_sync_started({ count: r.gateways }));
			setTimeout(refresh, 1500);
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			syncing = false;
		}
	}

	function details(g: Gateway) {
		detailsEnv = g.environmentId;
		detailsOpen = true;
	}
	function rename(c: GateControlConflict) {
		editing = routes.find((r) => r.id === c.routeId);
		if (editing) routeOpen = true;
	}
</script>

<svelte:head><title>{m.gc_tab()} · {m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-[18px]">
	<PageHeader title={m.px_title()} subtitle={m.gcb_subtitle()}>
		{#snippet actions()}
			{#if conn?.connected && canSync}
				<button
					type="button"
					class="btn btn-secondary h-10 text-[13px]"
					disabled={syncing}
					onclick={sync}
				>
					{m.gc_sync_now()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>
	<DomainsNav />

	<div
		class="flex items-start gap-2.5 rounded-[10px] border border-chip-info-line bg-chip-info px-3.5 py-3 text-[13px] leading-[1.55]"
	>
		<Info class="mt-0.5 size-4 flex-none text-brand-blue" aria-hidden="true" />
		<span>
			<b>{m.gc_optional_title()}</b>
			{m.gc_optional_text()}
			<a href={handbookHref(gcHandbook.connect)} class="font-semibold text-brand-blue">
				{m.gc_optional_link()}
			</a>
		</span>
	</div>

	<div
		class="flex items-start gap-2.5 rounded-[10px] border border-line bg-white px-3.5 py-3 text-[13px] leading-[1.55]"
	>
		<Info class="mt-0.5 size-4 flex-none text-ink-muted" aria-hidden="true" />
		<span>
			<b>{m.wc_gc_hint_title()}</b>
			{m.wc_gc_hint_text()}
			<a href={handbookHref(WILDCARD_HANDBOOK)} class="font-semibold text-brand-blue">
				{m.wc_gc_hint_link()}
			</a>
		</span>
	</div>

	{#if failure}
		<p class="card p-4 text-sm text-danger-ink" role="alert">{failure}</p>
	{/if}

	{#if !conn && !failure}
		<div class="card p-6"><Spinner label={m.common_loading()} /></div>
	{:else if conn}
		<div class="grid items-start gap-4 @main-lg:grid-cols-[minmax(0,1.5fr)_minmax(300px,1fr)]">
			{#if conn.connected}
				<ConnectionCard {conn} onchange={refresh} />
			{:else}
				<ConnectForm onchange={refresh} />
			{/if}
			<LicenseCard license={conn.license} />
		</div>

		<GatewayTable {gateways} connected={conn.connected} ondetails={details} />

		<div class="grid items-start gap-4 @main-lg:grid-cols-2">
			{#if conn.connected}<OriginCard
					{managed}
					{conflicts}
					onrename={rename}
					uiUrl={conn.uiUrl}
				/>{/if}
			{#if settings}
				<DefaultsCard {settings} uiUrl={conn.uiUrl} onchange={refresh} />
			{/if}
		</div>

		{#if conn.connected}
			<AccessLog
				entries={log}
				error={logError}
				offline={gateways.filter((g) => g.state === 'offline').map((g) => g.environmentId)}
			/>
		{/if}
	{/if}
</div>

<GatewayDetailsDialog
	bind:open={detailsOpen}
	envId={detailsEnv}
	{gcHost}
	extended={!!conn?.extended}
	onchange={refresh}
/>
<RouteDialog bind:open={routeOpen} route={editing} hosts={gateways} onsaved={refresh} />
