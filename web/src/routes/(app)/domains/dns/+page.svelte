<script lang="ts">
	import { Plus } from '@lucide/svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import AcmeCard from '#lib/components/domains/AcmeCard.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import DnsWayHint from '#lib/components/dns/DnsWayHint.svelte';
	import DnsZonesColumn from '#lib/components/dns/DnsZonesColumn.svelte';
	import { api, call } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { m } from '#lib/i18n.ts';
	import type { ProxySettings } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';

	// "DNS & Zertifikate": the zones of the DNS module (M28) in the main column, the ACME
	// account of the proxies (M27) and the hint which way fits in the side column.
	let settings = $state<ProxySettings | undefined>();

	useBreadcrumbs(() => [{ label: m.px_title(), href: '/domains' }, { label: m.px_tab_dns() }]);

	$effect(() => {
		if (!canAnywhere('proxy:read')) return;
		call(api.GET('/proxy/settings')).then(
			(s) => (settings = s),
			() => (settings = undefined)
		);
	});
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
		{#if session.can('dns:read')}
			<DnsZonesColumn />
		{:else}
			<p class="card p-5 text-sm text-ink-muted">{m.dns_forbidden()}</p>
		{/if}
		<aside class="flex flex-col gap-4" aria-label={m.dns_aside_label()}>
			{#if settings}<AcmeCard bind:settings />{/if}
			<DnsWayHint />
		</aside>
	</div>
</div>
