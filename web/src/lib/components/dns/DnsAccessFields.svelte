<script lang="ts">
	import { untrack } from 'svelte';
	import { ExternalLink } from '@lucide/svelte';
	import { plainField, secretField } from '#lib/autofill.ts';
	import { providerLabel, type DnsProvider } from '#lib/dns.ts';
	import { m } from '#lib/i18n.ts';
	import { OVH_REGIONS, ovhToken, ovhTokenUrl, type OvhRegion } from '#lib/ovh.ts';

	/**
	 * API access of a DNS provider: one token, or for OVH region and three keys with the link to
	 * the page that creates them for exactly this zone. `value` is what the server stores, ''
	 * while something is missing.
	 */
	let {
		provider,
		zone,
		value = $bindable(''),
		stored = false,
		disabled = false,
		placeholder = ''
	}: {
		provider: DnsProvider | undefined;
		zone: string;
		value?: string;
		stored?: boolean;
		disabled?: boolean;
		placeholder?: string;
	} = $props();
	const id = $props.id();

	let region = $state<OvhRegion>('eu');
	let key = $state('');
	let secret = $state('');
	let consumer = $state('');
	let last = '';

	const ovh = $derived(provider === 'ovh');
	const link = $derived(ovhTokenUrl(region, zone));
	function changed() {
		value = last = ovhToken(region, key, secret, consumer);
	}
	// Emptied from outside after saving: the keys go too.
	$effect(() => {
		if (value === '' && last !== '') last = key = secret = consumer = '';
	});
	// An access belongs to one provider.
	let shown = untrack(() => provider);
	$effect(() => {
		if (provider === shown) return;
		shown = provider;
		value = last = key = secret = consumer = '';
	});
	const regions: Record<OvhRegion, () => string> = {
		eu: m.dns_ovh_region_eu,
		ca: m.dns_ovh_region_ca,
		us: m.dns_ovh_region_us
	};
</script>

{#if ovh}
	<div class="flex min-w-0 flex-col gap-3">
		<label class="flex flex-col gap-1 text-xs font-semibold text-ink-muted">
			{m.dns_ovh_region()}
			<select
				class="input text-[13px] font-normal text-ink"
				bind:value={region}
				onchange={changed}
				{disabled}
			>
				{#each OVH_REGIONS as r (r)}<option value={r}>{regions[r]()}</option>{/each}
			</select>
		</label>
		<div class="flex flex-col gap-2 rounded-[10px] bg-brand-light p-3 text-[13px]">
			<b>{m.dns_ovh_steps()}</b>
			<ol class="flex list-decimal flex-col gap-1.5 pl-5">
				<li>
					{m.dns_ovh_step1({ zone: zone || 'example.de' })}
					{#if link}
						<a
							href={link}
							target="_blank"
							rel="noopener noreferrer"
							class="inline-flex items-center gap-1 font-semibold text-brand-blue"
						>
							{m.dns_ovh_open()}<ExternalLink class="size-3.5" aria-hidden="true" />
						</a>
					{/if}
				</li>
				<li>{m.dns_ovh_step2()}</li>
				<li>{m.dns_ovh_step3()}</li>
			</ol>
		</div>
		<label class="flex flex-col gap-1 text-xs font-semibold text-ink-muted">
			{m.dns_ovh_app_key()}
			<input
				class="input font-mono text-[13px] font-normal text-ink"
				placeholder={stored ? m.dns_access_kept() : ''}
				bind:value={key}
				oninput={changed}
				{disabled}
				{...plainField('dns-ovh-application')}
			/>
		</label>
		<label class="flex flex-col gap-1 text-xs font-semibold text-ink-muted">
			{m.dns_ovh_app_secret()}
			<input
				class="input font-mono text-[13px] font-normal text-ink"
				placeholder={stored ? m.dns_access_kept() : ''}
				bind:value={secret}
				oninput={changed}
				{disabled}
				{...secretField('dns-ovh-secret')}
			/>
		</label>
		<label class="flex flex-col gap-1 text-xs font-semibold text-ink-muted">
			{m.dns_ovh_consumer_key()}
			<input
				class="input font-mono text-[13px] font-normal text-ink"
				placeholder={stored ? m.dns_access_kept() : ''}
				bind:value={consumer}
				oninput={changed}
				{disabled}
				{...secretField('dns-ovh-consumer')}
			/>
		</label>
	</div>
{:else}
	<div class="flex min-w-0 flex-col gap-1.5">
		<label class="text-xs font-semibold text-ink-muted" for="{id}-t">
			{m.dns_token_for({ provider: providerLabel(provider) })}
		</label>
		<input
			id="{id}-t"
			class="input h-[42px]"
			placeholder={stored
				? '••••••••••••••••••••••••'
				: provider === 'inwx'
					? m.dns_token_inwx()
					: placeholder}
			bind:value
			{disabled}
			{...secretField('dns-api-token')}
		/>
	</div>
{/if}
