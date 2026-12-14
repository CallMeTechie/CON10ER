<script lang="ts">
	import { page } from '$app/state';
	import DnsWildcardWizard from '#lib/components/dns/DnsWildcardWizard.svelte';
	import DnsWizard from '#lib/components/dns/DnsWizard.svelte';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Guided DNS setup (M28): CON10ER as DNS server (6 steps) or ?way=wildcard.
	const wildcard = $derived(page.url.searchParams.get('way') === 'wildcard');

	useBreadcrumbs(() => [
		{ label: m.dns_crumb_domains(), href: '/domains' },
		{ label: m.dns_tab_dns(), href: '/domains/dns' },
		{ label: m.dns_crumb_setup() }
	]);
</script>

<svelte:head><title>{m.dns_wizard_title()} · CON10ER</title></svelte:head>

{#if wildcard}
	<DnsWildcardWizard />
{:else}
	<DnsWizard />
{/if}
