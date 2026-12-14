<script lang="ts">
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import MiniSwitch from '#lib/components/domains/MiniSwitch.svelte';
	import ProxyHostCard from '#lib/components/domains/ProxyHostCard.svelte';
	import TunnelCard from '#lib/components/domains/TunnelCard.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import type {
		ProxyAccessEntry,
		ProxyHost,
		ProxyRoute,
		ProxySettings,
		ProxyTunnel
	} from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const uid = $props.id();
	let hosts = $state<ProxyHost[] | undefined>();
	let routes = $state<ProxyRoute[]>([]);
	let settings = $state<ProxySettings | undefined>();
	let tunnels = $state<ProxyTunnel[]>([]);
	let failure = $state('');
	let logHost = $state('');
	let logProject = $state('');
	let entries = $state<ProxyAccessEntry[]>([]);
	let busy = $state(false);

	// Setup dialog.
	let setupHost = $state<ProxyHost | undefined>();
	let setupOpen = $state(false);
	let httpPort = $state('80');
	let httpsPort = $state('443');
	let setupError = $state('');
	// Remove dialog.
	let removeHost = $state<ProxyHost | undefined>();
	let removeOpen = $state(false);
	let removeData = $state(false);
	// Defaults form.
	let upload = $state('');
	let logDays = $state('');

	const canManageAny = $derived(canAnywhere('proxy:manage'));
	const canManageGlobal = $derived(session.can('proxy:manage'));

	useBreadcrumbs(() => [{ label: m.px_title(), href: '/domains' }, { label: m.px_tab_proxy() }]);

	async function load() {
		try {
			[hosts, routes, settings, tunnels] = await Promise.all([
				call(api.GET('/proxy/hosts')),
				call(api.GET('/proxy/routes')),
				call(api.GET('/proxy/settings')),
				call(api.GET('/proxy/tunnels'))
			]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 10_000);

	$effect(() => {
		if (!settings) return;
		upload = String(settings.defaults.maxUploadMb);
		logDays = String(settings.defaults.accessLogDays);
	});

	const running = $derived((hosts ?? []).filter((h) => h.state === 'running'));
	// Hosts that cannot be reached come last; the working proxies stay at the top.
	const sortedHosts = $derived(
		[...(hosts ?? [])].sort(
			(a, b) => Number(a.state === 'unreachable') - Number(b.state === 'unreachable')
		)
	);
	// The access log follows the busiest running proxy unless one is chosen.
	$effect(() => {
		if (running.length && !running.some((h) => h.environmentId === logHost)) {
			logHost =
				[...running].sort((a, b) => (b.requestsPerMinute ?? 0) - (a.requestsPerMinute ?? 0))[0]
					?.environmentId ?? '';
		}
	});
	const logProjects = $derived(
		[
			...new Set(
				routes
					.filter((r) => r.environmentId === logHost && r.target.project)
					.map((r) => r.target.project as string)
			)
		].sort()
	);

	async function loadLog() {
		if (!logHost) {
			entries = [];
			return;
		}
		try {
			const res = await call(
				api.GET('/environments/{envId}/proxy/access-log', {
					params: {
						path: { envId: logHost },
						query: { limit: 8, ...(logProject ? { project: logProject } : {}) }
					}
				})
			);
			entries = res.entries;
		} catch {
			entries = [];
		}
	}
	const refreshLog = usePolling(loadLog, 3_000);
	$effect(() => {
		void logHost;
		void logProject;
		void refreshLog();
	});

	function openSetup(h: ProxyHost) {
		setupHost = h;
		httpPort = String(h.httpPort || 80);
		httpsPort = String(h.httpsPort || 443);
		setupError = '';
		setupOpen = true;
	}

	async function configure(
		h: ProxyHost,
		enabled: boolean,
		ports?: { http: number; https: number }
	) {
		busy = true;
		try {
			await call(
				api.PUT('/environments/{envId}/proxy', {
					params: { path: { envId: h.environmentId } },
					body: {
						enabled,
						httpPort: ports?.http ?? h.httpPort,
						httpsPort: ports?.https ?? h.httpsPort
					}
				})
			);
			toasts.success(m.px_setup_saved({ host: h.environmentName }));
			await refresh();
			return true;
		} catch (err) {
			if (ports) setupError = errorMessage(err);
			else toasts.error(errorMessage(err));
			return false;
		} finally {
			busy = false;
		}
	}

	async function saveSetup(e: SubmitEvent) {
		e.preventDefault();
		if (!setupHost || busy) return;
		if (await configure(setupHost, true, { http: Number(httpPort), https: Number(httpsPort) }))
			setupOpen = false;
	}

	async function remove() {
		const h = removeHost;
		if (!h) return;
		busy = true;
		try {
			await call(
				api.DELETE('/environments/{envId}/proxy', {
					params: { path: { envId: h.environmentId }, query: { removeData } }
				})
			);
			toasts.success(m.px_removed({ host: h.environmentName }));
			removeOpen = false;
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function toggleTunnel(t: ProxyTunnel, enabled: boolean) {
		busy = true;
		try {
			await call(
				api.PUT('/environments/{envId}/proxy/tunnel/enabled', {
					params: { path: { envId: t.environmentId } },
					body: { enabled }
				})
			);
			toasts.success(
				enabled
					? m.tun_enabled_toast({ host: t.environmentName })
					: m.tun_disabled_toast({ host: t.environmentName })
			);
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function reloadAll() {
		busy = true;
		try {
			const res = await call(api.POST('/proxy/reload', { body: {} }));
			toasts.success(m.px_reload_started({ count: res.hosts }));
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function saveDefaults(patch: Partial<ProxySettings['defaults']>) {
		if (!settings) return;
		const defaults = { ...settings.defaults, ...patch };
		if (!Number.isFinite(defaults.maxUploadMb) || !Number.isFinite(defaults.accessLogDays)) {
			toasts.error(m.px_def_invalid());
			return;
		}
		try {
			settings = await call(api.PUT('/proxy/settings', { body: { defaults } }));
			toasts.success(m.px_def_saved());
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	function numberOf(v: string): number {
		const n = parseInt(v.replace(/[^\d]/g, ''), 10);
		return Number.isNaN(n) ? NaN : n;
	}

	function time(t: string): string {
		return new Date(t).toLocaleTimeString('de-DE', { hour12: false });
	}
	function statusColor(s: number): string {
		if (s >= 500 || s === 403) return 'text-[#f87171]';
		if (s >= 400) return 'text-[#fbbf24]';
		if (s >= 300) return 'text-[#94a3b8]';
		return 'text-[#5eead4]';
	}
	function pad(s: string, n: number): string {
		return s.length >= n ? s.slice(0, n - 1) + '…' : s.padEnd(n);
	}
	function upstream(e: ProxyAccessEntry): string {
		if (e.note === 'redirect') return m.px_log_redirect();
		if (e.note === 'ip_denied') return m.px_log_ip_denied();
		return e.target ?? '–';
	}
	function line(e: ProxyAccessEntry): string {
		const req = e.note === 'redirect' ? `${e.method} http://…` : `${e.method} ${e.path}`;
		return `${pad(e.host, 25)}${pad(req, 21)}${pad(upstream(e), 21)}${e.durationMs} ms`;
	}
	const logHostName = $derived(hosts?.find((h) => h.environmentId === logHost)?.environmentName);
</script>

<svelte:head><title>{m.px_tab_proxy()} · {m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-[18px]">
	<PageHeader title={m.px_title()} subtitle={m.px_proxy_subtitle()}>
		{#snippet actions()}
			{#if canManageAny}
				<button type="button" class="btn btn-secondary h-10" disabled={busy} onclick={reloadAll}>
					{m.px_reload_all()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>
	<DomainsNav />

	{#if failure}<p class="card p-4 text-sm text-danger-ink" role="alert">{failure}</p>{/if}

	{#if !hosts || !settings}
		{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
	{:else}
		<div class="grid items-start gap-4 xl:grid-cols-[minmax(0,1.6fr)_minmax(300px,1fr)]">
			<div class="flex min-w-0 flex-col gap-4">
				<div class="grid gap-4 md:grid-cols-2">
					{#each sortedHosts as h (h.environmentId)}
						<ProxyHostCard
							host={h}
							onsetup={openSetup}
							ontoggle={(x, on) => configure(x, on)}
							onremove={(x) => {
								removeHost = x;
								removeData = false;
								removeOpen = true;
							}}
						/>
					{/each}
				</div>
				<section
					aria-labelledby="{uid}-log"
					class="flex flex-col overflow-hidden rounded-xl bg-brand-anthracite"
				>
					<div
						class="flex flex-wrap items-center justify-between gap-2 border-b border-nav-line px-4 py-3 text-[#e2e8f0]"
					>
						<b id="{uid}-log" class="text-sm">
							{logHostName ? m.px_log_title({ host: logHostName }) : m.px_log_title({ host: '–' })}
						</b>
						<span class="flex items-center gap-2 text-xs text-nav-muted">
							<span class="size-2 rounded-full bg-brand-mint" aria-hidden="true"></span>
							{m.px_log_live()} ·
							<select
								class="log-select"
								aria-label={m.px_log_host_label()}
								bind:value={logHost}
								hidden={running.length < 2}
							>
								{#each running as h (h.environmentId)}
									<option value={h.environmentId}>{h.environmentName}</option>
								{/each}
							</select>
							<select
								class="log-select"
								aria-label={m.px_log_filter_label()}
								bind:value={logProject}
							>
								<option value="">{m.px_log_filter({ project: m.px_log_all_projects() })}</option>
								{#each logProjects as p (p)}
									<option value={p}>{m.px_log_filter({ project: p })}</option>
								{/each}
							</select>
						</span>
					</div>
					<div
						class="flex flex-col overflow-x-auto px-4 py-3 font-mono text-xs leading-[1.8] text-nav-ink"
					>
						{#each entries as e, i (e.time + i)}
							<span class="whitespace-pre">
								{time(e.time)} <span class={statusColor(e.status)}>{e.status}</span>
								{line(e)}
							</span>
						{:else}
							<span class="text-nav-muted">
								{running.length ? m.px_log_empty() : m.px_log_no_proxy()}
							</span>
						{/each}
					</div>
				</section>
			</div>
			<div class="flex flex-col gap-4">
				<section class="card flex flex-col gap-3.5 rounded-xl p-5" aria-labelledby="{uid}-def">
					<h2 id="{uid}-def" class="font-display text-base font-bold">{m.px_defaults_title()}</h2>
					<MiniSwitch
						checked={settings.defaults.redirectHttps}
						title={m.px_def_redirect()}
						hint={m.px_def_redirect_hint()}
						disabled={!canManageGlobal}
						onchange={(on) => saveDefaults({ redirectHttps: on })}
					/>
					<MiniSwitch
						checked={settings.defaults.hsts}
						title={m.px_def_hsts()}
						hint={m.px_def_hsts_hint()}
						disabled={!canManageGlobal}
						onchange={(on) => saveDefaults({ hsts: on })}
					/>
					<MiniSwitch
						checked={settings.defaults.securityHeaders}
						title={m.px_def_headers()}
						hint={m.px_def_headers_hint()}
						disabled={!canManageGlobal}
						onchange={(on) => saveDefaults({ securityHeaders: on })}
					/>
					<div class="grid grid-cols-2 gap-3">
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.px_def_upload()}</span>
							<input
								class="input"
								value={upload === '0'
									? m.px_def_upload_unlimited()
									: m.px_def_upload_value({ mb: upload })}
								disabled={!canManageGlobal}
								onchange={(e) => {
									const v = e.currentTarget.value;
									saveDefaults({ maxUploadMb: /^\D*$/.test(v) ? 0 : numberOf(v) });
								}}
							/>
						</label>
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.px_def_logs()}</span>
							<input
								class="input"
								value={m.px_def_logs_value({ days: logDays })}
								disabled={!canManageGlobal}
								onchange={(e) => saveDefaults({ accessLogDays: numberOf(e.currentTarget.value) })}
							/>
						</label>
					</div>
					<span class="text-xs text-ink-muted">{m.px_def_override()}</span>
				</section>
				<TunnelCard {tunnels} {hosts} {busy} ontoggle={toggleTunnel} />
			</div>
		</div>
	{/if}
</div>

<Modal
	bind:open={setupOpen}
	title={m.px_setup_title({ host: setupHost?.environmentName ?? '' })}
	size="form"
>
	<form id="{uid}-setup" class="flex flex-col gap-4" onsubmit={saveSetup} novalidate>
		<p class="text-sm text-ink-muted">{m.px_setup_intro()}</p>
		<div class="grid grid-cols-2 gap-3">
			<label class="flex flex-col gap-1.5">
				<span class="text-xs font-semibold text-ink-muted">{m.px_setup_http_port()}</span>
				<input class="input" bind:value={httpPort} inputmode="numeric" />
			</label>
			<label class="flex flex-col gap-1.5">
				<span class="text-xs font-semibold text-ink-muted">{m.px_setup_https_port()}</span>
				<input class="input" bind:value={httpsPort} inputmode="numeric" />
			</label>
		</div>
		<p class="text-xs text-ink-muted">{m.px_setup_ports_hint()}</p>
		{#if setupError}<p class="text-sm text-danger-ink" role="alert">{setupError}</p>{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (setupOpen = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{uid}-setup" class="btn btn-primary" disabled={busy}>
			{m.px_setup_save()}
		</button>
	{/snippet}
</Modal>

<ConfirmDialog
	bind:open={removeOpen}
	title={m.px_remove_title({ host: removeHost?.environmentName ?? '' })}
	description={m.px_remove_body()}
	confirmLabel={m.px_card_remove()}
	danger
	{busy}
	onconfirm={remove}
>
	<label class="flex items-center gap-2 text-sm">
		<input type="checkbox" bind:checked={removeData} />{m.px_remove_data()}
	</label>
</ConfirmDialog>

<style>
	.log-select {
		background: transparent;
		color: var(--color-nav-muted);
		font-size: 12px;
		border: 0;
		cursor: pointer;
	}
	.log-select option {
		color: var(--color-ink);
	}
</style>
