<script lang="ts">
	import PageHeader from '#lib/components/PageHeader.svelte';
	import OvhConnect from '#lib/components/dns/OvhConnect.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// One service account of OVH for several zones: enter it once, choose the zones.
	useBreadcrumbs(() => [
		{ label: m.dns_crumb_domains(), href: '/domains' },
		{ label: m.dns_tab_dns(), href: '/domains/dns' },
		{ label: m.dns_ovh_connect() }
	]);
</script>

<svelte:head><title>{m.dns_ovh_connect()} · CON10ER</title></svelte:head>

<div class="flex max-w-[760px] flex-col gap-[18px]">
	<PageHeader title={m.dns_ovh_connect()} subtitle={m.dns_ovh_connect_sub()} />
	<OvhConnect />
</div>
