<script lang="ts">
	import { Plus } from '@lucide/svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import DnsWayHint from '#lib/components/dns/DnsWayHint.svelte';
	import DnsZonesColumn from '#lib/components/dns/DnsZonesColumn.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// "DNS & Zertifikate" under Domains (M28). The tabs and the ACME card belong to the
	// proxy and certificate pages (M25/M27): on merge, DnsZonesColumn goes into the main
	// column and DnsWayHint below the AcmeCard in the side column.
	useBreadcrumbs(() => [
		{ label: m.dns_crumb_domains(), href: '/domains' },
		{ label: m.dns_tab_dns() }
	]);

	const tabs = $derived([
		{ href: '/domains', label: m.dns_tab_overview(), current: false },
		{ href: '/domains/dns', label: m.dns_tab_dns(), current: true },
		{ href: '/domains/proxy', label: m.dns_tab_proxy(), current: false }
	]);
</script>

<svelte:head><title>{m.dns_tab_dns()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.dns_domains_title()} subtitle={m.dns_domains_subtitle()}>
		{#snippet actions()}
			{#if session.can('dns:manage')}
				<a href="/domains/dns/new" class="btn btn-primary">
					<Plus class="size-4" aria-hidden="true" />{m.dns_setup_guided()}
				</a>
			{/if}
		{/snippet}
	</PageHeader>

	<nav aria-label={m.dns_tabs_label()} class="flex gap-1 border-b border-line">
		{#each tabs as t (t.href)}
			<a
				href={t.href}
				aria-current={t.current ? 'page' : undefined}
				class="px-3.5 py-2.5 text-sm {t.current
					? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
					: 'font-medium text-ink-muted hover:text-ink'}"
			>
				{t.label}
			</a>
		{/each}
	</nav>

	<div class="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_410px]">
		<DnsZonesColumn />
		<aside class="flex flex-col gap-4" aria-label={m.dns_aside_label()}>
			<DnsWayHint />
		</aside>
	</div>
</div>
