<script lang="ts">
	import { RefreshCw, Trash2 } from '@lucide/svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import AcmeCard from '#lib/components/domains/AcmeCard.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import DotLabel from '#lib/components/domains/DotLabel.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import {
		daysLeft,
		shortDate,
		type AcmeDnsProvider,
		type DotTone,
		type ProxyCertificate,
		type ProxySettings
	} from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// The zones of the DNS module (M28) take the left column; until then it holds the DNS
	// providers for DNS-01 and the certificates.
	const uid = $props.id();
	let settings = $state<ProxySettings | undefined>();
	let providers = $state<AcmeDnsProvider[]>([]);
	let certs = $state<ProxyCertificate[]>([]);
	let failure = $state('');
	let busy = $state(false);

	const PROVIDERS: Record<string, string[]> = {
		cloudflare: ['CF_DNS_API_TOKEN'],
		hetzner: ['HETZNER_API_KEY'],
		inwx: ['INWX_USERNAME', 'INWX_PASSWORD'],
		ionos: ['IONOS_API_KEY'],
		desec: ['DESEC_TOKEN'],
		rfc2136: ['RFC2136_NAMESERVER', 'RFC2136_TSIG_KEY', 'RFC2136_TSIG_SECRET']
	};
	const NAMES: Record<string, string> = {
		cloudflare: 'Cloudflare',
		hetzner: 'Hetzner DNS',
		inwx: 'INWX',
		ionos: 'IONOS',
		desec: 'deSEC',
		rfc2136: 'RFC 2136'
	};
	let zone = $state('');
	let provider = $state('hetzner');
	let creds = $state<Record<string, string>>({});
	const canManage = $derived(session.can('proxy:manage'));
	const canRenew = (envId: string) => session.canEnv('proxy:manage', envId);

	useBreadcrumbs(() => [{ label: m.px_title(), href: '/domains' }, { label: m.px_tab_dns() }]);

	async function load() {
		try {
			[settings, providers, certs] = await Promise.all([
				call(api.GET('/proxy/settings')),
				call(api.GET('/proxy/dns-providers')),
				call(api.GET('/proxy/certificates'))
			]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 20_000);

	async function addProvider(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		try {
			const body = {
				zone: zone.trim(),
				provider: provider as 'hetzner',
				credentials: Object.fromEntries(
					(PROVIDERS[provider] ?? []).map((k) => [k, (creds[k] ?? '').trim()])
				)
			};
			await call(api.POST('/proxy/dns-providers', { body }));
			toasts.success(m.px_dnsprov_saved({ zone: body.zone }));
			zone = '';
			creds = {};
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function removeProvider(p: AcmeDnsProvider) {
		try {
			await call(
				api.DELETE('/proxy/dns-providers/{providerId}', {
					params: { path: { providerId: p.id } }
				})
			);
			toasts.success(m.px_dnsprov_removed({ zone: p.zone }));
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	async function renew(c: ProxyCertificate) {
		try {
			await call(
				api.POST('/environments/{envId}/proxy/certificates/{name}/renew', {
					params: { path: { envId: c.environmentId, name: c.name } }
				})
			);
			toasts.success(m.px_cert_renew_started({ name: c.name }));
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	function view(c: ProxyCertificate): { tone: DotTone; label: string; detail: string } {
		switch (c.status) {
			case 'valid':
				return {
					tone: 'ok',
					label: m.px_cert_valid(),
					detail: m.px_cert_until({ date: shortDate(c.notAfter) })
				};
			case 'expiring':
				return {
					tone: 'warn',
					label: m.px_cert_expiring({ days: daysLeft(c.notAfter) }),
					detail: c.error ? m.px_cert_renew_failed() : ''
				};
			case 'failed':
				return { tone: 'error', label: m.px_cert_failed(), detail: c.error ?? '' };
			default:
				return { tone: 'neutral', label: m.px_cert_pending(), detail: m.px_cert_pending_detail() };
		}
	}
</script>

<svelte:head><title>{m.px_tab_dns()} · {m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-[18px]">
	<PageHeader title={m.px_title()} subtitle={m.px_dns_subtitle()} />
	<DomainsNav />
	{#if failure}<p class="card p-4 text-sm text-danger-ink" role="alert">{failure}</p>{/if}

	{#if !settings}
		{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
	{:else}
		<div class="grid items-start gap-4 xl:grid-cols-[minmax(0,1.4fr)_minmax(300px,1fr)]">
			<div class="flex min-w-0 flex-col gap-4">
				<section class="card flex flex-col gap-3 rounded-xl p-5" aria-labelledby="{uid}-prov">
					<h2 id="{uid}-prov" class="font-display text-base font-bold">{m.px_dnsprov_title()}</h2>
					<p class="text-[13px] leading-relaxed text-ink-muted">{m.px_dns_placeholder_body()}</p>
					{#each providers as p (p.id)}
						<div
							class="flex items-center justify-between gap-3 rounded-lg border border-line px-3 py-2 text-[13px]"
						>
							<span class="flex flex-col">
								<b class="font-mono">{p.zone}</b>
								<span class="text-xs text-ink-muted">
									{NAMES[p.provider] ?? p.provider} · {m.px_dnsprov_stored({
										vars: p.variables.join(', ')
									})}
								</span>
							</span>
							{#if canManage}
								<button
									type="button"
									class="btn-ghost grid size-8 place-items-center rounded-md text-danger-ink"
									aria-label={m.px_dnsprov_remove({ zone: p.zone })}
									title={m.px_dnsprov_remove({ zone: p.zone })}
									onclick={() => removeProvider(p)}
								>
									<Trash2 class="size-4" aria-hidden="true" />
								</button>
							{/if}
						</div>
					{:else}
						<p class="text-[13px] text-ink-muted">{m.px_dnsprov_empty()}</p>
					{/each}
					{#if canManage}
						<form class="flex flex-col gap-3 border-t border-line-soft pt-3" onsubmit={addProvider}>
							<div class="grid gap-3 sm:grid-cols-2">
								<label class="flex flex-col gap-1.5">
									<span class="text-xs font-semibold text-ink-muted">{m.px_dnsprov_zone()}</span>
									<input
										class="input font-mono text-[13px]"
										bind:value={zone}
										placeholder="example.de"
									/>
								</label>
								<label class="flex flex-col gap-1.5">
									<span class="text-xs font-semibold text-ink-muted">
										{m.px_dnsprov_provider()}
									</span>
									<select class="input" bind:value={provider}>
										{#each Object.keys(PROVIDERS) as p (p)}
											<option value={p}>{NAMES[p]}</option>
										{/each}
									</select>
								</label>
							</div>
							<div class="grid gap-3 sm:grid-cols-2">
								{#each PROVIDERS[provider] as v (v)}
									<label class="flex flex-col gap-1.5">
										<span class="font-mono text-xs font-semibold text-ink-muted">{v}</span>
										<input
											class="input"
											type={/TOKEN|KEY|PASSWORD|SECRET/.test(v) && v !== 'RFC2136_TSIG_KEY'
												? 'password'
												: 'text'}
											autocomplete="off"
											bind:value={creds[v]}
										/>
									</label>
								{/each}
							</div>
							<button type="submit" class="btn btn-secondary btn-sm self-start" disabled={busy}>
								{m.px_dnsprov_add()}
							</button>
						</form>
					{/if}
				</section>

				<section class="card overflow-x-auto rounded-xl" aria-labelledby="{uid}-certs">
					<h2 id="{uid}-certs" class="px-5 pt-4 pb-2 font-display text-base font-bold">
						{m.px_certs_title()}
					</h2>
					<table class="data-table">
						<caption class="sr-only">{m.px_certs_caption()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.px_col_hostname()}</th>
								<th scope="col">{m.px_col_cert()}</th>
								<th scope="col">{m.px_col_host()}</th>
								<th scope="col"><span class="sr-only">{m.px_cert_renew()}</span></th>
							</tr>
						</thead>
						<tbody>
							{#each certs as c (c.environmentId + c.name)}
								{@const v = view(c)}
								<tr>
									<td>
										<span class="font-mono text-[13px] break-all">{c.name}</span>
										{#if c.challenge}<span class="ml-1 text-xs text-ink-muted">
												{c.challenge === 'dns01' ? 'DNS-01' : 'HTTP-01'}
											</span>{/if}
									</td>
									<td><DotLabel tone={v.tone} label={v.label} detail={v.detail} /></td>
									<td class="text-[13px]">{c.environmentName}</td>
									<td class="w-12 text-right">
										{#if canRenew(c.environmentId)}
											<button
												type="button"
												class="btn-ghost grid size-8 place-items-center rounded-md"
												aria-label={m.px_cert_renew_label({ name: c.name })}
												title={m.px_cert_renew()}
												onclick={() => renew(c)}
											>
												<RefreshCw class="size-4" aria-hidden="true" />
											</button>
										{/if}
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="4" class="py-6 text-center text-ink-muted">{m.px_certs_empty()}</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</section>
			</div>
			<div class="flex flex-col gap-4">
				<AcmeCard bind:settings />
				<section class="card flex flex-col gap-2.5 rounded-xl p-[18px]">
					<a href="/handbook/domains/zertifikate" class="text-[13px] font-semibold text-brand-blue">
						{m.px_handbook_link()}
					</a>
				</section>
			</div>
		</div>
	{/if}
</div>
