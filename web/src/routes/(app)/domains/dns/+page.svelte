<script lang="ts">
	import { Plus } from '@lucide/svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import DnsWayHint from '#lib/components/dns/DnsWayHint.svelte';
	import DnsZonesColumn from '#lib/components/dns/DnsZonesColumn.svelte';
	import CertificatesInfo from '#lib/components/gatecontrol/CertificatesInfo.svelte';
	import WildcardAside from '#lib/components/wildcard/WildcardAside.svelte';
	import { api, call } from '#lib/api/client.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { gatecontrolInfo } from '#lib/gatecontrol.ts';
	import type { ProxySettings } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';

	// "DNS & Zertifikate": the zones of the DNS module (M28) in the main column; the certificates
	// of GateControl (read only, with a link) and the hint which way fits in the side column.
	let settings = $state<ProxySettings | undefined>();
	let uiUrl = $state<string | undefined>();
	const proxyRead = $derived(canAnywhere('proxy:read'));

	useBreadcrumbs(() => [{ label: m.px_title(), href: '/domains' }, { label: m.px_tab_dns() }]);

	async function load() {
		if (!proxyRead) return;
		try {
			settings = await call(api.GET('/proxy/settings'));
			uiUrl = (await gatecontrolInfo())?.uiUrl;
		} catch {
			// The zones work without the certificate part.
		}
	}
	usePolling(load, 30_000);
</script>

<svelte:head><title>{m.px_tab_dns()} · {m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-[18px]">
	<PageHeader
		title={m.px_title()}
		subtitle={meCloud() ? m.cloud_dns_subtitle() : m.px_dns_subtitle()}
	>
		{#snippet actions()}
			{#if session.can('dns:manage') && !meCloud()}
				<a href="/domains/dns/ovh" class="btn btn-secondary">{m.dns_ovh_connect()}</a>
				<a href="/domains/dns/new" class="btn btn-primary">
					<Plus class="size-4" aria-hidden="true" />{m.dns_setup_guided()}
				</a>
			{/if}
		{/snippet}
	</PageHeader>
	<DomainsNav />

	<div class="grid items-start gap-4 {meCloud() ? '' : '@main-xl:grid-cols-[minmax(0,1fr)_410px]'}">
		<div class="flex min-w-0 flex-col gap-4">
			{#if session.can('dns:read')}
				<DnsZonesColumn />
			{:else}
				<p class="card p-5 text-sm text-ink-muted">{m.dns_forbidden()}</p>
			{/if}
		</div>
		{#if !meCloud()}
			<aside class="flex flex-col gap-4" aria-label={m.dns_aside_label()}>
				{#if session.can('dns:read')}<WildcardAside />{/if}
				{#if settings}<CertificatesInfo {settings} {uiUrl} />{/if}
				<DnsWayHint />
			</aside>
		{/if}
	</div>
</div>
