<script lang="ts">
	import { secretField } from '#lib/autofill.ts';
	import { Check, LoaderCircle } from '@lucide/svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import HelpButton from '#lib/components/HelpButton.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import DnsHelpAside from './DnsHelpAside.svelte';
	import DnsRich from './DnsRich.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { handbookHref } from '#lib/handbook.ts';
	import {
		PROVIDERS,
		hasApi,
		loadZone,
		patchZone,
		providerFromLabel,
		providerLabel,
		runCheck,
		type DnsProvider,
		type DnsZone,
		type DnsZoneCheck
	} from '#lib/dns.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/** Guided setup of a zone with a wildcard record at the own DNS provider (M28). */

	const zoneId = $derived(page.url.searchParams.get('zone') ?? '');

	let zone = $state<DnsZone | undefined>();
	let domain = $state('');
	let detected = $state<{ host: string; provider?: DnsProvider } | undefined>();
	let provider = $state<DnsProvider | undefined>();
	let token = $state('');
	let editToken = $state(false);
	let check = $state<DnsZoneCheck | undefined>();
	let busy = $state(false);
	let checking = $state(false);

	$effect(() => {
		const id = zoneId;
		if (!id) return;
		void loadZone(id)
			.then((z) => {
				zone = z;
				domain = z.name;
				provider = z.provider;
				check = z.lastChecks['wildcard'];
				void detect();
			})
			.catch((err) => toasts.error(errorMessage(err)));
	});

	/** Which provider answers for the domain (from its NS records). */
	async function detect() {
		const d = domain.trim().toLowerCase();
		if (!d.includes('.')) return;
		try {
			const r = await call(api.POST('/dns/lookups', { body: { name: d, type: 'NS' } }));
			const host = r.rows[0]?.cells.find((c) => c.values?.length)?.values?.[0];
			if (host) {
				const p = providerFromLabel(host);
				detected = { host: host.replace(/\.$/, ''), provider: p };
				if (!provider && p) provider = p;
			}
		} catch {
			detected = undefined;
		}
	}

	async function choose(p: DnsProvider) {
		provider = p;
		const d = domain.trim().toLowerCase();
		if (!d) return;
		busy = true;
		try {
			if (zone && zone.name === d) {
				zone = await patchZone(zone.id, { provider: p });
			} else {
				zone = await call(
					api.POST('/dns/zones', { body: { name: d, mode: 'provider', provider: p } })
				);
				const url = new URL(page.url.href);
				url.searchParams.set('zone', zone.id);
				void goto(url.pathname + url.search, { replace: true });
			}
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function saveToken() {
		if (!zone) return;
		busy = true;
		try {
			if (token.trim()) zone = await patchZone(zone.id, { token: token.trim() });
			token = '';
			const r = await call(
				api.POST('/dns/zones/{zoneId}/token-check', { params: { path: { zoneId: zone.id } } })
			);
			zone = await loadZone(zone.id);
			editToken = !r.ok;
			if (!r.ok) toasts.error(r.message);
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function runWildcard() {
		if (!zone) return;
		checking = true;
		try {
			check = await runCheck(zone.id, 'wildcard');
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			checking = false;
		}
	}

	// Check every 15 s while the zone is set up.
	$effect(() => {
		const id = zone?.id;
		if (!id) return;
		void runWildcard();
		const t = setInterval(() => {
			if (!document.hidden && !checking) void runWildcard();
		}, 15000);
		return () => clearInterval(t);
	});

	async function applyApi() {
		if (!zone) return;
		busy = true;
		try {
			await call(
				api.POST('/dns/zones/{zoneId}/wildcard-apply', { params: { path: { zoneId: zone.id } } })
			);
			toasts.success(m.dns_apply_done());
			await runWildcard();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function finish() {
		if (!zone) return;
		busy = true;
		try {
			await patchZone(zone.id, { state: 'active' });
			toasts.success(m.dns_finished_toast({ zone: zone.name }));
			void goto('/domains/dns');
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const withApi = $derived(hasApi(provider));
	const tokenDone = $derived(!!zone?.hasToken && !!zone?.tokenOk);
	const random = $derived(check?.items.find((i) => i.id === 'random'));
	const authLabel = $derived(check?.servers.find((s) => !s.recursive)?.label ?? '');
	const stage = $derived(!zone ? 1 : withApi && !tokenDone ? 2 : check?.ok ? 4 : 3);
	const help = $derived({
		text: m.dns_hw_text({ domain: domain || 'example.de' }),
		bullets: [m.dns_hw_b1(), m.dns_hw_b2()],
		q: m.dns_qw(),
		a: withApi ? m.dns_aw_api({ provider: providerLabel(provider) }) : m.dns_aw_manual()
	});

	function badge(done: boolean, current: boolean, n: number) {
		return { done, current, n };
	}
</script>

{#snippet marker(b: { done: boolean; current: boolean; n: number })}
	<span
		class="mt-3 grid size-[30px] flex-none place-items-center rounded-full text-[13px] font-bold {b.done
			? 'bg-chip-ok text-success-ink'
			: b.current
				? 'bg-brand-blue text-white'
				: 'bg-[#f1f3f7] text-ink-muted'}"
	>
		{#if b.done}<Check class="size-4" strokeWidth={3} aria-hidden="true" /><span class="sr-only">
				{m.dns_step_done()}
			</span>{:else}{b.n}{/if}
	</span>
{/snippet}

{#snippet status(done: boolean, running = false)}
	<span
		class="flex items-center gap-1.5 text-xs font-semibold {done
			? 'text-success-ink'
			: running
				? 'text-brand-blue'
				: 'text-ink-muted'}"
	>
		<span
			class="size-[7px] rounded-full {done
				? 'bg-dot-ok'
				: running
					? 'bg-brand-blue'
					: 'bg-dot-neutral'}"
			aria-hidden="true"
		></span>{done ? m.dns_done() : running ? m.dns_running() : m.dns_next_up()}
	</span>
{/snippet}

<div class="flex flex-col gap-[18px]">
	<div class="flex flex-wrap items-end justify-between gap-4">
		<div>
			<h1 class="font-display text-[28px] leading-tight font-bold">{m.dns_ww_title()}</h1>
			<p class="mt-1.5 text-sm text-ink-muted">
				{zone
					? m.dns_ww_subtitle({ zone: zone.name, provider: providerLabel(zone.provider) })
					: m.dns_wizard_subtitle()}
			</p>
		</div>
		<a href="/domains/dns/new" class="self-center text-sm font-semibold text-brand-blue">
			{m.dns_other_way()}
		</a>
	</div>

	<div class="grid items-start gap-4 @main-lg:grid-cols-[minmax(0,1fr)_330px]">
		<div class="flex min-w-0 flex-col gap-3.5">
			<div class="flex gap-4">
				{@render marker(badge(stage > 1, stage === 1, 1))}
				<section class="card flex flex-1 flex-col gap-3 px-[18px] py-4" aria-labelledby="ww1">
					<div class="flex items-center justify-between gap-2">
						<h2 id="ww1" class="flex items-center gap-2 font-display text-lg font-bold">
							{m.dns_ww1_title()}<HelpButton id="dns.wildcard.provider" label={m.dns_ww1_title()} />
						</h2>
						{@render status(stage > 1)}
					</div>
					{#if !zone}
						<!-- Once the zone exists its name is in the page subtitle. -->
						<label class="flex flex-col gap-1.5 text-[13px] font-semibold">
							{m.dns_domain_label()}<input
								class="input h-10 font-mono"
								placeholder="example.de"
								bind:value={domain}
								onblur={detect}
							/>
						</label>
					{/if}
					<div class="flex flex-wrap gap-2" role="group" aria-label={m.dns_provider_label()}>
						{#each PROVIDERS as p (p.id)}
							<button
								type="button"
								aria-pressed={provider === p.id}
								disabled={busy || !domain.trim()}
								class="h-10 rounded-lg px-3 text-sm {provider === p.id
									? 'border-2 border-brand-blue bg-select font-semibold text-brand-blue'
									: 'border border-line bg-white'}"
								onclick={() => choose(p.id)}
							>
								{p.id === 'other' ? m.dns_provider_other_noapi() : providerLabel(p.id)}
							</button>
						{/each}
					</div>
					{#if detected}
						<p class="text-xs text-ink-muted">
							{m.dns_detected({ domain: domain.trim(), host: detected.host })}
						</p>
					{/if}
				</section>
			</div>

			{#if withApi}
				<div class="flex gap-4">
					{@render marker(badge(tokenDone, stage === 2, 2))}
					<section class="card flex flex-1 flex-col gap-2.5 px-[18px] py-4" aria-labelledby="ww2">
						<div class="flex items-center justify-between gap-2">
							<h2 id="ww2" class="flex items-center gap-2 font-display text-lg font-bold">
								{m.dns_ww2_title()}<HelpButton id="dns.wildcard.token" label={m.dns_ww2_title()} />
							</h2>
							{@render status(tokenDone)}
						</div>
						<label class="text-xs font-semibold text-ink-muted" for="ww-token">
							{m.dns_token_for({ provider: providerLabel(provider) })}
						</label>
						<div class="flex gap-2">
							<input
								id="ww-token"
								class="input h-[42px] {zone?.hasToken ? 'placeholder:text-ink' : ''}"
								disabled={!zone || (tokenDone && !editToken)}
								placeholder={zone?.hasToken
									? '••••••••••••••••••••••••'
									: provider === 'inwx'
										? m.dns_token_inwx()
										: ''}
								bind:value={token}
								{...secretField('dns-api-token')}
							/>
							{#if tokenDone && !editToken}
								<button
									type="button"
									class="btn btn-secondary h-[42px] text-ink"
									onclick={() => (editToken = true)}
								>
									{m.dns_change()}
								</button>
							{:else}
								<button
									type="button"
									class="btn btn-secondary h-[42px]"
									disabled={!zone || busy || (!token && !zone?.hasToken)}
									onclick={saveToken}
								>
									{m.dns_token_check()}
								</button>
							{/if}
						</div>
						<p class="text-xs text-ink-muted">
							{#if tokenDone}
								<span class="mr-1 inline-flex items-center gap-1.5 font-semibold text-success-ink">
									<span class="size-[7px] rounded-full bg-dot-ok" aria-hidden="true"
									></span>{m.dns_token_valid_short()}
								</span>
								{m.dns_token_use({ info: zone?.tokenInfo ?? '' })} ·
							{:else if zone?.hasToken && zone.tokenCheckedAt}
								<span class="text-danger-ink">{zone.tokenInfo}</span> ·
							{/if}
							<a
								href={handbookHref(`dns/wildcard#${provider === 'other' ? 'andere' : provider}`)}
								class="font-semibold text-brand-blue"
							>
								{m.dns_token_where()}
							</a>
						</p>
					</section>
				</div>
			{/if}

			<div class="flex gap-4">
				{@render marker(badge(!!check?.ok, stage === 3, withApi ? 3 : 2))}
				<section
					class="card flex flex-1 flex-col gap-3 px-[18px] py-4 {stage === 3
						? 'border-2 border-brand-blue'
						: ''}"
					aria-labelledby="ww3"
				>
					<div class="flex items-center justify-between gap-2">
						<h2 id="ww3" class="flex items-center gap-2 font-display text-lg font-bold">
							{m.dns_ww3_title()}<HelpButton id="dns.wildcard.check" label={m.dns_ww3_title()} />
						</h2>
						{@render status(!!check?.ok, !!zone && !check?.ok)}
					</div>
					<p class="text-sm">
						{withApi
							? m.dns_ww3_text_api({ provider: providerLabel(provider) })
							: m.dns_ww3_text_manual()}
					</p>
					<div class="overflow-hidden rounded-[10px] border border-line">
						<div class="overflow-x-auto">
							<table class="w-full text-[13px]">
								<thead>
									<tr class="text-left text-xs font-semibold text-ink-muted">
										<th class="border-b border-line px-3 py-2.5">{m.dns_col_name()}</th>
										<th class="border-b border-line px-3 py-2.5">{m.dns_col_type()}</th>
										<th class="border-b border-line px-3 py-2.5">{m.dns_col_should()}</th>
										<th class="border-b border-line px-3 py-2.5">{m.dns_col_found()}</th>
										<th class="border-b border-line px-3 py-2.5">
											<span class="sr-only">{m.dns_col_state()}</span>
										</th>
									</tr>
								</thead>
								<tbody>
									{#each check?.rows ?? [] as r (r.name + r.type)}
										{@const ok = r.cells[r.cells.length - 1]?.state === 'ok'}
										{@const found = r.cells.find((c) => c.values?.length)?.values ?? []}
										<tr class="border-b border-line-soft">
											<td class="px-3 py-2.5 font-mono text-xs">{r.name}</td>
											<td class="px-3 py-2.5 text-xs font-bold">{r.type}</td>
											<td class="px-3 py-2.5 font-mono text-xs">{r.values.join(', ')}</td>
											<td class="px-3 py-2.5 font-mono text-xs">
												{found.join(', ') || m.dns_nothing_yet()}
											</td>
											<td class="px-3 py-2.5 text-right text-xs font-semibold whitespace-nowrap">
												<span
													class="inline-flex items-center gap-1.5 {ok
														? 'text-success-ink'
														: 'text-brand-blue'}"
												>
													<span
														class="size-[7px] rounded-full {ok ? 'bg-dot-ok' : 'bg-brand-blue'}"
														aria-hidden="true"
													></span>{ok ? m.dns_ok() : m.dns_waiting()}
												</span>
											</td>
										</tr>
									{:else}
										<tr>
											<td colspan="5" class="px-3 py-3 text-ink-muted">
												{zone ? m.dns_checking() : m.dns_ww3_first()}
											</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
						<div
							class="flex flex-wrap items-center justify-between gap-2 bg-brand-light px-3 py-2.5 text-xs text-ink-muted"
						>
							<span class="flex items-center gap-1.5">
								{#if checking}<LoaderCircle
										class="size-3.5 animate-spin text-brand-blue"
										aria-hidden="true"
									/>{/if}{m.dns_ww3_every({
									auth: authLabel || m.dns_ns_unknown()
								})}
							</span>
							{#if withApi && tokenDone}
								<button
									type="button"
									class="btn btn-secondary btn-sm"
									disabled={busy}
									onclick={applyApi}
								>
									{m.dns_apply_api()}
								</button>
							{/if}
						</div>
					</div>
					{#if random}
						<p class="text-xs text-ink-muted">
							<DnsRich
								render={(v) => {
									const p = { name: v.name ?? '', ip: v.ip ?? '' };
									return random.state === 'ok' ? m.dns_random_ok(p) : m.dns_random_bad(p);
								}}
								values={{
									name: random.name ?? '',
									ip: random.values?.[0] ?? check?.rows[0]?.values[0] ?? ''
								}}
								mono={['name']}
							/>
						</p>
					{/if}
				</section>
			</div>

			<div class="flex gap-4">
				<span
					class="mt-3 grid size-[30px] flex-none place-items-center rounded-full text-[13px] font-bold text-ink-muted"
				>
					{withApi ? 4 : 3}
				</span>
				<section class="card flex flex-1 flex-col gap-2.5 px-[18px] py-4" aria-labelledby="ww4">
					<div class="flex items-center justify-between gap-2">
						<h2 id="ww4" class="flex items-center gap-2 font-display text-lg font-bold">
							{m.dns_ww4_title()}<HelpButton id="dns.dyndns" label={m.dns_ww4_title()} />
						</h2>
						<span class="text-xs text-ink-muted">
							{zone?.dyndns ? m.dns_on() : m.dns_next_up()}
						</span>
					</div>
					<div class="flex items-start gap-3">
						<Toggle
							checked={!!zone?.dyndns}
							label={m.dns_ww4_toggle()}
							disabled={!zone || !withApi || !zone.hasToken}
							onchange={async (v) =>
								zone &&
								(zone = await patchZone(zone.id, { dyndns: v }).catch((err) => {
									toasts.error(errorMessage(err));
									return zone;
								}))}
						/>
						<div class="text-[13px]">
							<b>{m.dns_ww4_toggle()}</b>
							<p class="text-ink-muted">{withApi ? m.dns_ww4_hint() : m.dns_ww4_noapi()}</p>
						</div>
					</div>
				</section>
			</div>

			<div class="flex flex-wrap items-center gap-2 pl-[46px]">
				<a href="/domains/dns/new" class="btn btn-ghost">{m.dns_back()}</a>
				<span class="flex-1"></span>
				{#if !check?.ok}<span class="text-[13px] text-ink-muted">
						{m.dns_ww_finish_hint()}
					</span>{/if}
				<button
					type="button"
					class="btn btn-primary"
					disabled={busy || !check?.ok}
					onclick={finish}
				>
					{m.dns_finish()}
				</button>
			</div>
		</div>

		<DnsHelpAside
			text={help.text}
			bullets={help.bullets}
			handbook="dns/wildcard"
			question={help.q}
			answer={help.a}
			prompt={`${help.q} (${m.dns_prompt_context({ zone: domain || 'example.de' })})`}
		/>
	</div>
</div>
