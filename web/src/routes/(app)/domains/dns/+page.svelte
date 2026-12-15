<script lang="ts">
	import { Plus } from '@lucide/svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import CertificatesCard from '#lib/components/domains/CertificatesCard.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import DnsWayHint from '#lib/components/dns/DnsWayHint.svelte';
	import DnsZonesColumn from '#lib/components/dns/DnsZonesColumn.svelte';
	import { api, call } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import type { ProxyCertificate, ProxySettings } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';

	// "DNS & Zertifikate": the zones of the DNS module (M28) in the main column, below them
	// the certificates GateControl holds; its ACME account (M27, read only) and the hint which
	// way fits in the side column.
	let settings = $state<ProxySettings | undefined>();
	let certs = $state<ProxyCertificate[]>([]);
	const proxyRead = $derived(canAnywhere('proxy:read'));

	useBreadcrumbs(() => [{ label: m.px_title(), href: '/domains' }, { label: m.px_tab_dns() }]);

	async function load() {
		if (!proxyRead) return;
		try {
			[settings, certs] = await Promise.all([
				call(api.GET('/proxy/settings')),
				call(api.GET('/proxy/certificates'))
			]);
		} catch {
			// The zones work without the certificate part.
		}
	}
	const refresh = usePolling(load, 30_000);
</script>

<svelte:head><title>{m.px_tab_dns()} · {m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-[18px]">
	<PageHeader title={m.px_title()} subtitle={m.px_dns_subtitle()}>
		{#snippet actions()}
			{#if session.can('dns:manage')}
				<a href="/domains/dns/new" class="btn btn-primary">
					<Plus class="size-4" aria-hidden="true" />{m.dns_setup_guided()}
				</a>
			{/if}
		{/snippet}
	</PageHeader>
	<DomainsNav />

	<div class="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_410px]">
		<div class="flex min-w-0 flex-col gap-4">
			{#if session.can('dns:read')}
				<DnsZonesColumn />
			{:else}
				<p class="card p-5 text-sm text-ink-muted">{m.dns_forbidden()}</p>
			{/if}
			{#if certs.length}<CertificatesCard {certs} onchange={refresh} />{/if}
		</div>
		<aside class="flex flex-col gap-4" aria-label={m.dns_aside_label()}>
			{#if settings}
				<section class="card flex flex-col gap-2 rounded-xl p-5">
					<h2 class="font-display text-base font-bold">{m.gcb_certs_title()}</h2>
					<p class="text-sm text-ink-muted">{m.gcb_certs_text()}</p>
					{#if settings.acme}
						<p class="text-sm">{m.gcb_certs_account({ email: settings.acme.email || '–' })}</p>
					{/if}
				</section>
			{/if}
			<DnsWayHint />
		</aside>
	</div>
</div>
