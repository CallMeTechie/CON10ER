<script lang="ts">
	import { untrack } from 'svelte';
	import { ingress, itext } from '#lib/ingress.svelte.ts';
	import { ExternalLink } from '@lucide/svelte';
	import Modal from '#lib/components/Modal.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { ago } from '#lib/gatecontrol.ts';
	import type { Gateway, ProxyRoute, ProxyRouteInput, ProxySettings } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	let {
		open = $bindable(false),
		route,
		preset,
		hosts,
		onsaved
	}: {
		open?: boolean;
		/** Route to edit; undefined creates a new one. */
		route?: ProxyRoute;
		/** Target of a new route (e.g. a Kubernetes Service, M31). */
		preset?: { environmentId: string; project: string; service: string; port?: number };
		hosts: Gateway[];
		onsaved: () => void;
	} = $props();

	const uid = $props.id();
	const usable = $derived(hosts.filter((h) => session.canEnv('proxy:manage', h.environmentId)));

	let envId = $state('');
	let kind = $state<'http' | 'tcp'>('http');
	let hostname = $state('');
	let path = $state('');
	let entryPort = $state('');
	let targetKind = $state<'service' | 'ui'>('service');
	let project = $state('');
	let service = $state('');
	let port = $state('');
	let tls = $state<'auto' | 'none'>('auto');
	let ipAllow = $state('');
	let routeLogin = $state(false);
	let backendHttps = $state(false);
	let enabled = $state(true);
	let stripPrefix = $state(false);
	let aliases = $state('');
	let redirectAliases = $state(true);
	let waf = $state(false);
	let settings = $state<ProxySettings | undefined>();
	let gcUiUrl = $state<string | undefined>();
	let retrying = $state(false);
	let projects = $state<string[]>([]);
	let error = $state('');
	let busy = $state(false);

	// Fill the form whenever the dialog opens. Only `open` is tracked: the
	// parent page refreshes hosts and routes every few seconds, and tracking
	// them reset what the user had typed (project, service, port).
	$effect(() => {
		if (!open) return;
		untrack(fill);
	});

	// The hosts may arrive after the dialog opened: pick the first usable one
	// then, without touching anything the user already chose.
	$effect(() => {
		const first = usable[0];
		if (open && !envId && first) envId = first.environmentId;
	});

	function fill() {
		const r = route;
		envId = r?.environmentId ?? preset?.environmentId ?? usable[0]?.environmentId ?? '';
		kind = r?.kind ?? 'http';
		hostname = r?.hostname ?? '';
		path = r?.pathPrefix ?? '';
		entryPort = r?.entryPort ? String(r.entryPort) : '';
		targetKind = r?.target.kind ?? 'service';
		project = r?.target.project ?? preset?.project ?? '';
		service = r?.target.service ?? preset?.service ?? '';
		port = r?.target.port ? String(r.target.port) : preset?.port ? String(preset.port) : '';
		tls = r?.tls ?? 'auto';
		ipAllow = r?.ipAllow.join(', ') ?? '';
		routeLogin = r?.routeLogin ?? false;
		backendHttps = r?.backendHttps ?? false;
		enabled = r?.enabled ?? true;
		stripPrefix = r?.stripPrefix ?? false;
		aliases = r?.aliases?.join(', ') ?? '';
		redirectAliases = r?.redirectAliases ?? true;
		waf = r?.waf ?? false;
		error = '';
		// WAF and TLS for TCP depend on the license and the contract version of GateControl.
		Promise.all([
			call(api.GET('/proxy/settings')),
			call(api.GET('/gatecontrol')).catch(() => undefined)
		])
			.then(([s, c]) => {
				settings = s;
				gcUiUrl = c?.uiUrl;
				if (!r) waf = !!s.defaults.waf && !!s.wafLicensed && !!s.wafSupported;
			})
			.catch(() => (settings = undefined));
	}

	// CON10ER Edge (M30) has no WAF but terminates TLS for TCP itself.
	const edgeMode = $derived(ingress.value?.mode === 'edge');
	/** GateControl is the entrance (or not known yet): WAF and protection live in GateControl. */
	const gcMode = $derived(!ingress.value || ingress.value.mode === 'gatecontrol');
	$effect(() => {
		void ingress.load();
	});
	const wafUsable = $derived(gcMode && !!settings?.wafLicensed && !!settings?.wafSupported);
	// With Edge a valid wildcard certificate *.domain may cover the hostname.
	let wildcards = $state<{ domain: string; state: string }[]>([]);
	$effect(() => {
		if (!open || !edgeMode) return;
		call(api.GET('/edge/wildcards'))
			.then((l) => (wildcards = l.items))
			.catch(() => (wildcards = []));
	});
	const wildcard = $derived.by(() => {
		const h = hostname.trim().toLowerCase();
		const parent = h.slice(h.indexOf('.') + 1);
		return wildcards.find(
			(w) =>
				(w.state === 'valid' || w.state === 'expiring') && (w.domain === parent || w.domain === h)
		);
	});
	// TLS by GateControl for TCP routes needs contract V0.2 (the same capability as the WAF switch).
	const tcpTlsUsable = $derived(edgeMode || !!settings?.wafSupported);
	const protectionUrl = $derived(route?.sync.uiUrl ?? gcUiUrl);
	const protectionActive = $derived.by(() => {
		const p = route?.protection;
		if (!p) return '';
		return [
			p.routeAuth ? m.gc_rd_prot_login({ method: methodLabel(p.routeAuth) }) : '',
			p.waf ? 'WAF' : '',
			p.ipFilter ? m.gc_rd_prot_ip() : '',
			p.rateLimit ? m.gc_rd_prot_rate() : '',
			p.botBlocker ? m.gc_rd_prot_bots() : ''
		]
			.filter(Boolean)
			.join(', ');
	});

	function methodLabel(method: string): string {
		switch (method) {
			case 'password':
				return m.gc_rd_method_password();
			case 'email':
				return m.gc_rd_method_email();
			case 'totp':
				return 'TOTP';
			default:
				return method;
		}
	}

	async function retryCert() {
		if (!route?.certificate.name) return;
		retrying = true;
		try {
			await call(
				api.POST('/proxy/certificates/{name}/retry', {
					params: { path: { name: route.certificate.name } }
				})
			);
			toasts.success(m.px_cert_renew_started({ name: route.certificate.name }));
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			retrying = false;
		}
	}

	// The platform of the chosen host (M31): Compose projects, swarm stacks or namespaces.
	const runtime = $derived(hosts.find((h) => h.environmentId === envId)?.runtime ?? 'docker');
	let kubeServices = $state<{ namespace: string; name: string }[]>([]);
	const services = $derived(
		runtime === 'kubernetes'
			? [...new Set(kubeServices.filter((s) => s.namespace === project).map((s) => s.name))]
			: []
	);

	// Projects found on the chosen host, as suggestions.
	$effect(() => {
		const id = envId;
		const rt = runtime;
		if (!open || !id) return;
		const params = { params: { path: { envId: id } } };
		if (rt === 'kubernetes') {
			call(api.GET('/environments/{envId}/kubernetes/services', params))
				.then((r) => {
					kubeServices = r.services.map((s) => ({ namespace: s.namespace, name: s.name }));
					projects = [...new Set(kubeServices.map((s) => s.namespace))].sort();
				})
				.catch(() => (projects = []));
		} else if (rt === 'swarm') {
			call(api.GET('/environments/{envId}/swarm/stacks', params))
				.then((list) => (projects = list.map((s) => s.name).sort()))
				.catch(() => (projects = []));
		} else {
			call(api.GET('/environments/{envId}/containers', params))
				.then((list) => {
					projects = [...new Set(list.map((c) => c.stack).filter((s): s is string => !!s))].sort();
				})
				.catch(() => (projects = []));
		}
	});

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		error = '';
		const body: ProxyRouteInput = {
			environmentId: envId,
			kind,
			hostname: hostname.trim(),
			target:
				targetKind === 'ui'
					? { kind: 'ui' }
					: {
							kind: 'service',
							project: project.trim(),
							service: service.trim(),
							port: Number(port)
						},
			tls: kind === 'tcp' && !tcpTlsUsable ? 'none' : tls,
			enabled,
			ipAllow: ipAllow
				.split(/[\s,]+/)
				.map((s) => s.trim())
				.filter(Boolean)
		};
		if (kind === 'http') {
			if (path.trim()) {
				body.pathPrefix = path.trim();
				body.stripPrefix = stripPrefix;
			}
			const names = aliases
				.split(/[\s,;]+/)
				.map((a) => a.trim())
				.filter(Boolean);
			if (!path.trim() && names.length) {
				body.aliases = names;
				body.redirectAliases = redirectAliases;
			}
			if (backendHttps) body.backendHttps = true;
			body.routeLogin = routeLogin;
			if (wafUsable) body.waf = waf;
		} else {
			body.entryPort = Number(entryPort);
		}
		if (route?.source) body.source = route.source;
		try {
			if (route) {
				await call(
					api.PUT('/proxy/routes/{routeId}', { params: { path: { routeId: route.id } }, body })
				);
				toasts.success(m.px_route_updated({ host: body.hostname }));
			} else {
				await call(api.POST('/proxy/routes', { body }));
				toasts.success(m.px_route_created({ host: body.hostname }));
			}
			open = false;
			onsaved();
		} catch (err) {
			error = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={route ? m.px_route_edit() : m.px_route_new()} size="form">
	{#if !usable.length}
		<p class="text-sm text-ink-muted">{m.px_route_no_hosts()}</p>
	{:else}
		<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={save} novalidate>
			{#if route}
				{@const st = route.sync.status}
				{#if st === 'conflict' || st === 'error'}
					<div
						class="flex flex-col gap-1 rounded-lg border border-[#f6ddb0] bg-[#fffaf0] px-3 py-2.5 text-[13px]"
						role="status"
					>
						<b class="text-[#92400e]">
							{st === 'conflict' ? itext('gc_rd_conflict') : itext('gc_rd_sync_error')}
						</b>
						<span>{route.sync.message ?? ''}</span>
						{#if route.sync.uiUrl}
							<a
								href={route.sync.uiUrl}
								target="_blank"
								rel="noopener noreferrer"
								class="font-semibold text-brand-blue"
							>
								{m.gc_conflict_view()}
							</a>
						{/if}
					</div>
				{:else}
					<p class="flex flex-wrap items-center gap-1.5 text-xs text-ink-muted" role="status">
						<span
							class="size-[7px] rounded-full {st === 'applied' || st === 'unchanged'
								? 'bg-dot-ok'
								: 'bg-dot-neutral'}"
							aria-hidden="true"
						></span>
						{st === 'applied' || st === 'unchanged'
							? itext('gc_rd_synced', { ago: ago(route.sync.syncedAt) })
							: itext('gc_rd_not_synced')}
						{#if route.sync.message && st !== 'applied' && st !== 'unchanged'}
							· {route.sync.message}
						{/if}
					</p>
				{/if}
				{#if route.certificate.status === 'failed'}
					<p class="flex flex-wrap items-center gap-2 text-xs text-danger-ink">
						{m.px_cert_failed()}{route.certificate.error ? `: ${route.certificate.error}` : ''}
						<button
							type="button"
							class="font-semibold text-brand-blue"
							disabled={retrying}
							onclick={retryCert}
						>
							{m.gc_rd_cert_retry()}
						</button>
					</p>
				{/if}
			{/if}
			<div class="grid gap-3 sm:grid-cols-2">
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{itext('px_route_host')}</span>
					<select class="input" bind:value={envId}>
						{#each usable as h (h.environmentId)}
							<option value={h.environmentId}>{h.environmentName}</option>
						{/each}
					</select>
				</label>
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.px_route_kind()}</span>
					<select
						class="input"
						bind:value={kind}
						onchange={() => (tls = kind === 'tcp' ? 'none' : 'auto')}
					>
						<option value="http">{m.px_route_kind_http()}</option>
						<option value="tcp">{m.px_route_kind_tcp()}</option>
					</select>
				</label>
			</div>
			<div class="grid gap-3 sm:grid-cols-[2fr_1fr]">
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.px_route_hostname()}</span>
					<input
						class="input font-mono text-[13px]"
						bind:value={hostname}
						placeholder="app.example.de"
						autocomplete="off"
						spellcheck="false"
						required
					/>
				</label>
				{#if kind === 'http'}
					<label class="flex flex-col gap-1.5">
						<span class="text-xs font-semibold text-ink-muted">{m.px_route_path()}</span>
						<input
							class="input font-mono text-[13px]"
							bind:value={path}
							placeholder="/api"
							autocomplete="off"
						/>
					</label>
				{:else}
					<label class="flex flex-col gap-1.5">
						<span class="text-xs font-semibold text-ink-muted">{m.px_route_entry_port()}</span>
						<input class="input" bind:value={entryPort} inputmode="numeric" placeholder="8883" />
					</label>
				{/if}
			</div>
			{#if kind === 'http' && !path.trim()}
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.v041_aliases_label()}</span>
					<input
						class="input font-mono text-[13px]"
						bind:value={aliases}
						placeholder={m.v041_aliases_placeholder({
							host: hostname.trim().replace(/^www\./, '') || 'example.de'
						})}
						autocomplete="off"
						spellcheck="false"
					/>
					<span class="text-xs text-ink-muted">{m.v041_rd_aliases_hint()}</span>
				</label>
				{#if aliases.trim()}
					<label class="flex items-center gap-2 text-sm">
						<input type="checkbox" bind:checked={redirectAliases} />
						{m.v041_aliases_redirect({ host: hostname.trim() || '…' })}
					</label>
				{/if}
			{/if}
			{#if kind === 'http' && path.trim()}
				<label class="flex items-start gap-2 text-sm">
					<input type="checkbox" class="mt-1" bind:checked={stripPrefix} />
					<span>
						{m.gc_strip_prefix()}
						<span class="block text-xs text-ink-muted">
							{m.gc_strip_prefix_hint({ path: path.trim() })}
						</span>
					</span>
				</label>
			{/if}
			<fieldset class="flex flex-col gap-2">
				<legend class="mb-1.5 text-xs font-semibold text-ink-muted">{m.px_route_target()}</legend>
				<div class="flex flex-wrap gap-4 text-sm">
					<label class="flex items-center gap-2">
						<input
							type="radio"
							bind:group={targetKind}
							value="service"
						/>{m.px_route_target_service()}
					</label>
					{#if kind === 'http'}
						<label class="flex items-center gap-2">
							<input type="radio" bind:group={targetKind} value="ui" />{m.px_route_target_ui()}
						</label>
					{/if}
				</div>
				{#if targetKind === 'service'}
					<div class="grid gap-3 sm:grid-cols-3">
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">
								{runtime === 'kubernetes'
									? m.plat_route_namespace()
									: runtime === 'swarm'
										? m.plat_route_stack()
										: m.px_route_project()}
							</span>
							<input class="input" bind:value={project} list="{uid}-projects" autocomplete="off" />
							<datalist id="{uid}-projects">
								{#each projects as p (p)}<option value={p}></option>{/each}
							</datalist>
						</label>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.px_route_service()}</span>
							<input class="input" bind:value={service} list="{uid}-services" autocomplete="off" />
							<datalist id="{uid}-services">
								{#each services as sv (sv)}<option value={sv}></option>{/each}
							</datalist>
						</label>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">
								{runtime === 'kubernetes' ? m.plat_route_svc_port() : m.px_route_port()}
							</span>
							<input class="input" bind:value={port} inputmode="numeric" placeholder="8080" />
						</label>
					</div>
					{#if runtime === 'kubernetes' || runtime === 'swarm'}
						<p class="text-xs text-ink-muted">
							{runtime === 'kubernetes' ? m.plat_route_k8s_hint() : m.plat_route_swarm_hint()}
						</p>
					{/if}
				{/if}
			</fieldset>
			<label class="flex flex-col gap-1.5">
				<span class="text-xs font-semibold text-ink-muted">
					{kind === 'tcp' ? m.gc_rd_tls_tcp() : m.px_route_tls()}
				</span>
				<select class="input" bind:value={tls} disabled={kind === 'tcp' && !tcpTlsUsable}>
					{#if kind === 'tcp'}
						<option value="none">{m.gc_rd_tls_tcp_none()}</option>
						<option value="auto">{itext('gc_rd_tls_tcp_auto')}</option>
					{:else}
						<option value="auto">
							{edgeMode && wildcard
								? m.v041_rd_tls_wildcard({ name: `*.${wildcard.domain}` })
								: itext('gc_rd_tls_auto')}
						</option>
						<option value="none">{m.px_route_tls_none()}</option>
					{/if}
				</select>
				{#if kind === 'tcp'}
					<span class="text-xs text-ink-muted">
						{tcpTlsUsable ? itext('gc_rd_tls_tcp_hint') : itext('gc_rd_tls_tcp_old')}
					</span>
				{/if}
			</label>
			<label class="flex flex-col gap-1.5">
				<span class="text-xs font-semibold text-ink-muted">{m.px_route_ip_allow()}</span>
				<input
					class="input font-mono text-[13px]"
					bind:value={ipAllow}
					placeholder="10.0.0.0/8, 203.0.113.7"
					autocomplete="off"
				/>
				<span class="text-xs text-ink-muted">{m.px_route_ip_allow_hint()}</span>
			</label>
			{#if kind === 'http'}
				<fieldset class="flex flex-col gap-2 rounded-lg border border-line-soft px-3 py-2.5">
					<legend class="px-1 text-xs font-semibold text-ink-muted">{m.gc_rd_protection()}</legend>
					<label class="flex items-center gap-2 text-sm">
						<input type="checkbox" bind:checked={routeLogin} />{itext('gcb_route_login')}
					</label>
					{#if !gcMode}
						<span class="text-xs text-ink-muted">{m.edge_waf_none()}</span>
						<a
							href="/domains/route-login"
							class="self-start text-[13px] font-semibold text-brand-blue"
						>
							{m.rl_label()} ›
						</a>
					{:else}
						<label class="flex items-start gap-2 text-sm">
							<input type="checkbox" class="mt-1" bind:checked={waf} disabled={!wafUsable} />
							<span>
								{m.gc_rd_waf()}
								{#if !wafUsable}
									<span class="block text-xs text-ink-muted">
										{settings?.wafLicensed === false ? m.gc_def_waf_license() : m.gc_def_waf_old()}
									</span>
								{/if}
							</span>
						</label>
					{/if}
					{#if gcMode}
						<span class="text-xs text-ink-muted">
							{m.gc_rd_protection_hint()}
							{#if protectionActive}{m.gc_rd_protection_active({ list: protectionActive })}{/if}
						</span>
					{/if}
					{#if protectionUrl && gcMode}
						<a
							href={protectionUrl}
							target="_blank"
							rel="noopener noreferrer"
							class="inline-flex items-center gap-1.5 self-start text-[13px] font-semibold text-brand-blue"
						>
							{m.gc_rd_protection_link()}<ExternalLink class="size-[13px]" aria-hidden="true" />
						</a>
					{/if}
				</fieldset>
				<label class="flex items-center gap-2 text-sm">
					<input type="checkbox" bind:checked={backendHttps} />{m.px_route_backend_https()}
				</label>
			{/if}
			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" bind:checked={enabled} />{m.px_route_enabled()}
			</label>
			{#if !route}<p class="text-xs text-ink-muted">{itext('gc_rd_no_gateway_note')}</p>{/if}
			{#if error}<p class="text-sm text-danger-ink" role="alert">{error}</p>{/if}
		</form>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		{#if usable.length}
			<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={busy}>
				{m.common_save()}
			</button>
		{/if}
	{/snippet}
</Modal>
