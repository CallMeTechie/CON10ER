<script lang="ts">
	import { page } from '$app/state';
	import {
		Check,
		Copy,
		Download,
		Globe,
		Lock,
		Plug,
		Plus,
		RefreshCw,
		ShieldCheck,
		Sparkles,
		TriangleAlert,
		Wrench,
		X
	} from '@lucide/svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import {
		api,
		call,
		errorMessage,
		type ExternalDomain,
		type ExternalRunDetail,
		type ExternalScanStatus,
		type ScanModuleInfo
	} from '#lib/api/client.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { downloadBlob } from '#lib/download.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { euro } from '#lib/scanmods.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDate, formatDateTime, m } from '#lib/i18n.ts';
	import SevBadge from './SevBadge.svelte';

	/**
	 * External scan (scanner module "external"): the domains of the tenant with their grade
	 * (A+ … F) and the report of one domain – TLS and certificate, open ports, security headers.
	 */
	let { info }: { info: ScanModuleInfo | undefined } = $props();

	let status = $state<ExternalScanStatus | undefined>();
	let detail = $state<ExternalRunDetail | undefined>();
	let failure = $state('');
	let selected = $state(page.url.searchParams.get('domain') ?? '');
	let busy = $state(false);
	let addOpen = $state(false);
	let newDomain = $state('');
	let added = $state<ExternalDomain | undefined>();
	let addFailure = $state('');

	async function load() {
		try {
			status = await call(api.GET('/external-scan'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 10_000);

	const domains = $derived(status?.domains ?? []);
	const current = $derived(
		domains.find((d) => d.domain === selected) ??
			domains.find((d) => d.last?.status === 'succeeded') ??
			domains[0]
	);
	// Report of the newest check of the chosen domain.
	$effect(() => {
		const id = current?.last?.id;
		if (!id) {
			detail = undefined;
			return;
		}
		if (detail?.id === id) return;
		void call(api.GET('/external-scan/runs/{runId}', { params: { path: { runId: id } } }))
			.then((d) => (detail = d))
			.catch(() => (detail = undefined));
	});
	const rep = $derived(detail?.report);

	const gradeTone = (g: string | undefined) =>
		g === 'A+' || g === 'A'
			? 'bg-chip-ok text-success-ink'
			: g === 'B' || g === 'C'
				? 'bg-[#fff1e6] text-[#c2410c]'
				: g
					? 'bg-chip-error text-danger-ink'
					: 'bg-chip-neutral text-ink-faint';
	const days = (d: ExternalDomain) => d.last?.daysLeft;
	function certLine(d: ExternalDomain): [string, string] {
		if (d.origin === 'pending') return [m.ext_pending(), 'text-warning-ink'];
		if (d.running) return [m.ext_running(), 'text-brand-blue'];
		if (!d.last) return [m.ext_never(), 'text-ink-faint'];
		if (d.last.status === 'failed') return [m.ext_failed(), 'text-danger-ink'];
		const n = days(d);
		if (n == null) return [m.ext_no_cert(), 'text-ink-faint'];
		if (n < 0) return [m.ext_cert_expired(), 'text-danger-ink'];
		return [m.ext_cert_days({ n }), n < 14 ? 'text-[#c2410c]' : 'text-ink-muted'];
	}

	async function scan(list: string[]) {
		busy = true;
		try {
			await call(
				api.POST('/external-scan/scans', {
					body: {
						domains: list,
						acceptPriceCents:
							info?.access.mode === 'per_scan' && !info.access.alwaysFree
								? info.access.priceCents
								: undefined
					}
				})
			);
			toasts.success(m.ext_started({ n: list.length }));
			await refresh();
		} catch (err) {
			toasts.error(m.ext_start_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function setWeekly(d: ExternalDomain, on: boolean) {
		try {
			await call(
				api.PUT('/external-scan/domains/{domain}', {
					params: { path: { domain: d.domain } },
					body: { weekly: on }
				})
			);
			toasts.success(on ? m.ext_weekly_on() : m.ext_weekly_off());
			await refresh();
		} catch (err) {
			toasts.error(m.sm_set_save_failed(), errorMessage(err));
		}
	}

	async function addDomain(e: SubmitEvent) {
		e.preventDefault();
		addFailure = '';
		busy = true;
		try {
			added = await call(
				api.POST('/external-scan/domains', { body: { domain: newDomain.trim(), weekly: false } })
			);
			selected = added.domain;
			await refresh();
		} catch (err) {
			addFailure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function verify(d: string) {
		busy = true;
		addFailure = '';
		try {
			added = await call(
				api.POST('/external-scan/domains/{domain}/verification', {
					params: { path: { domain: d } }
				})
			);
			toasts.success(m.ext_verified({ domain: d }));
			await refresh();
		} catch (err) {
			addFailure = errorMessage(err);
			if (!addOpen) toasts.error(m.ext_verify_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function remove(d: string) {
		try {
			await call(
				api.DELETE('/external-scan/domains/{domain}', { params: { path: { domain: d } } })
			);
			selected = '';
			await refresh();
		} catch (err) {
			toasts.error(m.sm_set_save_failed(), errorMessage(err));
		}
	}

	function copy(text: string) {
		void navigator.clipboard?.writeText(text);
		toasts.success(m.ext_copied());
	}

	function downloadReport() {
		if (!detail) return;
		downloadBlob(
			`externer-scan-${detail.domain}-${detail.startedAt.slice(0, 10)}.json`,
			new Blob([JSON.stringify(detail.report ?? detail, null, 2)], { type: 'application/json' })
		);
	}

	const missingHeaders = $derived((rep?.headers ?? []).filter((h) => !h.ok).length);
	const openPorts = $derived((rep?.ports ?? []).filter((p) => p.open));
	const versions = $derived(rep?.tls?.versions ?? []);
	const modern = $derived(versions.filter((v) => v.supported && /1\.[23]/.test(v.version)));
	const old = $derived(versions.filter((v) => v.supported && /1\.[01]/.test(v.version)));
	const remaining = $derived(info?.licence.kind === 'packs' ? info.licence.remaining : undefined);
	const portTone = (r: string | undefined) =>
		r === 'critical'
			? ['bg-chip-error text-danger-ink', m.sm_sev_critical()]
			: r === 'high'
				? ['bg-[#ffedd5] text-[#c2410c]', m.sm_sev_high()]
				: r === 'review'
					? ['bg-chip-warn text-[#92400e]', m.ext_port_review()]
					: ['bg-chip-ok text-success-ink', 'OK'];

	function askHeaders() {
		if (!current) return;
		assistantDock.ask(m.ext_ask({ domain: current.domain, grade: current.last?.grade ?? '' }));
	}
</script>

<div class="flex flex-col gap-3">
	{#if failure}<Notice kind="error" title={m.scans_load_failed()}>{failure}</Notice>{/if}
	{#if !status}
		{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
	{:else}
		<div class="flex min-h-0 items-start gap-4">
			<section class="card flex w-[380px] shrink-0 flex-col overflow-hidden">
				<div class="flex items-baseline justify-between gap-2 px-4 py-3">
					<b class="text-[15px]">{m.ext_domains({ n: domains.length })}</b>
					<a href="/domains" class="text-xs text-ink-muted hover:text-brand-blue">
						{m.ext_from_domains()}
					</a>
				</div>
				<ul class="flex flex-col">
					{#each domains as d (d.domain)}
						{@const [line, tone] = certLine(d)}
						{@const sel = current?.domain === d.domain}
						<li>
							<button
								type="button"
								class="flex w-full items-center gap-3 border-t border-line-soft px-4 py-2.5 text-left {sel
									? 'bg-[#f4f7fc] shadow-[inset_3px_0_0_var(--color-brand-blue)]'
									: 'hover:bg-[#fafbfd]'}"
								onclick={() => (selected = d.domain)}
							>
								<span
									class="grid size-9 shrink-0 place-items-center rounded-lg text-[15px] font-bold {gradeTone(
										d.last?.grade
									)}"
								>
									{d.last?.grade ?? '–'}
								</span>
								<span class="flex min-w-0 flex-col">
									<b class="truncate text-[13.5px]">{d.domain}</b>
									<span class="text-xs {tone}">{line}</span>
								</span>
							</button>
						</li>
					{:else}
						<li class="border-t border-line-soft px-4 py-6 text-center text-sm text-ink-muted">
							{m.ext_no_domains()}
						</li>
					{/each}
				</ul>
				{#if status.canManage}
					<button
						type="button"
						class="flex items-center gap-2 border-t border-line-soft px-4 py-3 text-[13px] font-semibold text-brand-blue hover:bg-[#fafbfd]"
						onclick={() => {
							added = undefined;
							newDomain = '';
							addFailure = '';
							addOpen = true;
						}}
					>
						<Plus class="size-4" aria-hidden="true" />{m.ext_add()}
					</button>
				{/if}
			</section>

			{#if current}
				{@const d = current}
				<div class="flex min-w-0 grow flex-col gap-3">
					<section class="card flex items-center gap-4 px-5 py-4">
						<span
							class="grid size-[68px] shrink-0 place-items-center rounded-xl font-display text-[30px] font-bold {gradeTone(
								d.last?.grade
							)}"
						>
							{d.last?.grade ?? '–'}
						</span>
						<div class="flex min-w-0 grow flex-col gap-1">
							<span class="flex flex-wrap items-center gap-2">
								<h2 class="truncate font-display text-[22px] font-bold">{d.domain}</h2>
								{#if rep?.addresses?.[0]}
									<span class="rounded-md border border-line bg-[#f8fafc] px-1.5 font-mono text-xs">
										{rep.addresses[0]}
									</span>
								{/if}
							</span>
							<span class="text-[13px] text-ink-muted">
								{#if d.origin === 'pending'}
									{m.ext_pending_long()}
								{:else if d.last}
									{m.ext_checked({
										when: formatDateTime(d.last.startedAt),
										where: d.last.mode === 'local' ? m.ext_from_local() : m.ext_from_outside(),
										n: d.last.total
									})}{d.previousGrade ? ' · ' + m.ext_previous({ grade: d.previousGrade }) : ''}
								{:else}
									{m.ext_never_long()}
								{/if}
							</span>
							{#if d.last?.status === 'failed' && d.last.error}
								<span class="text-xs text-danger-ink">{d.last.error}</span>
							{/if}
						</div>
						<div class="flex shrink-0 items-center gap-2">
							{#if detail?.report}
								<button type="button" class="btn btn-secondary" onclick={downloadReport}>
									<Download class="size-4" aria-hidden="true" />{m.sm_report()}
								</button>
							{/if}
							{#if d.origin === 'pending'}
								<button
									type="button"
									class="btn btn-primary"
									disabled={busy || !status.canManage}
									onclick={() => void verify(d.domain)}
								>
									<ShieldCheck class="size-4" aria-hidden="true" />{m.ext_verify()}
								</button>
							{:else}
								<button
									type="button"
									class="btn btn-primary"
									disabled={busy || d.running || !status.canRun || !info?.usable}
									title={info?.usable ? undefined : info?.message}
									onclick={() => void scan([d.domain])}
								>
									<RefreshCw class="size-4 {d.running ? 'animate-spin' : ''}" aria-hidden="true" />
									{d.running ? m.ext_running() : m.ext_rescan()}
								</button>
							{/if}
						</div>
					</section>

					{#if d.origin === 'pending'}
						<section class="card flex flex-col gap-2 px-5 py-4 text-[13px]">
							<b>{m.ext_txt_title()}</b>
							<span class="text-ink-muted">{m.ext_txt_text()}</span>
							<dl class="grid grid-cols-[90px_minmax(0,1fr)] gap-x-3 gap-y-1.5">
								<dt class="text-ink-muted">{m.ext_txt_name()}</dt>
								<dd class="flex items-center gap-2 font-mono text-xs">
									{d.verifyRecord}<button
										type="button"
										class="text-ink-faint hover:text-brand-blue"
										aria-label={m.ext_copy()}
										onclick={() => copy(d.verifyRecord ?? '')}
									>
										<Copy class="size-3.5" />
									</button>
								</dd>
								<dt class="text-ink-muted">{m.ext_txt_value()}</dt>
								<dd class="flex items-center gap-2 font-mono text-xs">
									con10er-verify={status.verifyToken}<button
										type="button"
										class="text-ink-faint hover:text-brand-blue"
										aria-label={m.ext_copy()}
										onclick={() => copy('con10er-verify=' + status!.verifyToken)}
									>
										<Copy class="size-3.5" />
									</button>
								</dd>
							</dl>
							{#if status.canManage}
								<button
									type="button"
									class="self-start text-xs text-danger-ink hover:underline"
									onclick={() => void remove(d.domain)}
								>
									{m.ext_remove()}
								</button>
							{/if}
						</section>
					{:else if rep}
						<div class="grid grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)] items-start gap-3">
							<div class="flex flex-col gap-3">
								<section class="card flex flex-col gap-2.5 px-5 py-4">
									<h3 class="flex items-center gap-2 text-[16px] font-bold">
										<Lock class="size-4 text-brand-blue" aria-hidden="true" />{m.ext_tls_title()}
									</h3>
									<dl class="grid grid-cols-[130px_minmax(0,1fr)] gap-x-3 gap-y-2 text-[13.5px]">
										{#if rep.certificate}
											{@const c = rep.certificate}
											<dt class="text-ink-muted">{m.ext_issuer()}</dt>
											<dd>{c.issuer || '–'}</dd>
											<dt class="text-ink-muted">{m.ext_expires()}</dt>
											<dd
												class="flex items-center gap-1.5 {c.expired
													? 'font-semibold text-danger-ink'
													: c.daysLeft < 14
														? 'font-semibold text-[#c2410c]'
														: ''}"
											>
												{#if c.expired || c.daysLeft < 14}<TriangleAlert
														class="size-4"
														aria-hidden="true"
													/>{/if}
												{formatDate(c.notAfter)} · {c.expired
													? m.ext_cert_expired()
													: m.ext_in_days({ n: c.daysLeft })}
											</dd>
											<dt class="text-ink-muted">{m.ext_hostname()}</dt>
											<dd class="flex items-center gap-1.5">
												{#if c.hostnameMatch}<Check
														class="size-4 text-success-ink"
														aria-hidden="true"
													/>{m.ext_hostname_ok()}{:else}<X
														class="size-4 text-danger-ink"
														aria-hidden="true"
													/><span class="text-danger-ink">{m.ext_hostname_bad()}</span>{/if}
											</dd>
										{/if}
										<dt class="text-ink-muted">{m.ext_protocols()}</dt>
										<dd class="flex flex-col gap-0.5">
											{#if modern.length}
												<span class="flex items-center gap-1.5">
													<Check class="size-4 text-success-ink" aria-hidden="true" />{modern
														.map((v) => v.version)
														.join(', ')}
												</span>
											{/if}
											{#if old.length}
												<span class="flex items-center gap-1.5 text-danger-ink">
													<X class="size-4" aria-hidden="true" />{m.ext_old_active({
														versions: old.map((v) => v.version.replace('TLS ', '')).join(' / ')
													})}
												</span>
											{/if}
											{#if !rep.tls?.reachable}
												<span class="text-danger-ink">{rep.tls?.error ?? m.ext_no_https()}</span>
											{/if}
											{#if rep.tls?.weakCiphers.length}
												<span class="text-xs text-[#c2410c]">
													{m.ext_weak_ciphers({ n: rep.tls.weakCiphers.length })}
												</span>
											{/if}
										</dd>
										{#if rep.certificate}
											<dt class="text-ink-muted">{m.ext_chain()}</dt>
											<dd class="flex items-center gap-1.5">
												{#if rep.certificate.chainValid}<Check
														class="size-4 text-success-ink"
														aria-hidden="true"
													/>{m.ext_chain_ok()}{:else}<X
														class="size-4 text-danger-ink"
														aria-hidden="true"
													/><span class="text-danger-ink">
														{rep.certificate.selfSigned
															? m.ext_self_signed()
															: rep.certificate.chainError || m.ext_chain_bad()}
													</span>{/if}
											</dd>
										{/if}
										{#if rep.tls?.reachable}
											<dt class="text-ink-muted">OCSP · HSTS</dt>
											<dd class="text-ink-muted">
												{rep.tls.ocspStapled ? m.ext_ocsp_yes() : m.ext_ocsp_no()} · {rep.headers.find(
													(h) => h.name === 'Strict-Transport-Security'
												)?.ok
													? m.ext_hsts_yes()
													: m.ext_hsts_no()}
											</dd>
										{/if}
									</dl>
								</section>

								<section class="card flex flex-col gap-1 px-5 py-4">
									<div class="mb-1 flex items-center justify-between">
										<h3 class="flex items-center gap-2 text-[16px] font-bold">
											<ShieldCheck
												class="size-4 text-brand-blue"
												aria-hidden="true"
											/>{m.ext_headers_title()}
										</h3>
										<span class="text-xs text-ink-muted">
											{m.ext_headers_missing({ n: missingHeaders, total: rep.headers.length })}
										</span>
									</div>
									{#each rep.headers as h (h.name)}
										<div
											class="flex items-center justify-between gap-3 border-b border-[#f1f3f7] py-2 text-[13px]"
										>
											<span class="flex items-center gap-2 font-mono">
												{#if h.ok}<Check
														class="size-4 text-success-ink"
														aria-hidden="true"
													/>{:else}<X class="size-4 text-danger-ink" aria-hidden="true" />{/if}
												{h.name}
											</span>
											<span class="text-right text-xs text-ink-muted">
												{h.ok ? m.ext_header_set() : h.note}
											</span>
										</div>
									{/each}
									<div class="mt-2 flex flex-wrap gap-2">
										<a href="/domains" class="btn btn-primary btn-sm">
											<Wrench class="size-3.5" aria-hidden="true" />{m.ext_headers_fix()}
										</a>
										<button type="button" class="btn btn-secondary btn-sm" onclick={askHeaders}>
											<Sparkles class="size-3.5" aria-hidden="true" />{m.sm_btn_assistant_fix()}
										</button>
									</div>
								</section>
							</div>

							<div class="flex flex-col gap-3">
								<section class="card flex flex-col overflow-hidden">
									<h3 class="flex items-baseline gap-2 px-5 py-3.5 text-[16px] font-bold">
										<Plug class="size-4 self-center text-brand-blue" aria-hidden="true" />
										{m.ext_ports_title()}
										<span class="text-xs font-normal text-ink-faint">
											{m.ext_ports_checked({ n: rep.ports.length })}
										</span>
									</h3>
									{#each openPorts as p (p.port)}
										{@const [tc, tl] = portTone(p.risk)}
										<div
											class="grid grid-cols-[56px_minmax(0,1fr)_minmax(0,1fr)_auto] items-center gap-2 border-t border-line-soft px-5 py-2.5 text-[13px]"
										>
											<b class="font-mono">{p.port}</b>
											<span>{p.service}</span>
											<span class="text-ink-muted">
												{p.port === 80 && rep.redirect?.toHttps ? '→ 443' : p.note}
											</span>
											<span class="rounded-full px-2 py-px text-[10.5px] font-bold uppercase {tc}">
												{tl}
											</span>
										</div>
									{:else}
										<p class="border-t border-line-soft px-5 py-4 text-sm text-ink-muted">
											{m.ext_ports_none()}
										</p>
									{/each}
								</section>
								<section
									class="flex items-start gap-2.5 rounded-xl border border-[#bae6fd] bg-[#f0f9ff] px-4 py-3 text-[13px] leading-[1.55]"
								>
									<Globe class="mt-0.5 size-4 shrink-0 text-brand-blue" aria-hidden="true" />
									<span>
										{detail?.mode === 'local'
											? m.ext_info_local()
											: m.ext_info_remote({ location: detail?.location ?? status.location ?? '' })}
										{#if remaining !== undefined && info}
											{m.ext_info_left({ n: remaining, total: info.licence.quota })}
										{/if}
										{#if info?.access.mode === 'per_scan' && !info.access.alwaysFree}
											{m.ext_info_price({ price: euro(info.access.priceCents) })}
										{/if}
									</span>
								</section>
								{#if status.canManage}
									<div class="card flex items-center gap-3 px-4 py-2.5">
										<Toggle
											checked={d.weekly}
											label={m.ext_weekly()}
											onchange={(on) => void setWeekly(d, on)}
										/>
										<div class="flex flex-col gap-px">
											<b class="text-[13px]">{m.ext_weekly()}</b>
											<span class="text-xs text-ink-faint">{m.ext_weekly_hint()}</span>
										</div>
									</div>
								{/if}
							</div>
						</div>

						{#if rep.findings.length}
							<section class="card overflow-hidden">
								<table class="data-table">
									<caption class="px-4 py-2.5 text-left text-[15px] font-bold">
										{m.ext_findings({ n: rep.findings.length })}
									</caption>
									<thead>
										<tr>
											<th scope="col">{m.sm_col_severity()}</th>
											<th scope="col">{m.ext_col_finding()}</th>
											<th scope="col">{m.sm_p_fix()}</th>
										</tr>
									</thead>
									<tbody>
										{#each rep.findings as f (f.id)}
											<tr>
												<td><SevBadge sev={f.severity} /></td>
												<td class="text-[13px]">
													<b>{f.title}</b><br /><span class="text-xs text-ink-muted">{f.why}</span>
												</td>
												<td class="text-xs text-ink-muted">{f.fix}</td>
											</tr>
										{/each}
									</tbody>
								</table>
							</section>
						{/if}
						{#if rep.reasons.length}
							<p class="text-xs text-ink-faint">
								{m.ext_grade_reasons()}: {rep.reasons.join(' · ')}
							</p>
						{/if}
					{:else if d.running}
						<div class="card p-6"><Spinner label={m.ext_running()} /></div>
					{/if}
				</div>
			{/if}
		</div>
	{/if}
</div>

<Modal bind:open={addOpen} title={m.ext_add()} size="md">
	<div class="flex flex-col gap-3 text-sm">
		{#if addFailure}<Notice kind="error">{addFailure}</Notice>{/if}
		{#if !added}
			<form id="ext-add" class="flex flex-col gap-3" onsubmit={addDomain}>
				<label class="flex flex-col gap-1.5">
					<span class="font-medium">{m.ext_domain()}</span>
					<input
						class="input font-mono"
						bind:value={newDomain}
						required
						placeholder="status.example.de"
						autocomplete="off"
					/>
				</label>
				<p class="text-xs text-ink-muted">{m.ext_add_hint()}</p>
			</form>
		{:else if added.origin === 'pending'}
			<p>{m.ext_txt_text()}</p>
			<dl class="grid grid-cols-[90px_minmax(0,1fr)] gap-x-3 gap-y-1.5">
				<dt class="text-ink-muted">{m.ext_txt_name()}</dt>
				<dd class="font-mono text-xs break-all">{added.verifyRecord}</dd>
				<dt class="text-ink-muted">{m.ext_txt_value()}</dt>
				<dd class="font-mono text-xs break-all">con10er-verify={status?.verifyToken}</dd>
			</dl>
		{:else}
			<Notice kind="success">{m.ext_added_ok({ domain: added.domain })}</Notice>
		{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (addOpen = false)}>
			{added ? m.common_close() : m.common_cancel()}
		</button>
		{#if !added}
			<button type="submit" form="ext-add" class="btn btn-primary" disabled={busy}>
				{m.ext_add_btn()}
			</button>
		{:else if added.origin === 'pending'}
			<button
				type="button"
				class="btn btn-primary"
				disabled={busy}
				onclick={() => added && void verify(added.domain)}
			>
				<ShieldCheck class="size-4" aria-hidden="true" />{m.ext_verify()}
			</button>
		{/if}
	{/snippet}
</Modal>
