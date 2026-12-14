<script lang="ts">
	/**
	 * Guided setup of a Cloudflare Tunnel (M29): host and way, the steps at Cloudflare with
	 * copyable values, the token, then the live state of the connection.
	 */
	import { BookOpen, Check, Sparkles } from '@lucide/svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import CopyButton from '#lib/components/CopyButton.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import DotLabel from '#lib/components/domains/DotLabel.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import {
		tunnelHostView,
		tunnelStateLabel,
		tunnelStateTone,
		type ProxyHost,
		type ProxyTunnel
	} from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	type Way = 'token' | 'api';
	const uid = $props.id();

	let hosts = $state<ProxyHost[] | undefined>();
	let tunnels = $state<ProxyTunnel[]>([]);
	let failure = $state('');
	let envId = $state(page.url.searchParams.get('host') ?? '');
	let step = $state(Math.min(4, Math.max(1, Number(page.url.searchParams.get('step')) || 1)));
	let way = $state<Way>('token');
	let wayTouched = false;
	let token = $state('');
	let apiToken = $state('');
	let accountId = $state('');
	let tunnelName = $state('');
	let saveError = $state('');
	let busy = $state(false);
	let removeOpen = $state(false);
	let removeCleanup = $state(true);

	useBreadcrumbs(() => [
		{ label: m.px_title(), href: '/domains' },
		{ label: m.px_tab_proxy(), href: '/domains/proxy' },
		{ label: m.tun_wizard_crumb() }
	]);

	async function load() {
		try {
			[hosts, tunnels] = await Promise.all([
				call(api.GET('/proxy/hosts')),
				call(api.GET('/proxy/tunnels'))
			]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 3_000);

	const manageable = $derived(
		(hosts ?? []).filter((h) => session.canEnv('proxy:manage', h.environmentId))
	);
	// Default host: the one asked for, else the first without a tunnel.
	$effect(() => {
		if (!hosts || (envId && hosts.some((h) => h.environmentId === envId))) return;
		const free = manageable.find(
			(h) => !tunnels.find((t) => t.environmentId === h.environmentId)?.configured
		);
		envId = (free ?? manageable[0])?.environmentId ?? '';
	});
	const host = $derived(hosts?.find((h) => h.environmentId === envId));
	const tunnel = $derived(tunnels.find((t) => t.environmentId === envId));
	const existing = $derived(!!tunnel?.configured);
	$effect(() => {
		if (!wayTouched && tunnel?.mode) way = tunnel.mode;
	});
	const suggestedName = $derived(
		'con10er-' +
			(host?.environmentName ?? 'host')
				.toLowerCase()
				.replace(/[^a-z0-9._-]+/g, '-')
				.replace(/^[-.]+|[-.]+$/g, '')
	);
	const hostnames = $derived(
		(tunnel?.hostnames ?? []).filter((h) => h.status !== 'tcp' && h.status !== 'extra')
	);
	const tcpNames = $derived((tunnel?.hostnames ?? []).filter((h) => h.status === 'tcp'));
	const originShort = $derived(
		(tunnel?.origin ?? 'http://con10er-proxy:8880').replace(/^http:\/\//, '')
	);

	const steps = [m.tun_step_way, m.tun_step_cloudflare, m.tun_step_token, m.tun_step_live];

	function go(n: number) {
		step = n;
		void goto(`/domains/proxy/tunnel?host=${encodeURIComponent(envId)}&step=${n}`, {
			replace: true,
			shallow: true
		});
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!host || busy) return;
		busy = true;
		saveError = '';
		try {
			const body =
				way === 'token'
					? { mode: 'token' as const, token: token.trim() || undefined, enabled: true }
					: {
							mode: 'api' as const,
							apiToken: apiToken.trim() || undefined,
							accountId: accountId.trim() || undefined,
							tunnelName: tunnelName.trim() || undefined,
							enabled: true
						};
			await call(
				api.PUT('/environments/{envId}/proxy/tunnel', {
					params: { path: { envId: host.environmentId } },
					body
				})
			);
			token = '';
			apiToken = '';
			toasts.success(m.tun_saved_toast({ host: host.environmentName }));
			await refresh();
			go(4);
		} catch (err) {
			saveError = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function remove() {
		if (!tunnel) return;
		busy = true;
		try {
			await call(
				api.DELETE('/environments/{envId}/proxy/tunnel', {
					params: {
						path: { envId: tunnel.environmentId },
						query: { cleanup: tunnel.mode === 'api' && removeCleanup }
					}
				})
			);
			toasts.success(m.tun_removed_toast({ host: tunnel.environmentName }));
			removeOpen = false;
			void goto('/domains/proxy');
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	// Checklist of step 4.
	type Check = { label: string; detail: string; state: 'ok' | 'wait' | 'error' };
	const checks = $derived.by((): Check[] => {
		const t = tunnel;
		if (!t) return [];
		const proxyOk = t.proxyState === 'running';
		const started = t.enabled && !['pending', 'off', 'stopped'].includes(t.state);
		const routedCount = hostnames.filter((h) => h.status === 'routed').length;
		return [
			{
				label: m.tun_check_proxy(),
				detail: proxyOk ? m.tun_check_proxy_ok() : m.tun_check_proxy_wait(),
				state: proxyOk ? 'ok' : t.proxyState === 'error' ? 'error' : 'wait'
			},
			{
				label: m.tun_check_container(),
				detail:
					t.state === 'error' && (t.restarts ?? 0) > 0
						? m.tun_check_container_loop({ restarts: t.restarts ?? 0 })
						: t.state === 'error'
							? (t.message ?? t.lastError ?? '')
							: started
								? m.tun_check_container_ok({ restarts: t.restarts ?? 0 })
								: m.tun_check_container_wait(),
				state: t.state === 'error' ? 'error' : started ? 'ok' : 'wait'
			},
			{
				label: m.tun_check_edge(),
				detail: t.connections.length
					? m.tun_card_connections({
							count: t.connections.length,
							locations: (t.locations ?? []).join(', ')
						})
					: (t.lastError ?? m.tun_check_edge_wait()),
				state: t.connections.length ? 'ok' : t.state === 'error' ? 'error' : 'wait'
			},
			{
				label: m.tun_check_hostnames(),
				detail: !hostnames.length
					? m.tun_check_hostnames_none()
					: m.tun_card_hostnames_value({ routed: routedCount, total: hostnames.length }),
				state: hostnames.length && routedCount === hostnames.length ? 'ok' : 'wait'
			}
		];
	});

	const help = $derived(
		[
			m.tun_help_1(),
			way === 'api' ? m.tun_help_2_api() : m.tun_help_2_token(),
			m.tun_help_3(),
			m.tun_help_4()
		][step - 1]
	);
	const assistantPrompt = $derived(m.tun_assistant_prompt({ host: host?.environmentName ?? '' }));
</script>

<svelte:head><title>{m.tun_wizard_title()} · {m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-[18px]">
	<PageHeader title={m.tun_wizard_title()} subtitle={m.tun_wizard_subtitle()}>
		{#snippet actions()}
			<a href="/domains/proxy" class="self-center text-sm font-semibold text-brand-blue">
				{m.common_cancel()}
			</a>
		{/snippet}
	</PageHeader>

	<ol
		aria-label={m.tun_steps_label()}
		class="card flex items-center gap-2 overflow-x-auto rounded-xl px-[18px] py-3.5"
	>
		{#each steps as label, i (i)}
			{@const n = i + 1}
			{#if i > 0}<li aria-hidden="true" class="h-px min-w-2.5 flex-1 bg-line-strong"></li>{/if}
			<li
				aria-current={n === step ? 'step' : undefined}
				class="flex items-center gap-2 text-[13px] whitespace-nowrap {n === step
					? 'font-bold text-brand-blue'
					: n < step
						? 'font-medium text-ink'
						: 'font-medium text-ink-muted'}"
			>
				<span
					class="grid size-6 flex-none place-items-center rounded-full text-xs font-bold {n === step
						? 'bg-brand-blue text-white'
						: n < step
							? 'bg-chip-ok text-success-ink'
							: 'bg-[#f1f3f7] text-ink-muted'}"
				>
					{#if n < step}<Check class="size-3.5" aria-hidden="true" />{:else}{n}{/if}
				</span>
				{label()}
			</li>
		{/each}
	</ol>

	{#if failure}<p class="card p-4 text-sm text-danger-ink" role="alert">{failure}</p>{/if}

	{#if !hosts}
		{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
	{:else if !manageable.length}
		<p class="card p-6 text-sm text-ink-muted">{m.tun_no_hosts()}</p>
	{:else}
		<div class="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_330px]">
			<section class="card flex min-w-0 flex-col rounded-xl" aria-labelledby="{uid}-h">
				<div class="flex flex-col gap-1 px-6 pt-5">
					<span class="text-xs font-semibold tracking-[.04em] text-ink-muted uppercase">
						{m.tun_step_of({ step, total: 4 })}
					</span>
					<h2 id="{uid}-h" class="font-display text-[22px] font-bold">
						{[
							m.tun_s1_title(),
							way === 'api' ? m.tun_s2_title_api() : m.tun_s2_title_token(),
							m.tun_s3_title(),
							m.tun_s4_title()
						][step - 1]}
					</h2>
					<p class="mt-0.5 text-sm leading-relaxed text-ink-muted">
						{[
							m.tun_s1_sub(),
							way === 'api' ? m.tun_s2_sub_api() : m.tun_s2_sub_token(),
							m.tun_s3_sub(),
							m.tun_s4_sub({ host: host?.environmentName ?? '' })
						][step - 1]}
					</p>
				</div>

				<div class="flex flex-col gap-4 px-6 py-[18px]">
					{#if step === 1}
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.tun_host_label()}</span>
							<select class="input max-w-md" bind:value={envId}>
								{#each manageable as h (h.environmentId)}
									{@const t = tunnels.find((x) => x.environmentId === h.environmentId)}
									<option value={h.environmentId}>
										{h.environmentName}{t?.configured ? ' · ' + m.tun_host_has_tunnel() : ''}
									</option>
								{/each}
							</select>
							<span class="text-xs text-ink-muted">
								{m.tun_host_hint({ count: hostnames.length })}
							</span>
						</label>
						{#each ['token', 'api'] as const as w (w)}
							<label
								class="flex cursor-pointer flex-col gap-2 rounded-xl p-4 {way === w
									? 'border-2 border-brand-blue bg-[#f4f7fc] p-[15px]'
									: 'border border-line'}"
							>
								<span class="flex items-center gap-2.5">
									<input
										type="radio"
										name="{uid}-way"
										value={w}
										checked={way === w}
										class="accent-brand-blue"
										onchange={() => {
											way = w;
											wayTouched = true;
										}}
									/>
									<b class="text-[15px]">{w === 'token' ? m.tun_way_token() : m.tun_way_api()}</b>
								</span>
								<span class="text-[13px] leading-relaxed text-ink">
									{w === 'token' ? m.tun_way_token_body() : m.tun_way_api_body()}
								</span>
								{#if w === 'token'}
									<span
										class="self-start rounded-full bg-chip-ok px-2 py-[3px] text-[11px] font-bold tracking-[.04em] text-success-ink"
									>
										{m.tun_recommended()}
									</span>
								{:else}
									<span
										class="flex gap-2 rounded-lg border border-[#f6ddb0] bg-[#fffaf0] px-3 py-2.5 text-[12.5px] leading-normal text-[#92400e]"
									>
										<b class="flex-none">{m.tun_note()}</b><span>{m.tun_way_api_note()}</span>
									</span>
								{/if}
							</label>
						{/each}
						<details class="rounded-xl border border-line px-4 py-3 text-[13px] leading-relaxed">
							<summary class="cursor-pointer font-semibold">{m.tun_affected_title()}</summary>
							<p class="mt-2">{m.tun_affected_body()}</p>
							<span class="mt-2 flex flex-wrap items-center gap-2">
								<code class="rounded bg-[#f4f6fa] px-2 py-1 font-mono text-xs">
									curl -4 https://ifconfig.co
								</code>
								<CopyButton text="curl -4 https://ifconfig.co" />
							</span>
							<p class="mt-2 text-ink-muted">{m.tun_affected_ranges()}</p>
						</details>
					{:else if step === 2}
						<ol class="flex flex-col gap-3.5 text-[13px] leading-relaxed">
							{#if way === 'token'}
								<li class="item">
									<span class="num">1</span>
									<span class="flex flex-col gap-1.5">
										<span>{m.tun_t_1()}</span>
										<a
											href="https://one.dash.cloudflare.com/"
											target="_blank"
											rel="noopener noreferrer"
											class="self-start font-semibold text-brand-blue"
										>
											one.dash.cloudflare.com
										</a>
									</span>
								</li>
								<li class="item">
									<span class="num">2</span>
									<span class="flex flex-col gap-1.5">
										<span>{m.tun_t_2()}</span>
										<span class="copyrow">
											<code>{tunnel?.tunnelName ?? suggestedName}</code>
											<CopyButton text={tunnel?.tunnelName ?? suggestedName} />
										</span>
									</span>
								</li>
								<li class="item">
									<span class="num">3</span><span>{m.tun_t_3()}</span>
								</li>
								<li class="item">
									<span class="num">4</span>
									<span class="flex min-w-0 flex-col gap-1.5">
										<span>{m.tun_t_4()}</span>
										<span class="copyrow">
											<span class="w-20 text-xs text-ink-muted">{m.tun_t_type()}</span>
											<code>HTTP</code>
										</span>
										<span class="copyrow">
											<span class="w-20 text-xs text-ink-muted">{m.tun_t_url()}</span>
											<code>{originShort}</code>
											<CopyButton text={originShort} />
										</span>
										{#if hostnames.length}
											<span class="mt-1 text-xs font-semibold text-ink-muted">
												{m.tun_t_hostnames()}
											</span>
											{#each hostnames as h (h.hostname)}
												<span class="copyrow">
													<code>{h.hostname}</code>
													<CopyButton text={h.hostname} />
												</span>
											{/each}
										{:else}
											<span class="text-xs text-ink-muted">{m.tun_t_no_hostnames()}</span>
										{/if}
										<span class="text-xs text-ink-muted">{m.tun_t_wildcard()}</span>
									</span>
								</li>
							{:else}
								<li class="item">
									<span class="num">1</span>
									<span class="flex flex-col gap-1.5">
										<span>{m.tun_a_1()}</span>
										<a
											href="https://dash.cloudflare.com/profile/api-tokens"
											target="_blank"
											rel="noopener noreferrer"
											class="self-start font-semibold text-brand-blue"
										>
											dash.cloudflare.com/profile/api-tokens
										</a>
									</span>
								</li>
								<li class="item">
									<span class="num">2</span>
									<span class="flex flex-col gap-1.5">
										<span>{m.tun_a_2()}</span>
										{#each ['Account · Cloudflare Tunnel · Edit', 'Zone · DNS · Edit', 'Zone · Zone · Read'] as p (p)}
											<code class="self-start rounded bg-[#f4f6fa] px-2 py-1 font-mono text-xs">
												{p}
											</code>
										{/each}
										<span class="text-xs text-ink-muted">{m.tun_a_2_zones()}</span>
									</span>
								</li>
								<li class="item">
									<span class="num">3</span><span>{m.tun_a_3()}</span>
								</li>
								<li class="item">
									<span class="num">4</span>
									<span class="flex flex-col gap-1.5">
										<span>{m.tun_a_4()}</span>
										{#each hostnames as h (h.hostname)}
											<code class="self-start rounded bg-[#f4f6fa] px-2 py-1 font-mono text-xs">
												{h.hostname}
											</code>
										{:else}
											<span class="text-xs text-ink-muted">{m.tun_t_no_hostnames()}</span>
										{/each}
									</span>
								</li>
							{/if}
						</ol>
						{#if tcpNames.length}
							<p class="text-xs text-ink-muted">
								{m.tun_tcp_note({ names: tcpNames.map((h) => h.hostname).join(', ') })}
							</p>
						{/if}
					{:else if step === 3}
						<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={save} novalidate>
							{#if way === 'token'}
								<label class="flex flex-col gap-1.5">
									<span class="text-xs font-semibold text-ink-muted">{m.tun_f_token()}</span>
									<textarea
										class="input min-h-24 font-mono text-xs"
										bind:value={token}
										autocomplete="off"
										spellcheck="false"
										placeholder={existing && tunnel?.mode === 'token'
											? m.tun_f_keep()
											: 'eyJhIjoi…'}></textarea>
									<span class="text-xs text-ink-muted">{m.tun_f_token_hint()}</span>
								</label>
							{:else}
								<label class="flex flex-col gap-1.5">
									<span class="text-xs font-semibold text-ink-muted">{m.tun_f_api_token()}</span>
									<input
										type="password"
										class="input max-w-md font-mono"
										bind:value={apiToken}
										autocomplete="off"
										placeholder={existing && tunnel?.mode === 'api' ? m.tun_f_keep() : ''}
									/>
								</label>
								<div class="grid gap-3 sm:grid-cols-2">
									<label class="flex flex-col gap-1.5">
										<span class="text-xs font-semibold text-ink-muted">{m.tun_f_account()}</span>
										<input
											class="input font-mono"
											bind:value={accountId}
											placeholder={tunnel?.accountId ?? m.tun_f_optional()}
										/>
									</label>
									<label class="flex flex-col gap-1.5">
										<span class="text-xs font-semibold text-ink-muted">{m.tun_f_name()}</span>
										<input
											class="input font-mono"
											bind:value={tunnelName}
											placeholder={tunnel?.tunnelName ?? suggestedName}
										/>
									</label>
								</div>
							{/if}
							<span class="text-xs text-ink-muted">{m.tun_f_secret()}</span>
							<span
								class="flex gap-2 rounded-lg border border-[#f6ddb0] bg-[#fffaf0] px-3 py-2.5 text-[12.5px] leading-normal text-[#92400e]"
							>
								<b class="flex-none">{m.tun_cert_title()}</b><span>{m.tun_cert_body()}</span>
							</span>
							{#if saveError}<p class="text-sm text-danger-ink" role="alert">{saveError}</p>{/if}
						</form>
					{:else if tunnel}
						<div class="flex items-center gap-2">
							<StatusChip
								tone={tunnelStateTone(tunnel.state)}
								label={tunnelStateLabel(tunnel.state)}
							/>
							{#if tunnel.mode}
								<span class="text-xs text-ink-muted">
									{tunnel.mode === 'api' ? m.tun_way_api() : m.tun_way_token()}
								</span>
							{/if}
						</div>
						{#if !tunnel.configured}
							<p class="text-sm text-ink-muted">{m.tun_s4_not_configured()}</p>
						{:else}
							<ul class="flex flex-col gap-2.5">
								{#each checks as c (c.label)}
									<li class="flex items-start gap-3 text-[13px]">
										<span
											class="mt-0.5 grid size-5 flex-none place-items-center rounded-full text-[11px] font-bold {c.state ===
											'ok'
												? 'bg-chip-ok text-success-ink'
												: c.state === 'error'
													? 'bg-chip-error text-danger-ink'
													: 'bg-chip-warn text-[#92400e]'}"
											aria-hidden="true"
										>
											{#if c.state === 'ok'}<Check
													class="size-3"
												/>{:else if c.state === 'error'}!{:else}…{/if}
										</span>
										<span class="flex min-w-0 flex-col">
											<b>{c.label}</b>
											<span class="break-words text-ink-muted">{c.detail}</span>
										</span>
									</li>
								{/each}
							</ul>
							{#if tunnel.hostnames.length}
								<div class="overflow-x-auto rounded-xl border border-line">
									<table class="w-full text-[13px]">
										<thead class="bg-brand-light text-left text-xs text-ink-muted">
											<tr>
												<th class="px-3 py-2 font-semibold">{m.tun_col_hostname()}</th>
												<th class="px-3 py-2 font-semibold">{m.tun_col_way()}</th>
												<th class="px-3 py-2 font-semibold">{m.tun_col_project()}</th>
											</tr>
										</thead>
										<tbody>
											{#each tunnel.hostnames as h (h.hostname + h.status)}
												{@const v = tunnelHostView(h)}
												<tr class="border-t border-line-soft align-top">
													<td class="px-3 py-2 font-mono text-xs break-all">{h.hostname}</td>
													<td class="px-3 py-2">
														<DotLabel tone={v.tone} label={v.label} detail={h.problem} />
													</td>
													<td class="px-3 py-2 text-ink-muted">{h.project ?? '–'}</td>
												</tr>
											{/each}
										</tbody>
									</table>
								</div>
							{/if}
							{#if tunnel.mode === 'token' && !tunnel.configKnown && tunnel.connections.length}
								<p class="text-xs text-ink-muted">{m.tun_s4_no_config()}</p>
							{/if}
							<dl
								class="grid grid-cols-[max-content_minmax(0,1fr)] items-center gap-x-4 gap-y-1.5 text-[13px]"
							>
								<dt class="text-ink-muted">{m.tun_d_origin()}</dt>
								<dd class="flex flex-wrap items-center gap-2">
									<code class="font-mono text-xs">{tunnel.origin}</code>
									<CopyButton text={originShort} />
								</dd>
								{#if tunnel.tunnelId}
									<dt class="text-ink-muted">{m.tun_d_id()}</dt>
									<dd class="font-mono text-xs break-all">{tunnel.tunnelId}</dd>
								{/if}
								{#if tunnel.cnameTarget}
									<dt class="text-ink-muted">{m.tun_d_cname()}</dt>
									<dd class="flex flex-wrap items-center gap-2">
										<code class="font-mono text-xs break-all">{tunnel.cnameTarget}</code>
										<CopyButton text={tunnel.cnameTarget} />
									</dd>
								{/if}
								{#if tunnel.mode === 'api'}
									<dt class="text-ink-muted">{m.tun_d_records()}</dt>
									<dd>{tunnel.dnsRecords ?? 0}</dd>
								{/if}
							</dl>
						{/if}
					{/if}
				</div>

				<div
					class="flex items-center gap-2 rounded-b-xl border-t border-line bg-[#f8fafc] px-6 py-4"
				>
					{#if step > 1}
						<button type="button" class="btn btn-ghost" onclick={() => go(step - 1)}>
							{m.tun_back()}
						</button>
					{/if}
					{#if step === 4 && tunnel?.configured}
						<button
							type="button"
							class="btn btn-ghost text-danger-ink"
							onclick={() => (removeOpen = true)}
						>
							{m.tun_remove()}
						</button>
					{/if}
					<span class="flex-1"></span>
					{#if step === 1}
						<button type="button" class="btn btn-primary" disabled={!host} onclick={() => go(2)}>
							{m.tun_next_2()}
						</button>
					{:else if step === 2}
						<button type="button" class="btn btn-primary" onclick={() => go(3)}>
							{m.tun_next_3()}
						</button>
					{:else if step === 3}
						<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={busy}>
							{m.tun_save()}
						</button>
					{:else}
						<a href="/domains/proxy" class="btn btn-primary">{m.tun_done()}</a>
					{/if}
				</div>
			</section>

			<aside aria-label={m.tun_help_label()} class="flex flex-col gap-4">
				<section class="card flex flex-col gap-2.5 rounded-xl px-[18px] py-4">
					<b class="flex items-center gap-2 text-sm text-brand-blue">
						<BookOpen class="size-4" aria-hidden="true" />{m.tun_help_title()}
					</b>
					<p class="text-[13px] leading-relaxed text-ink">{help}</p>
					<a href="/handbook/domains/tunnel" class="text-[13px] font-semibold text-brand-blue">
						{m.tun_help_link()}
					</a>
				</section>
				<section
					class="flex flex-col gap-2.5 rounded-xl border border-line-strong bg-[#f4f7fc] px-[18px] py-4"
				>
					<b class="flex items-center gap-2 text-sm">
						<Sparkles class="size-4 text-brand-blue" aria-hidden="true" />{m.tun_ai_title()}
					</b>
					<span class="text-xs leading-normal text-ink-muted">{m.tun_ai_body()}</span>
					<div class="flex flex-col gap-1.5 text-[12.5px] leading-normal">
						<span
							class="max-w-[85%] self-end rounded-[10px_10px_3px_10px] bg-brand-blue px-2.5 py-[7px] text-white"
						>
							{m.tun_ai_q()}
						</span>
						<span
							class="max-w-[92%] rounded-[10px_10px_10px_3px] border border-line bg-white px-2.5 py-[7px]"
						>
							{m.tun_ai_a()}
						</span>
					</div>
					<a
						href="/assistant?prompt={encodeURIComponent(assistantPrompt)}"
						class="btn btn-primary btn-sm self-start"
					>
						{m.tun_ai_button()}
					</a>
				</section>
			</aside>
		</div>
	{/if}
</div>

<ConfirmDialog
	bind:open={removeOpen}
	title={m.tun_remove_title({ host: tunnel?.environmentName ?? '' })}
	description={m.tun_remove_body()}
	confirmLabel={m.tun_remove()}
	danger
	{busy}
	onconfirm={remove}
>
	{#if tunnel?.mode === 'api'}
		<label class="flex items-center gap-2 text-sm">
			<input type="checkbox" bind:checked={removeCleanup} />{m.tun_remove_cleanup()}
		</label>
	{/if}
</ConfirmDialog>

<style>
	.item {
		display: flex;
		gap: 12px;
		align-items: flex-start;
	}
	.num {
		flex: none;
		display: grid;
		place-items: center;
		width: 22px;
		height: 22px;
		border-radius: 50%;
		background: var(--color-select);
		color: var(--color-brand-blue);
		font-size: 12px;
		font-weight: 700;
	}
	.copyrow {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.copyrow code {
		font-family: var(--font-mono);
		font-size: 12px;
		padding: 4px 8px;
		border-radius: 6px;
		background: #f4f6fa;
		border: 1px solid var(--color-line);
		word-break: break-all;
	}
</style>
