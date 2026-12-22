<script lang="ts">
	import { Info } from '@lucide/svelte';
	import type { Snippet } from 'svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { m } from '#lib/i18n.ts';
	import { hstsAge, ingress, type EdgeSettings, type Ingress } from '#lib/ingress.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { isPlatformAdmin } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * Domains › Eingang (mock-IngressSettings, M30): where requests from the internet arrive.
	 * GateControl, CON10ER Edge or none; the settings and the state of Edge.
	 */
	type Mode = Ingress['mode'];
	let data = $state<Ingress | undefined>();
	let failure = $state('');
	let busy = $state(false);
	let switchTo = $state<Mode | undefined>();
	let switchOpen = $state(false);
	let editOpen = $state(false);
	let form = $state<EdgeSettings & { hstsDays: number; names: string }>({
		names: '',
		hstsMaxAge: 0,
		hstsDays: 180,
		acmeEmail: '',
		acmeStaging: false,
		rateLimit: 100,
		accessLog: true,
		accessLogDays: 14,
		sessionHours: 12
	});
	const canSwitch = $derived(canAnywhere('proxy:manage') && isPlatformAdmin());

	useBreadcrumbs(() => [
		{ label: m.px_title(), href: '/domains' },
		{ label: m.edge_tab_ingress() }
	]);

	async function load() {
		try {
			data = await call(api.GET('/ingress'));
			ingress.set(data);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	usePolling(load, 10_000);

	async function save(body: {
		mode: Mode;
		edge?: EdgeSettings;
		redirectHttps?: boolean;
		hsts?: boolean;
	}) {
		busy = true;
		try {
			data = await call(api.PUT('/ingress', { body }));
			ingress.set(data);
			toasts.success(m.edge_saved());
			return true;
		} catch (err) {
			toasts.error(m.edge_save_failed(), errorMessage(err));
			return false;
		} finally {
			busy = false;
		}
	}

	function pick(mode: Mode) {
		if (!data || mode === data.mode || !canSwitch) return;
		switchTo = mode;
		switchOpen = true;
	}

	async function confirmSwitch() {
		if (switchTo && (await save({ mode: switchTo }))) switchOpen = false;
	}

	function openEdit() {
		if (!data) return;
		form = {
			...data.edge,
			names: (data.edge.managementNames ?? []).join('\n'),
			hstsDays: Math.round((data.edge.hstsMaxAge > 0 ? data.edge.hstsMaxAge : 15552000) / 86400)
		};
		editOpen = true;
	}

	async function saveEdit(e: SubmitEvent) {
		e.preventDefault();
		if (!data) return;
		const { hstsDays, names, ...rest } = form;
		const edge = {
			...rest,
			hstsMaxAge: Math.max(0, Math.round(hstsDays * 86400)),
			managementNames: names.split(/[\s,]+/).filter(Boolean)
		};
		if (await save({ mode: data.mode, edge })) editOpen = false;
	}

	const cards = $derived([
		{ mode: 'edge' as Mode, title: m.edge_mode_edge(), text: m.edge_mode_edge_text() },
		{ mode: 'gatecontrol' as Mode, title: m.edge_mode_gc(), text: m.edge_mode_gc_text() },
		{ mode: 'none' as Mode, title: m.edge_mode_none(), text: m.edge_mode_none_text() }
	]);
	const status = $derived(data?.status);
	const listenerErrors = $derived(status?.listeners.filter((l) => l.error) ?? []);
	const needsAgent = $derived(data?.hosts.filter((h) => h.state === 'needs_agent') ?? []);
	const agentUpdate = $derived(data?.hosts.filter((h) => h.state === 'agent_update') ?? []);
	const acmeText = $derived.by(() => {
		const dir = status?.acmeDirectory ?? '';
		if (dir.includes('acme-staging')) return m.edge_acme_staging();
		if (dir && !dir.includes('letsencrypt.org')) return m.edge_acme_custom({ url: dir });
		return m.edge_acme_text();
	});
	const flowAddress = $derived(
		data?.flow
			? data.flow.tenantAddress
				? m.edge_flow_tenant_ip({ ip: data.flow.address })
				: m.edge_flow_server_ip({ ip: data.flow.address || '–' })
			: m.edge_flow_unknown()
	);
</script>

<svelte:head><title>{m.edge_tab_ingress()} · {m.px_title()} · CON10ER</title></svelte:head>

{#snippet arrow()}
	<svg width="26" height="12" viewBox="0 0 26 12" aria-hidden="true" class="flex-none">
		<path d="M0 6h20" stroke="#64748B" stroke-width="2" />
		<path d="M18 1l7 5-7 5z" fill="#64748B" />
	</svg>
{/snippet}

{#snippet box(title: string, sub: string, tone: 'plain' | 'dark' | 'blue')}
	<div
		class="flex min-w-0 flex-col gap-px rounded-[10px] border-[1.5px] px-3 py-2 {tone === 'dark'
			? 'border-[#101828] bg-[#101828]'
			: tone === 'blue'
				? 'border-brand-blue bg-[#eaf1fc]'
				: 'border-line-strong bg-white'}"
	>
		<b class="text-[12.5px] {tone === 'dark' ? 'text-white' : 'text-ink'}">{title}</b>
		<span class="text-[11px] break-words {tone === 'dark' ? 'text-[#cbd5e1]' : 'text-ink-muted'}">
			{sub}
		</span>
	</div>
{/snippet}

{#snippet row(label: string, value: Snippet)}
	<div
		class="grid grid-cols-[220px_minmax(0,1fr)] items-center gap-3 border-t border-line-soft py-2.5 text-[13px]"
	>
		<span class="text-ink-muted">{label}</span>
		<span>{@render value()}</span>
	</div>
{/snippet}

{#snippet sw(checked: boolean, label: string, onchange: (v: boolean) => void)}
	<button
		type="button"
		role="switch"
		aria-checked={checked}
		aria-label={label}
		disabled={!canSwitch || busy}
		class="relative inline-block h-[22px] w-10 flex-none rounded-full align-middle transition-colors disabled:cursor-not-allowed {checked
			? 'bg-brand-blue'
			: 'bg-line-strong'}"
		onclick={() => onchange(!checked)}
	>
		<span
			class="absolute top-[3px] size-4 rounded-full bg-white transition-all {checked
				? 'left-[21px]'
				: 'left-[3px]'}"
		></span>
	</button>
{/snippet}

<div class="flex flex-col gap-5">
	<PageHeader title={m.px_title()} subtitle={m.edge_subtitle()} />
	<DomainsNav />

	<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_300px]">
		<div class="flex min-w-0 flex-col gap-4">
			{#if failure}<Notice kind="error" title={m.edge_load_failed()}>{failure}</Notice>{/if}
			{#if !data}
				<div class="card p-6"><Spinner label={m.common_loading()} /></div>
			{:else}
				<div role="radiogroup" aria-label={m.edge_mode_label()} class="grid gap-3 md:grid-cols-3">
					{#each cards as c (c.mode)}
						{@const on = data.mode === c.mode}
						<label
							class="flex cursor-pointer flex-col gap-2 rounded-xl {on
								? 'border-2 border-brand-blue bg-[#f4f7fc] p-[15px]'
								: 'border border-line bg-card p-4'} {canSwitch ? '' : 'cursor-default'}"
						>
							<span class="flex items-center justify-between gap-2">
								<span class="flex items-center gap-2.5">
									<input
										type="radio"
										name="ingress"
										class="m-0 accent-brand-blue"
										checked={on}
										disabled={!canSwitch || busy}
										onchange={() => pick(c.mode)}
									/>
									<b class="text-[15px]">{c.title}</b>
								</span>
								{#if on}
									<span
										class="rounded-full bg-[#e6faf6] px-2 py-[3px] text-[11px] font-bold tracking-[.04em] text-[#0f766e] uppercase"
									>
										{m.edge_active()}
									</span>
								{/if}
							</span>
							<span class="text-[13px] leading-[1.55] text-[#1f2937]">{c.text}</span>
						</label>
					{/each}
				</div>
				{#if !canSwitch}<p class="-mt-2 text-xs text-ink-muted">{m.edge_platform_only()}</p>{/if}

				{#if data.mode !== 'none'}
					<section class="card flex flex-col gap-3.5 p-4">
						<b class="text-sm">{m.edge_flow_title()}</b>
						<div class="flex items-center gap-2 overflow-x-auto">
							{@render box(m.edge_flow_internet(), data.flow?.hostname ?? '–', 'plain')}
							{@render arrow()}
							{#if data.mode === 'edge'}
								{@render box(m.edge_mode_edge(), flowAddress, 'dark')}
								{@render arrow()}
								{#if data.flow?.viaAgent ?? true}
									{@render box(
										m.edge_flow_agent(),
										m.edge_flow_agent_text({ host: data.flow?.host ?? '–' }),
										'blue'
									)}
								{:else}
									{@render box(
										m.edge_flow_direct(),
										m.edge_flow_direct_text({ host: data.flow?.host ?? '–' }),
										'blue'
									)}
								{/if}
							{:else}
								{@render box(m.edge_mode_gc(), data.flow?.address ?? '–', 'dark')}
								{@render arrow()}
								{@render box(
									m.edge_flow_gateway(),
									m.edge_flow_gateway_text({ host: data.flow?.host ?? '–' }),
									'blue'
								)}
							{/if}
							{@render arrow()}
							{@render box(m.edge_flow_service(), data.flow?.target ?? '–', 'plain')}
						</div>
					</section>
				{/if}

				{#if data.mode === 'edge'}
					<section class="card flex flex-col gap-3.5 p-5">
						<div class="flex items-center justify-between gap-3">
							<h2 class="font-display text-base font-bold">{m.edge_section()}</h2>
							{#if canSwitch}
								<button
									type="button"
									class="btn btn-ghost btn-sm text-brand-blue"
									onclick={openEdit}
								>
									{m.edge_edit()}
								</button>
							{/if}
						</div>
						{#snippet ports()}
							<span
								class="rounded-md bg-[#f1f3f7] px-2 py-0.5 font-mono text-xs whitespace-nowrap text-[#344054]"
							>
								{status?.httpPort}
							</span>
							<span
								class="rounded-md bg-[#f1f3f7] px-2 py-0.5 font-mono text-xs whitespace-nowrap text-[#344054]"
							>
								{status?.httpsPort}
							</span>
							{m.edge_ports_text()}
						{/snippet}
						{@render row(m.edge_row_ports(), ports)}
						{#if status?.management}
							{@const mg = status.management}
							{#snippet names()}
								{#if mg.names.length}
									<span class="block font-mono text-[13px] break-all">{mg.names.join(', ')}</span>
								{/if}
								<span class="text-xs {mg.restricted ? 'text-ink-muted' : 'text-[#92400e]'}">
									{mg.restricted ? m.edge_names_restricted() : m.edge_names_open()}
									{#if !mg.restricted}
										<a
											href="/handbook/domains/edge#unbekannte-namen"
											class="font-semibold text-brand-blue"
										>
											{m.edge_names_link()}
										</a>
									{/if}
								</span>
							{/snippet}
							{@render row(m.edge_row_names(), names)}
						{/if}
						{#snippet redirect()}
							{@render sw(data!.defaults.redirectHttps, m.edge_row_redirect(), (v) =>
								save({ mode: data!.mode, redirectHttps: v })
							)}
						{/snippet}
						{@render row(m.edge_row_redirect(), redirect)}
						{#snippet hsts()}
							{@render sw(data!.defaults.hsts, m.edge_row_hsts(), (v) =>
								save({ mode: data!.mode, hsts: v })
							)}
							<span class="ml-1 text-ink-muted">
								{m.edge_hsts_age({ age: hstsAge(data!.edge.hstsMaxAge) })}
							</span>
						{/snippet}
						{@render row(m.edge_row_hsts(), hsts)}
						{#snippet acme()}
							<span class="font-mono text-[13px]">
								{data!.edge.acmeEmail || m.edge_acme_no_email()}
							</span>
							· {acmeText}
							<span
								class="ml-0.5 inline-flex items-center rounded px-[7px] py-0.5 text-[10.5px] font-bold tracking-[.05em] whitespace-nowrap text-[#3730a3] bg-[#eef2ff]"
							>
								PRO
							</span>
						{/snippet}
						{@render row(m.edge_row_acme(), acme)}
						{#snippet rate()}
							{data!.edge.rateLimit > 0
								? m.edge_rate_text({ n: data!.edge.rateLimit })
								: m.edge_rate_off()}
						{/snippet}
						{@render row(m.edge_row_rate(), rate)}
						{#snippet log()}
							{data!.edge.accessLog
								? m.edge_log_on({ days: data!.edge.accessLogDays })
								: m.edge_log_off()}
						{/snippet}
						{@render row(m.edge_row_log(), log)}
						{#snippet state()}
							<span
								class="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap {!status?.running
									? 'text-danger-ink'
									: listenerErrors.length
										? 'text-[#92400e]'
										: 'text-success-ink'}"
							>
								<span
									class="size-[7px] flex-none rounded-full {status?.running &&
									!listenerErrors.length
										? 'bg-dot-ok'
										: 'bg-status-danger'}"
									aria-hidden="true"
								></span>
								{status?.running
									? m.edge_status_running({
											routes: status.routes,
											certs: status.certificatesValid
										})
									: m.edge_status_stopped()}
							</span>
							{#each listenerErrors as l (l.addr + l.kind)}
								<span class="mt-1 block text-xs text-[#92400e]">
									{m.edge_status_listener({ addr: l.addr, error: l.error ?? '' })}
								</span>
							{/each}
						{/snippet}
						{@render row(m.edge_row_status(), state)}
					</section>
				{:else if data.mode === 'gatecontrol'}
					<Notice kind="info">
						{m.edge_gc_hint()}
						<a href="/domains/gatecontrol" class="font-semibold text-brand-blue">
							{m.edge_gc_link()}
						</a>
					</Notice>
				{:else}
					<Notice kind="info">{m.edge_none_hint()}</Notice>
				{/if}

				{#if data.mode === 'edge'}
					{#if status?.sharedAddress}
						<Notice kind="warning" title={m.edge_shared_title()}>
							{m.edge_shared_text({
								n: status.sharedAddress.requests,
								ip: status.sharedAddress.addresses.join(', ')
							})}
							<a href="/handbook/domains/edge#ipv6" class="font-semibold text-brand-blue">
								{m.edge_shared_link()}
							</a>
						</Notice>
					{/if}
					{#each needsAgent as h (h.environmentId)}
						<div
							class="flex items-start gap-2.5 rounded-[10px] border border-[#f6ddb0] bg-[#fffaf0] px-3.5 py-3 text-[13px] leading-[1.55]"
						>
							<Info class="mt-0.5 size-4 flex-none text-[#92400e]" aria-hidden="true" />
							<span>
								<b>{h.name}</b>
								{m.edge_needs_agent_text()}
								<a href="/hosts/new" class="font-semibold text-brand-blue">
									{m.edge_install_agent()}
								</a>
							</span>
						</div>
					{/each}
					{#each agentUpdate as h (h.environmentId)}
						<div
							class="flex items-start gap-2.5 rounded-[10px] border border-[#f6ddb0] bg-[#fffaf0] px-3.5 py-3 text-[13px] leading-[1.55]"
						>
							<Info class="mt-0.5 size-4 flex-none text-[#92400e]" aria-hidden="true" />
							<span>
								<b>{h.name}</b>
								{m.edge_agent_update_text()}
								<a href="/hosts" class="font-semibold text-brand-blue">{m.edge_update_agent()}</a>
							</span>
						</div>
					{/each}
				{/if}
			{/if}
		</div>

		<LiveHelp
			text={m.edge_help_text()}
			bullets={[m.edge_help_b1(), m.edge_help_b2()]}
			handbook="domains/eingang"
			handbookLabel={m.edge_help_link()}
			question={m.edge_ai_q()}
			answer={m.edge_ai_a()}
			prompt={m.edge_ai_q()}
		/>
	</div>
</div>

<ConfirmDialog
	bind:open={switchOpen}
	title={m.edge_switch_title()}
	description={m.edge_switch_text()}
	confirmLabel={m.edge_switch_confirm()}
	{busy}
	onconfirm={confirmSwitch}
/>

<Modal bind:open={editOpen} title={m.edge_edit_title()} size="form">
	<form id="edge-settings" class="flex flex-col gap-3" onsubmit={saveEdit}>
		<label class="flex flex-col gap-1 text-sm font-medium">
			{m.edge_f_email()}
			<input class="input" type="email" bind:value={form.acmeEmail} autocomplete="email" />
		</label>
		<label class="flex items-center gap-2 text-sm">
			<input
				type="checkbox"
				bind:checked={form.acmeStaging}
				disabled={data?.acmeDirectoryFixed}
				class="accent-brand-blue"
			/>
			{m.edge_f_staging()}
		</label>
		{#if data?.acmeDirectoryFixed}<p class="text-xs text-ink-muted">
				{m.edge_f_staging_fixed()}
			</p>{/if}
		<div class="grid gap-3 sm:grid-cols-2">
			<label class="flex flex-col gap-1 text-sm font-medium">
				{m.edge_f_hsts_days()}
				<input class="input" type="number" min="0" max="730" bind:value={form.hstsDays} />
			</label>
			<label class="flex flex-col gap-1 text-sm font-medium">
				{m.edge_f_rate()}
				<input class="input" type="number" min="0" max="100000" bind:value={form.rateLimit} />
			</label>
			<label class="flex flex-col gap-1 text-sm font-medium">
				{m.edge_f_log_days()}
				<input class="input" type="number" min="1" max="365" bind:value={form.accessLogDays} />
			</label>
			<label class="flex flex-col gap-1 text-sm font-medium">
				{m.edge_f_session()}
				<input class="input" type="number" min="1" max="720" bind:value={form.sessionHours} />
			</label>
		</div>
		<label class="flex flex-col gap-1 text-sm font-medium">
			{m.edge_f_names()}
			<textarea
				class="input h-auto min-h-[72px] py-2 font-mono text-[13px]"
				rows="3"
				spellcheck="false"
				bind:value={form.names}></textarea>
			<span class="text-xs font-normal text-ink-muted">{m.edge_f_names_hint()}</span>
		</label>
		<label class="flex items-center gap-2 text-sm">
			<input type="checkbox" bind:checked={form.accessLog} class="accent-brand-blue" />
			{m.edge_f_log()}
		</label>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (editOpen = false)}>
			{m.edge_cancel()}
		</button>
		<button type="submit" form="edge-settings" class="btn btn-primary" disabled={busy}>
			{m.edge_save()}
		</button>
	{/snippet}
</Modal>
