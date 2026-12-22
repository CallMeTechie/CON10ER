<script lang="ts">
	import Spinner from '#lib/components/Spinner.svelte';
	import CloudDnsCard from './CloudDnsCard.svelte';
	import DnsZoneCard from './DnsZoneCard.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import type { DnsZone } from '#lib/dns.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/** Main column of "DNS & Zertifikate": one card per DNS zone (M28). */
	let zones = $state<DnsZone[] | undefined>();
	let failure = $state('');

	async function load() {
		try {
			const list = await call(api.GET('/dns/zones'));
			// Domain order: example.de before apps.example.de.
			const key = (n: string) => n.split('.').reverse().join('.');
			zones = list.sort((a, b) => key(a.name).localeCompare(key(b.name)));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	function changed(z?: DnsZone) {
		if (z && zones) zones = zones.map((x) => (x.id === z.id ? z : x));
		void load();
	}
</script>

<div class="flex min-w-0 flex-col gap-4">
	{#if failure}
		<p class="card p-5 text-sm text-danger-ink">{failure}</p>
	{:else if !zones}
		<div class="card grid place-items-center p-10"><Spinner /></div>
	{:else if zones.length === 0 && meCloud()}
		<CloudDnsCard />
	{:else if zones.length === 0}
		<section class="card flex flex-col items-start gap-3 p-6">
			<h2 class="text-base font-semibold">{m.dns_empty_title()}</h2>
			<p class="text-sm text-ink-muted">{m.dns_empty_text()}</p>
			{#if session.can('dns:manage')}
				<a href="/domains/dns/new" class="btn btn-primary">{m.dns_setup_guided()}</a>
			{/if}
		</section>
	{:else}
		{#each zones as z (z.id)}
			<DnsZoneCard zone={z} onchange={changed} />
		{/each}
	{/if}
</div>
