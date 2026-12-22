<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { getLocale, m } from '#lib/i18n.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { toneDot, toneText, type Tone } from '#lib/wildcards.ts';

	/** Whether the DNS record and the wildcard certificate of the app domain are in place. */
	let { domain }: { domain: string } = $props();
	let d = $state<components['schemas']['CloudAppDomain'] | undefined>();
	let failure = $state('');
	let busy = $state(false);

	async function load() {
		busy = true;
		try {
			d = await call(api.GET('/cloud/app-domain'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
	$effect(() => {
		if (domain) void load();
	});

	async function applyDns() {
		if (!d?.zone) return;
		busy = true;
		try {
			await call(
				api.POST('/dns/zones/{zoneId}/wildcard-apply', {
					params: { path: { zoneId: d.zone.id } }
				})
			);
			toasts.success(m.dns_apply_done());
		} catch (err) {
			toasts.error(errorMessage(err));
		}
		await load();
	}

	const dns = $derived.by((): { tone: Tone; text: string } => {
		if (!d) return { tone: 'muted', text: '' };
		const expected = d.dns.expected.join(', ') || m.cloud_ad_no_ip();
		const found = d.dns.found.join(', ');
		switch (d.dns.state) {
			case 'ok':
				return { tone: 'ok', text: m.cloud_ad_dns_ok({ found }) };
			case 'missing':
				return { tone: 'error', text: m.cloud_ad_dns_missing({ expected }) };
			case 'different':
				return { tone: 'error', text: m.cloud_ad_dns_different({ found, expected }) };
			default:
				return { tone: 'warn', text: m.cloud_ad_dns_unknown() };
		}
	});
	const cert = $derived.by((): { tone: Tone; text: string } => {
		const c = d?.certificate;
		const date = c?.notAfter
			? new Date(c.notAfter).toLocaleDateString(getLocale() === 'en' ? 'en-GB' : 'de-DE')
			: '';
		switch (c?.state) {
			case 'valid':
				return { tone: 'ok', text: m.cloud_ad_cert_valid({ date }) };
			case 'expiring':
				return { tone: 'warn', text: m.cloud_ad_cert_expiring({ date }) };
			case 'setup':
				return { tone: 'info', text: m.wc_state_setup() };
			case 'pending':
				return { tone: 'info', text: m.wc_state_pending() };
			case 'failed':
				return { tone: 'error', text: m.wc_state_failed() };
			default:
				return { tone: 'error', text: m.cloud_ad_cert_none() };
		}
	});
	const dnsHref = $derived(
		'/domains/dns/new?way=wildcard' +
			(d?.zone && d.zone.name === d.domain
				? `&zone=${d.zone.id}`
				: `&domain=${encodeURIComponent(d?.domain ?? '')}`)
	);
</script>

{#snippet row(label: string, s: { tone: Tone; text: string }, detail: string | undefined)}
	<span class="flex min-w-0 flex-1 flex-col text-[13px]">
		<b class="flex items-center gap-1.5">
			<span class="size-[7px] flex-none rounded-full {toneDot[s.tone]}" aria-hidden="true"
			></span>{label}
		</b>
		<span class="break-words {toneText[s.tone]}">{s.text}</span>
		{#if detail}<span class="text-xs break-words text-ink-muted">{detail}</span>{/if}
	</span>
{/snippet}

<div class="flex flex-col gap-3 rounded-[10px] border border-line p-3" aria-live="polite">
	<div class="flex items-center justify-between gap-2">
		<b class="text-[13px]">{m.cloud_ad_title()}</b>
		<button
			type="button"
			class="text-xs font-semibold text-brand-blue"
			disabled={busy}
			onclick={load}
		>
			{m.cloud_ad_recheck()}
		</button>
	</div>
	{#if failure}
		<Notice kind="error" title={m.cloud_ad_failed()}>{failure}</Notice>
	{:else if !d}
		<Spinner label={m.common_loading()} />
	{:else}
		<div class="flex items-center gap-3 max-sm:flex-wrap">
			{@render row(`${m.cloud_ad_dns()} *.${d.domain}`, dns, undefined)}
			{#if d.ownTenant && d.dns.state !== 'ok'}
				{#if d.zone?.canApply}
					<button
						type="button"
						class="btn btn-secondary btn-sm text-ink"
						disabled={busy}
						onclick={applyDns}
					>
						{m.dns_apply_api()}
					</button>
				{:else}
					<a
						href={dnsHref}
						class="btn btn-secondary btn-sm text-ink"
						aria-label={m.cloud_ad_setup_dns({ domain: d.domain })}
					>
						{m.cloud_ad_setup()}
					</a>
				{/if}
			{/if}
		</div>
		<div class="flex items-center gap-3 border-t border-line-soft pt-3 max-sm:flex-wrap">
			{@render row(m.cloud_ad_cert(), cert, d.certificate.message)}
			{#if d.ownTenant}
				<a
					href={`/domains/dns/wildcard?domain=${encodeURIComponent(d.domain)}`}
					class="btn btn-sm {d.certificate.state === 'none'
						? 'btn-primary'
						: 'btn-secondary text-ink'}"
					aria-label={d.certificate.state === 'none'
						? m.cloud_ad_setup_cert({ domain: d.domain })
						: undefined}
				>
					{d.certificate.state === 'none' ? m.cloud_ad_setup() : m.cloud_ad_show()}
				</a>
			{/if}
		</div>
		{#if !d.ownTenant}<p class="text-xs text-ink-muted">{m.cloud_ad_other_tenant()}</p>{/if}
	{/if}
</div>
