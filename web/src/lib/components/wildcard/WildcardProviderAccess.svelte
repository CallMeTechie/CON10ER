<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
	import DnsAccessFields from '#lib/components/dns/DnsAccessFields.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		PROVIDERS,
		detectProvider,
		hasApi,
		patchZone,
		providerLabel,
		type DnsProvider,
		type DnsZone
	} from '#lib/dns.ts';
	import { m } from '#lib/i18n.ts';
	import { inZone, normDomain, providerZoneOf } from '#lib/wildcards.ts';

	/**
	 * Step 1 of "at the provider via API": the access of the zone at the provider. The zone is
	 * created here when there is none yet; `onready` runs once the provider accepted the access.
	 */
	let {
		domain,
		zones,
		canEdit,
		onready
	}: {
		domain: string;
		zones: DnsZone[];
		canEdit: boolean;
		onready: (zone: DnsZone) => Promise<void>;
	} = $props();
	const id = $props.id();

	const existing = $derived(providerZoneOf(domain, zones));
	let zoneName = $state('');
	let provider = $state<DnsProvider | undefined>();
	let token = $state('');
	let editing = $state(false);
	let busy = $state(false);
	let failure = $state('');
	let shownFor = '';

	$effect(() => {
		const key = `${domain}/${existing?.id ?? ''}`;
		if (key === shownFor) return;
		shownFor = key;
		zoneName = existing?.name ?? domain;
		provider = hasApi(existing?.provider) ? existing?.provider : undefined;
		token = '';
		editing = false;
		if (!provider) void detect();
	});

	async function detect() {
		const d = domain;
		const found = await detectProvider(d);
		if (d === domain && !provider && hasApi(found?.provider)) provider = found?.provider;
	}

	const ready = $derived(!!existing?.hasToken && hasApi(existing.provider) && !editing);
	const kept = $derived(!!existing?.hasToken && existing.provider === provider);
	const name = $derived(normDomain(zoneName));
	const valid = $derived(!!provider && inZone(domain, name) && (!!token.trim() || kept));

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!valid || busy) return;
		busy = true;
		failure = '';
		try {
			const secret = token.trim() || undefined;
			let z = zones.find((x) => x.name === name);
			z =
				z && z.mode === 'provider'
					? await patchZone(z.id, { provider, token: secret })
					: await call(
							api.POST('/dns/zones', {
								body: { name, mode: 'provider', provider, token: secret }
							})
						);
			token = '';
			const r = await call(
				api.POST('/dns/zones/{zoneId}/token-check', { params: { path: { zoneId: z.id } } })
			);
			if (r.ok) editing = false;
			else failure = r.message;
			await onready({ ...z, tokenOk: r.ok });
			if (!r.ok) editing = true;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<div class="flex flex-col gap-2">
	<b class="text-sm">{m.wc_step1_api()}</b>
	{#if existing && ready}
		<div
			class="flex flex-wrap items-center justify-between gap-2 rounded-[10px] border border-line px-3 py-2.5 text-[13px]"
		>
			<span class="min-w-0 break-words">
				<span class="font-mono text-[12.5px]">{existing.name}</span> · {providerLabel(
					existing.provider
				)}
				<span
					class="block text-xs {existing.tokenOk
						? 'text-success-ink'
						: existing.tokenCheckedAt
							? 'text-danger-ink'
							: 'text-ink-muted'}"
				>
					{existing.tokenOk
						? `${m.wc_api_ok()} · ${existing.tokenInfo ?? ''}`
						: existing.tokenCheckedAt
							? existing.tokenInfo
							: m.wc_api_unchecked()}
				</span>
			</span>
			{#if canEdit}
				<button
					type="button"
					class="btn btn-neutral btn-sm h-[30px]"
					onclick={() => (editing = true)}
				>
					{m.wc_api_change()}
				</button>
			{/if}
		</div>
	{:else}
		<form class="flex flex-col gap-3 rounded-[10px] border border-line p-3" onsubmit={save}>
			{#if !existing}
				<label class="flex flex-col gap-1 text-xs font-semibold text-ink-muted" for="{id}-z">
					{m.wc_api_zone()}
					<input
						id="{id}-z"
						class="input font-mono text-[13px] font-normal text-ink"
						autocomplete="off"
						spellcheck="false"
						bind:value={zoneName}
						disabled={!canEdit}
					/>
					<span class="font-normal {inZone(domain, name) ? '' : 'text-danger-ink'}">
						{inZone(domain, name) ? m.wc_api_zone_hint() : m.wc_api_zone_bad({ domain })}
					</span>
				</label>
			{/if}
			<div class="flex flex-wrap gap-2" role="group" aria-label={m.dns_provider_label()}>
				{#each PROVIDERS.filter((p) => p.api) as p (p.id)}
					<button
						type="button"
						aria-pressed={provider === p.id}
						disabled={!canEdit || busy}
						class="h-9 rounded-lg px-3 text-[13px] {provider === p.id
							? 'border-2 border-brand-blue bg-select font-semibold text-brand-blue'
							: 'border border-line bg-white'}"
						onclick={() => (provider = p.id)}
					>
						{providerLabel(p.id)}
					</button>
				{/each}
			</div>
			{#if provider}
				<DnsAccessFields
					{provider}
					zone={name}
					stored={kept}
					disabled={!canEdit}
					bind:value={token}
				/>
				<p class="text-xs text-ink-muted">
					{m.wc_api_stored()}
					{#if kept}{m.wc_api_keep_hint()}{/if}
				</p>
			{:else}
				<p class="text-xs text-ink-muted">{m.wc_api_other()}</p>
			{/if}
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			{#if canEdit}
				<div class="flex flex-wrap gap-2">
					<button type="submit" class="btn btn-primary h-9 text-[13px]" disabled={!valid || busy}>
						{m.wc_api_save()}
					</button>
					{#if editing}
						<button
							type="button"
							class="btn btn-neutral h-9 text-[13px]"
							disabled={busy}
							onclick={() => {
								editing = false;
								failure = '';
								token = '';
								provider = existing?.provider;
							}}
						>
							{m.common_cancel()}
						</button>
					{/if}
				</div>
			{/if}
		</form>
	{/if}
</div>
