<script lang="ts">
	import Modal from '#lib/components/Modal.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import type { ProxyHost, ProxyRoute, ProxyRouteInput } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	let {
		open = $bindable(false),
		route,
		hosts,
		onsaved
	}: {
		open?: boolean;
		/** Route to edit; undefined creates a new one. */
		route?: ProxyRoute;
		hosts: ProxyHost[];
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
	let tls = $state<'auto' | 'http01' | 'dns01' | 'none'>('auto');
	let certDomain = $state('');
	let ipAllow = $state('');
	let authUser = $state('');
	let authPassword = $state('');
	let removeAuth = $state(false);
	let backendHttps = $state(false);
	let enabled = $state(true);
	let projects = $state<string[]>([]);
	let error = $state('');
	let busy = $state(false);

	// Fill the form whenever the dialog opens.
	$effect(() => {
		if (!open) return;
		const r = route;
		envId = r?.environmentId ?? usable[0]?.environmentId ?? '';
		kind = r?.kind ?? 'http';
		hostname = r?.hostname ?? '';
		path = r?.pathPrefix ?? '';
		entryPort = r?.entryPort ? String(r.entryPort) : '';
		targetKind = r?.target.kind ?? 'service';
		project = r?.target.project ?? '';
		service = r?.target.service ?? '';
		port = r?.target.port ? String(r.target.port) : '';
		tls = r?.tls ?? 'auto';
		certDomain = r?.certDomain ?? '';
		ipAllow = r?.ipAllow.join(', ') ?? '';
		authUser = authPassword = '';
		removeAuth = false;
		backendHttps = r?.backendHttps ?? false;
		enabled = r?.enabled ?? true;
		error = '';
	});

	// Projects found on the chosen host, as suggestions.
	$effect(() => {
		const id = envId;
		if (!open || !id) return;
		call(api.GET('/environments/{envId}/containers', { params: { path: { envId: id } } }))
			.then((list) => {
				projects = [...new Set(list.map((c) => c.stack).filter((s): s is string => !!s))].sort();
			})
			.catch(() => (projects = []));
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
			tls,
			enabled,
			ipAllow: ipAllow
				.split(/[\s,]+/)
				.map((s) => s.trim())
				.filter(Boolean)
		};
		if (kind === 'http') {
			if (path.trim()) body.pathPrefix = path.trim();
			if (backendHttps) body.backendHttps = true;
		} else {
			body.entryPort = Number(entryPort);
		}
		if (certDomain.trim()) body.certDomain = certDomain.trim();
		if (route?.source) body.source = route.source;
		if (authUser.trim()) body.basicAuth = [{ username: authUser.trim(), password: authPassword }];
		else if (removeAuth || !route) body.basicAuth = route ? [] : undefined;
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
			<div class="grid gap-3 sm:grid-cols-2">
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.px_route_host()}</span>
					<select class="input" bind:value={envId}>
						{#each usable as h (h.environmentId)}
							<option value={h.environmentId}>{h.environmentName}</option>
						{/each}
					</select>
				</label>
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.px_route_kind()}</span>
					<select class="input" bind:value={kind}>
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
							<span class="text-xs font-semibold text-ink-muted">{m.px_route_project()}</span>
							<input class="input" bind:value={project} list="{uid}-projects" autocomplete="off" />
							<datalist id="{uid}-projects">
								{#each projects as p (p)}<option value={p}></option>{/each}
							</datalist>
						</label>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.px_route_service()}</span>
							<input class="input" bind:value={service} autocomplete="off" />
						</label>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.px_route_port()}</span>
							<input class="input" bind:value={port} inputmode="numeric" placeholder="8080" />
						</label>
					</div>
				{/if}
			</fieldset>
			<div class="grid gap-3 sm:grid-cols-2">
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.px_route_tls()}</span>
					<select class="input" bind:value={tls}>
						<option value="auto">{m.px_route_tls_auto()}</option>
						<option value="http01">{m.px_route_tls_http01()}</option>
						<option value="dns01">{m.px_route_tls_dns01()}</option>
						<option value="none">{m.px_route_tls_none()}</option>
					</select>
				</label>
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.px_route_cert_domain()}</span>
					<input
						class="input font-mono text-[13px]"
						bind:value={certDomain}
						placeholder="*.example.de"
						autocomplete="off"
						disabled={tls === 'none' || tls === 'http01'}
					/>
					<span class="text-xs text-ink-muted">{m.px_route_cert_domain_hint()}</span>
				</label>
			</div>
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
				<fieldset class="flex flex-col gap-2">
					<legend class="mb-1.5 text-xs font-semibold text-ink-muted">
						{m.px_route_basic_auth()}
					</legend>
					{#if route?.basicAuthUsers.length}
						<p class="text-xs text-ink-muted">
							{m.px_route_basic_keep({ users: route.basicAuthUsers.join(', ') })}
						</p>
						<label class="flex items-center gap-2 text-sm">
							<input type="checkbox" bind:checked={removeAuth} />{m.px_route_basic_remove()}
						</label>
					{/if}
					<div class="grid gap-3 sm:grid-cols-2">
						<input
							class="input"
							bind:value={authUser}
							aria-label={m.px_route_basic_user()}
							placeholder={m.px_route_basic_user()}
							autocomplete="off"
						/>
						<input
							class="input"
							type="password"
							bind:value={authPassword}
							aria-label={m.px_route_basic_password()}
							placeholder={m.px_route_basic_password()}
							autocomplete="new-password"
						/>
					</div>
				</fieldset>
				<label class="flex items-center gap-2 text-sm">
					<input type="checkbox" bind:checked={backendHttps} />{m.px_route_backend_https()}
				</label>
			{/if}
			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" bind:checked={enabled} />{m.px_route_enabled()}
			</label>
			{#if !route}<p class="text-xs text-ink-muted">{m.px_route_proxy_auto()}</p>{/if}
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
