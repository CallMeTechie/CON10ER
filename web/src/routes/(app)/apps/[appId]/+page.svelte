<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import AppIcon from '#lib/components/apps/AppIcon.svelte';
	import AppResultDialog from '#lib/components/apps/AppResultDialog.svelte';
	import CloudAppPage from '#lib/components/cloud/CloudAppPage.svelte';
	import { meCloud, planLimit } from '#lib/cloud.svelte.ts';
	import { isCloud } from '#lib/cloudenv.ts';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PortCheckList from '#lib/components/PortCheckList.svelte';
	import { handbookHref } from '#lib/handbook.ts';
	import Spinner from '#lib/components/Spinner.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import { ApiFailure, api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import {
		appText,
		sourceName,
		type AppDetail,
		type AppInstallInput,
		type AppInstallPreview,
		type AppInstallResult,
		type AppParameter
	} from '#lib/apps.ts';
	import { secretField } from '#lib/autofill.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canInEnvironment } from '#lib/git.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { badgeKind, badgeLabel } from '#lib/runtimes.ts';
	import { entriesFor } from '#lib/portcheck.ts';
	import { environmentSelection } from '#lib/shell.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// Install an app (M33): the form comes from the parameters of the template, the server
	// renders it (preview) and installs it as a normal stack.
	const appId = $derived(page.params.appId ?? '');
	const sourceId = $derived(page.url.searchParams.get('source') ?? undefined);

	let app = $state<AppDetail | undefined>();
	let hosts = $state<Environment[]>([]);
	let failure = $state('');
	let notFound = $state(false);
	let stackName = $state('');
	let hostId = $state('');
	let values = $state<Record<string, string>>({});
	let editVolume = $state('');
	let domain = $state<string | undefined>();
	/** Until the domain is edited, it follows the proposal of the server (stack name + zone). */
	let domainTouched = $state(false);
	let routeLogin = $state<boolean | undefined>();
	let backup = $state(true);
	let preview = $state<AppInstallPreview | undefined>();
	let previewing = $state(false);
	let installing = $state(false);
	let composeOpen = $state(false);
	let result = $state<AppInstallResult | undefined>();
	let resultOpen = $state(false);
	const id = $props.id();
	/**
	 * CON10ER Cloud asks only for what matters; the full form stays for own hosts
	 * ("Alle Einstellungen").
	 */
	const simple = $derived(
		!!meCloud() && (shellData.cloudOnly || page.url.searchParams.get('full') !== '1')
	);

	useBreadcrumbs(() =>
		simple
			? [{ label: m.nav_stacks(), href: '/stacks' }, { label: m.cloud_new() }]
			: [{ label: m.app_nav(), href: '/apps' }, { label: app?.name ?? appId }]
	);

	async function load() {
		try {
			const a = await call(
				api.GET('/apps/{appId}', { params: { path: { appId }, query: { sourceId } } })
			);
			app = a;
			stackName = a.stackName;
			const v: Record<string, string> = {};
			for (const p of a.parameters) if (p.type !== 'password') v[p.name] = p.default ?? '';
			values = v;
			const envs = await call(api.GET('/environments')).catch(() => [] as Environment[]);
			hosts = envs.filter(
				(e) =>
					!isCloud(e) &&
					(e.runtime ?? 'docker') !== 'swarm' &&
					e.runtime !== 'kubernetes' &&
					canInEnvironment('stack:write', e.id)
			);
			const chosen = page.url.searchParams.get('env') || environmentSelection.id;
			hostId = hosts.find((h) => h.id === chosen)?.id ?? hosts[0]?.id ?? '';
			failure = '';
		} catch (err) {
			notFound = err instanceof ApiFailure && err.status === 404;
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		void appId;
		void load();
	});

	const group = (g: string) =>
		(app?.parameters ?? []).filter(
			(p) => p.group === g && (p.type !== 'password' || p.optional) && p.type !== 'volume'
		);
	const valueParams = $derived(group('values'));
	const resourceParams = $derived(group('resources'));
	// Optional ones are entered (e.g. a one-time code) and sit with the other values.
	const secretParams = $derived(
		(app?.parameters ?? []).filter((p) => p.type === 'password' && !p.optional)
	);
	const host = $derived(hosts.find((h) => h.id === hostId));

	function input(forInstall = false): AppInstallInput {
		const body: AppInstallInput = {
			environmentId: hostId,
			stackName: stackName.trim(),
			values: { ...values },
			deploy: true
		};
		if (domainTouched || (forInstall && domain !== undefined)) body.domain = (domain ?? '').trim();
		if (routeLogin !== undefined) body.routeLogin = routeLogin;
		if (backup && preview?.backup?.repositoryId)
			body.backupRepositoryId = preview.backup.repositoryId;
		return body;
	}

	let timer: ReturnType<typeof setTimeout> | undefined;
	let seq = 0;
	async function runPreview() {
		if (!app || !hostId || simple) return;
		const n = ++seq;
		previewing = true;
		try {
			const pv = await call(
				api.POST('/apps/{appId}/preview', {
					params: { path: { appId }, query: { sourceId } },
					body: input()
				})
			);
			if (n !== seq) return;
			preview = pv;
			if (!domainTouched) domain = pv.domain?.domain ?? '';
			if (routeLogin === undefined && pv.domain?.routeLogin !== undefined)
				routeLogin = pv.domain.routeLogin;
			if (!pv.backup?.available) backup = false;
		} catch (err) {
			if (n === seq) failure = errorMessage(err);
		} finally {
			if (n === seq) previewing = false;
		}
	}
	$effect(() => {
		// Re-render whenever an input changes.
		void JSON.stringify(values);
		void stackName;
		void hostId;
		void (domainTouched && domain);
		void routeLogin;
		if (!app) return;
		clearTimeout(timer);
		timer = setTimeout(runPreview, 350);
		return () => clearTimeout(timer);
	});

	const problemFor = (name: string) =>
		preview?.problems.find((p) => p.param === name)?.message ?? undefined;
	const generalProblems = $derived(
		(preview?.problems ?? []).filter(
			(p) => !p.param || !(app?.parameters ?? []).some((x) => x.name === p.param)
		)
	);

	async function install(deploy: boolean) {
		installing = true;
		try {
			const res = await call(
				api.POST('/apps/{appId}/install', {
					params: { path: { appId }, query: { sourceId } },
					body: { ...input(true), deploy }
				})
			);
			result = res;
			for (const w of res.warnings) toasts.error(m.app_install_warning(), w);
			if (res.shownSecrets.length || res.approvalId) resultOpen = true;
			else await goto(`/stacks/${res.stackId}`);
		} catch (err) {
			if (!planLimit.handle(err, app?.name))
				toasts.error(m.app_install_failed({ name: app?.name ?? appId }), errorMessage(err));
			void runPreview();
		} finally {
			installing = false;
		}
	}

	/** Preview of compose.yaml as in the mockup: one line per setting that matters. */
	const outline = $derived.by(() => {
		if (!preview) return [] as { indent: number; key: string; value?: string }[];
		const labels = new Map(preview.volumes.map((v) => [v.value, v.label]));
		const lines: { indent: number; key: string; value?: string }[] = [
			{ indent: 0, key: 'services' }
		];
		for (const s of preview.services) {
			lines.push({ indent: 1, key: s.name });
			const img = s.image.includes('/') ? '…/' + s.image.split('/').pop() : s.image;
			lines.push({ indent: 2, key: 'image', value: img });
			if (s.dependsOn.length)
				lines.push({ indent: 2, key: 'depends_on', value: `[${s.dependsOn.join(', ')}]` });
			const vols = s.volumes.filter((v) => !v.startsWith('/etc/')).map((v) => labels.get(v) ?? v);
			if (vols.length) lines.push({ indent: 2, key: 'volumes', value: `[${vols.join(', ')}]` });
			if (s.memLimit) lines.push({ indent: 2, key: 'mem_limit', value: s.memLimit });
		}
		return lines;
	});

	const dnsLine = $derived.by(() => {
		const d = preview?.domain;
		if (!d || !app) return '';
		const parts: string[] = [];
		for (const r of d.routes)
			parts.push(m.app_dom_public({ target: `${r.service}:${r.port ?? ''}` }));
		if (d.internal.length) parts.push(m.app_dom_internal({ services: listText(d.internal) }));
		if (domain?.trim() && d.dns) {
			if (d.dns.status === 'ok' || d.dns.status === 'partial')
				parts.push(m.app_dom_dns_ok({ ip: d.dns.ipv4[0] ?? d.dns.ipv6[0] ?? '' }));
			else if (d.target) parts.push(m.app_dom_dns_set({ ip: d.target }));
			else parts.push(m.app_dom_dns_missing());
		}
		return parts.join(' · ');
	});

	function listText(items: string[]): string {
		if (items.length <= 1) return items.join('');
		return items.slice(0, -1).join(', ') + ' ' + m.app_and() + ' ' + items[items.length - 1];
	}

	const backupLine = $derived.by(() => {
		const b = preview?.backup;
		if (!b) return '';
		const parts: string[] = [
			m.app_bk_when({ when: b.scheduleText ?? b.schedule, target: b.repositoryName ?? '' })
		];
		const keep: string[] = [];
		if (b.retention.daily) keep.push(m.app_bk_daily({ n: b.retention.daily }));
		if (b.retention.weekly) keep.push(m.app_bk_weekly({ n: b.retention.weekly }));
		if (b.retention.monthly) keep.push(m.app_bk_monthly({ n: b.retention.monthly }));
		if (keep.length) parts.push(keep.join(', '));
		for (const h of b.hooks) if (h.note) parts.push(appText(h.note));
		if (b.note) parts.push(appText(b.note));
		return parts.join(' · ');
	});

	function paramLabel(p: AppParameter): string {
		return appText(p.label) || p.name;
	}

	function setValue(name: string, v: string) {
		values = { ...values, [name]: v };
	}
</script>

<svelte:head>
	<title
		>{app
			? simple
				? m.cloud_start_app({ name: app.name })
				: m.app_install_title({ name: app.name })
			: m.app_nav()} · CON10ER</title
	>
</svelte:head>

{#if !app}
	{#if failure}
		<Notice kind="error" title={notFound ? m.app_not_found() : m.app_load_failed()}>
			{failure}
		</Notice>
	{:else}
		<div class="card p-6"><Spinner label={m.common_loading()} /></div>
	{/if}
{:else if simple}
	<CloudAppPage {app} />
{:else}
	<div class="flex flex-col gap-5">
		<div class="flex items-center gap-3.5">
			<AppIcon text={app.icon.text} color={app.icon.color} logo={app.icon.logoUrl} size="xl" />
			<div class="min-w-0">
				<h1 class="font-display text-[28px] leading-tight font-bold">
					{m.app_install_title({ name: app.name })}
				</h1>
				<p class="mt-1 text-sm text-ink-muted">
					{appText(app.description)} · {sourceName(app.sourceId, app.sourceName)} ·
					<a href="/apps" class="font-semibold text-brand-blue hover:underline">{m.app_back()}</a>
				</p>
			</div>
		</div>

		{#if !app.compatible}
			<Notice kind="warning">{m.app_incompatible({ version: app.minCon10er ?? '' })}</Notice>
		{/if}
		{#if !app.signed}
			<Notice kind="warning" title={m.app_unsigned_title()}>{m.app_unsigned_text()}</Notice>
		{/if}
		{#if hosts.length === 0}
			<Notice kind="warning">{m.app_no_hosts()}</Notice>
		{/if}
		{#each app.notes ?? [] as n, i (i)}
			<Notice kind={n.level === 'warning' ? 'warning' : 'info'}>
				{appText(n.text)}
				{#if n.handbook}
					<a
						href={handbookHref(n.handbook)}
						class="ml-1 font-semibold text-brand-blue hover:underline"
					>
						{m.c40_note_handbook()}
					</a>
				{/if}
			</Notice>
		{/each}

		<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_340px]">
			<form
				class="flex min-w-0 flex-col gap-4"
				onsubmit={(e) => {
					e.preventDefault();
					void install(true);
				}}
			>
				<section class="card flex flex-col gap-3.5 px-[18px] py-4">
					<h2 class="font-display text-base font-bold">{m.app_basics()}</h2>
					<div class="grid gap-3 sm:grid-cols-3">
						<div class="flex flex-col gap-1.5">
							<label for="{id}-name" class="text-xs font-semibold">{m.app_stack_name()}</label>
							<input
								id="{id}-name"
								class="input font-mono"
								bind:value={stackName}
								maxlength={63}
								autocomplete="off"
								aria-invalid={problemFor('stackName') ? 'true' : undefined}
							/>
							{#if problemFor('stackName')}
								<p class="text-xs font-medium text-danger-ink">{problemFor('stackName')}</p>
							{/if}
						</div>
						<div class="flex flex-col gap-1.5">
							<label for="{id}-host" class="text-xs font-semibold">{m.app_host()}</label>
							<select id="{id}-host" class="input" bind:value={hostId}>
								{#each hosts as h (h.id)}
									<option value={h.id}>{h.name} · {badgeLabel(badgeKind(h))}</option>
								{/each}
							</select>
						</div>
						<div class="flex flex-col gap-1.5">
							<label for="{id}-version" class="text-xs font-semibold">{m.app_version()}</label>
							<select id="{id}-version" class="input">
								<option>{m.app_version_current({ version: app.appVersion })}</option>
							</select>
						</div>
					</div>
				</section>

				{#if valueParams.length}
					<section class="card flex flex-col gap-3.5 px-[18px] py-4">
						<h2 class="font-display text-base font-bold">{m.app_values()}</h2>
						<div class="grid gap-x-3 gap-y-3.5 sm:grid-cols-2">
							{#each valueParams as p (p.name)}
								{@const err = problemFor(p.name)}
								{@const ports = p.type === 'hostport' ? entriesFor(preview?.ports, p.name) : []}
								{@const portBusy = ports.some((e) => e.state === 'busy')}
								<div class="flex flex-col gap-1.5">
									<label for="{id}-{p.name}" class="text-xs font-semibold">
										{paramLabel(p)}
										{#if p.type === 'hostport' && p.protocol}
											<span
												class="ml-1 rounded bg-[#EEF2FF] px-1.5 py-px font-mono text-[10.5px] font-bold text-[#3730A3]"
											>
												{p.protocol.toUpperCase()}{p.port ? ` → ${p.port}` : ''}
											</span>
										{/if}
									</label>
									{#if p.type === 'bool'}
										<span id="{id}-{p.name}" class="flex h-10 items-center">
											<Toggle
												checked={values[p.name] === 'true'}
												label={paramLabel(p)}
												onchange={(on) => setValue(p.name, on ? 'true' : 'false')}
											/>
										</span>
									{:else if p.type === 'select'}
										<select
											id="{id}-{p.name}"
											class="input"
											value={values[p.name]}
											onchange={(e) => setValue(p.name, e.currentTarget.value)}
										>
											{#each p.options ?? [] as o (o.value)}
												<option value={o.value}>{appText(o.label) || o.value}</option>
											{/each}
										</select>
									{:else if p.type === 'password'}
										<input
											{...secretField(`app-${p.name.toLowerCase().replaceAll('_', '-')}`)}
											id="{id}-{p.name}"
											class="input"
											value={values[p.name] ?? ''}
											oninput={(e) => setValue(p.name, e.currentTarget.value)}
											aria-invalid={err ? 'true' : undefined}
										/>
									{:else}
										<input
											id="{id}-{p.name}"
											class="input"
											type={p.type === 'number' || p.type === 'hostport' ? 'number' : 'text'}
											min={p.type === 'hostport' ? 1 : p.min}
											max={p.type === 'hostport' ? 65535 : p.max}
											placeholder={p.type === 'hostport' ? m.app_port_none() : undefined}
											value={values[p.name]}
											oninput={(e) => setValue(p.name, e.currentTarget.value)}
											aria-invalid={err ? 'true' : undefined}
											autocomplete="off"
										/>
									{/if}
									{#if err && !portBusy}
										<p class="text-xs font-medium text-danger-ink">{err}</p>
									{:else if p.description}
										<p class="text-xs text-ink-faint">{appText(p.description)}</p>
									{/if}
									{#if ports.length && preview?.ports}
										<PortCheckList
											check={preview.ports}
											entries={ports}
											envId={hostId}
											checking={previewing}
											onsuggest={(port) => setValue(p.name, String(port))}
										/>
									{/if}
								</div>
							{/each}
						</div>
					</section>
				{/if}

				{#if secretParams.length}
					<section class="card flex flex-col px-[18px] py-4">
						<h2 class="mb-1.5 font-display text-base font-bold">{m.app_secrets()}</h2>
						{#each secretParams as p (p.name)}
							<div
								class="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1.5 sm:grid-cols-[minmax(0,220px)_minmax(0,1fr)_auto] border-t border-line-soft py-3.5"
							>
								<span class="truncate font-mono text-xs">{p.name}</span>
								<span
									class="order-last col-span-2 text-[13px] text-ink-muted sm:order-none sm:col-span-1"
								>
									{p.showOnce
										? m.app_secret_once()
										: appText(p.description) || m.app_secret_chars({ n: p.length ?? 0 })}
								</span>
								<span
									class="rounded bg-[#E6FAF6] px-1.5 py-0.5 text-[10.5px] font-bold tracking-[.04em] text-[#0F766E] uppercase"
								>
									{m.app_secret_generated()}
								</span>
							</div>
						{/each}
					</section>
				{/if}

				{#if preview?.volumes.length}
					<section class="card flex flex-col px-[18px] py-4">
						<h2 class="mb-1.5 font-display text-base font-bold">{m.app_volumes()}</h2>
						{#each preview.volumes as v (v.param)}
							{@const err = problemFor(v.param)}
							<div
								class="grid grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-x-3 gap-y-1.5 sm:grid-cols-[minmax(0,160px)_minmax(0,130px)_minmax(0,1fr)_auto] border-t border-line-soft py-3.5 text-[13px]"
							>
								<span class="font-mono text-xs">{v.label}</span>
								<span>{v.bindMount ? m.app_bind_mount() : m.app_volume()}</span>
								{#if editVolume === v.param}
									<input
										class="input order-last col-span-3 h-8 font-mono text-xs sm:order-none sm:col-span-1"
										value={values[v.param]}
										aria-label={m.app_volume_value({ name: v.label })}
										oninput={(e) => setValue(v.param, e.currentTarget.value)}
									/>
								{:else}
									<span class="order-last col-span-3 text-ink-muted sm:order-none sm:col-span-1">
										{#if v.bindMount}<span class="font-mono text-xs text-ink">
												{v.value}
											</span>{' · '}{/if}{appText(v.description)}
									</span>
								{/if}
								<button
									type="button"
									class="text-xs font-semibold text-brand-blue"
									onclick={() => (editVolume = editVolume === v.param ? '' : v.param)}
								>
									{editVolume === v.param ? m.app_done() : m.app_change()}
								</button>
								{#if err}<p
										class="order-last col-span-3 text-xs font-medium text-danger-ink sm:col-span-4"
									>
										{err}
									</p>{/if}
							</div>
						{/each}
					</section>
				{/if}

				{#if resourceParams.length}
					<section class="card flex flex-col gap-3.5 px-[18px] py-4">
						<h2 class="font-display text-base font-bold">{m.app_resources()}</h2>
						<div class="grid gap-3 sm:grid-cols-3">
							{#each resourceParams as p (p.name)}
								{@const err = problemFor(p.name)}
								<div class="flex flex-col gap-1.5">
									<label for="{id}-{p.name}" class="text-xs font-semibold">
										{paramLabel(p)}
										{#if p.type === 'hostport' && p.protocol}
											<span
												class="ml-1 rounded bg-[#EEF2FF] px-1.5 py-px font-mono text-[10.5px] font-bold text-[#3730A3]"
											>
												{p.protocol.toUpperCase()}{p.port ? ` → ${p.port}` : ''}
											</span>
										{/if}
									</label>
									<input
										id="{id}-{p.name}"
										class="input"
										value={values[p.name]}
										oninput={(e) => setValue(p.name, e.currentTarget.value)}
										aria-invalid={err ? 'true' : undefined}
										autocomplete="off"
									/>
									{#if err}<p class="text-xs font-medium text-danger-ink">{err}</p>{/if}
								</div>
							{/each}
						</div>
						{#if app.resources.memoryMB}
							<p class="text-xs text-ink-muted">
								{[
									m.app_res_hint({
										memory: (app.resources.memoryMB / 1024).toLocaleString(undefined, {
											maximumFractionDigits: 1
										}),
										cpus: app.resources.cpus
									}),
									appText(app.resources.note)
								]
									.filter(Boolean)
									.join(' · ')}
							</p>
						{/if}
					</section>
				{/if}

				{#if app.domainRoutes.length}
					<section class="card flex flex-col gap-3 px-[18px] py-4">
						<h2 class="font-display text-base font-bold">{m.app_domain()}</h2>
						{#if preview?.domain && !preview.domain.supported}
							<Notice kind="info">{preview.domain.reason ?? m.app_dom_unsupported()}</Notice>
						{:else}
							<div class="grid gap-3 sm:grid-cols-[minmax(0,1fr)_210px]">
								<div class="flex flex-col gap-1.5">
									<label for="{id}-domain" class="text-xs font-semibold">
										{m.app_dom_suggestion()}
									</label>
									<input
										id="{id}-domain"
										class="input font-mono"
										placeholder={m.app_dom_placeholder()}
										value={domain ?? ''}
										oninput={(e) => {
											domain = e.currentTarget.value;
											domainTouched = true;
										}}
										autocomplete="off"
										aria-invalid={problemFor('domain') ? 'true' : undefined}
									/>
								</div>
								<div class="flex flex-col gap-1.5">
									<label for="{id}-login" class="text-xs font-semibold">{m.app_dom_login()}</label>
									<select
										id="{id}-login"
										class="input"
										value={routeLogin || preview?.domain?.setupPending ? 'on' : 'off'}
										disabled={preview?.domain?.setupPending}
										onchange={(e) => (routeLogin = e.currentTarget.value === 'on')}
									>
										<option value="on">{m.app_dom_login_on()}</option>
										<option value="off">{m.app_dom_login_off()}</option>
									</select>
								</div>
							</div>
							{#if preview?.domain?.setupPending}
								<p class="text-xs leading-[1.6]">{m.appsetup_form_text({ name: app.name })}</p>
							{/if}
							{#if problemFor('domain')}
								<p class="text-xs font-medium text-danger-ink">{problemFor('domain')}</p>
							{/if}
							<p class="text-xs leading-[1.6] text-ink-muted">
								{dnsLine}
								{#if domain?.trim() && preview?.domain?.dns?.wildcard}
									<br /><span class="inline-flex items-center gap-1.5 font-semibold text-[#0F766E]">
										<span class="size-[7px] rounded-full bg-[#14B8A6]"></span>{m.app_dom_wildcard()}
									</span>
								{/if}
								{#each app.domainRoutes.filter((r) => r.note) as r (r.service)}
									<br />{appText(r.note)}
								{/each}
							</p>
						{/if}
					</section>
				{/if}

				<section class="card flex flex-col gap-3 px-[18px] py-4">
					<h2 class="font-display text-base font-bold">{m.app_backup()}</h2>
					{#if preview?.backup?.available}
						<div class="flex items-start gap-3">
							<Toggle checked={backup} label={m.app_bk_create()} onchange={(on) => (backup = on)} />
							<div class="flex flex-col">
								<b class="text-[13px]">{m.app_bk_create()}</b>
								<span class="text-[13px] text-ink-muted">{backupLine}</span>
							</div>
						</div>
					{:else}
						<p class="text-[13px] text-ink-muted">
							{m.app_bk_none()} <a href="/backups" class="font-semibold">{m.app_bk_link()}</a>
						</p>
					{/if}
				</section>
			</form>

			<div class="flex flex-col gap-4 @main-xl:sticky @main-xl:top-4">
				<section class="card flex flex-col gap-3 p-[18px]">
					<div class="flex items-baseline justify-between gap-2">
						<h2 class="font-display text-base font-bold">{m.app_preview()}</h2>
						<span class="text-xs text-ink-muted">
							{m.app_preview_rev({ stack: stackName || '–' })}
						</span>
					</div>
					{#if preview}
						<div class="grid grid-cols-2 gap-x-3 gap-y-1 text-[13px]">
							<span><b>{preview.services.length}</b> {m.app_n_services()}</span>
							<span><b>{preview.volumes.length}</b> {m.app_n_volumes()}</span>
							<span>
								<b>{preview.routes}</b>
								{preview.routes === 1 ? m.app_n_route() : m.app_n_routes()}
							</span>
							<span><b>{preview.secrets.length}</b> {m.app_n_secrets()}</span>
						</div>
						<pre
							class="overflow-x-auto rounded-lg bg-[#101828] px-3 py-3 font-mono text-[11px] leading-[1.75] text-[#E4E8F0]"
							aria-label={m.app_preview_code()}>{#each outline as l, i (i)}<span class="block"
									>{'  '.repeat(l.indent)}<span class={l.indent < 2 ? 'text-[#7DD3FC]' : ''}
										>{l.key}:</span
									>{l.value ? ' ' + l.value : ''}</span
								>{/each}</pre>
						<button
							type="button"
							class="self-start text-[13px] font-semibold text-brand-blue"
							onclick={() => (composeOpen = true)}
						>
							{m.app_show_compose()}
						</button>
						{#each generalProblems as p, i (i)}
							<Notice kind="error">{p.message}</Notice>
						{/each}
						{#if preview.ports?.ports.length}
							<div class="flex flex-col gap-1.5 border-t border-line-soft pt-3">
								<h3 class="text-[13px] font-semibold">{m.pc_title()}</h3>
								<PortCheckList
									check={preview.ports}
									entries={preview.ports.ports}
									envId={hostId}
									checking={previewing}
									showHints={preview.ports.ports.some((e) => !e.param)}
									howto
								/>
							</div>
						{/if}
						{#if preview.warnings?.length}
							<details class="text-xs text-warning-ink">
								<summary class="cursor-pointer font-semibold">
									{m.app_warnings({ count: preview.warnings.length })}
								</summary>
								<ul class="mt-1 list-disc pl-4">
									{#each preview.warnings as w, i (i)}<li>{w}</li>{/each}
								</ul>
							</details>
						{/if}
					{:else}
						<Spinner label={m.common_loading()} />
					{/if}
					<p class="text-xs leading-[1.55] text-ink-muted">
						{preview?.signed ? m.app_preview_note_signed() : m.app_preview_note_unsigned()}
					</p>
					{#if preview?.ports?.blocking}
						<p class="text-xs font-medium text-danger-ink">{m.pc_blocks_install()}</p>
					{/if}
					<button
						type="button"
						class="btn btn-primary h-10 justify-center"
						disabled={installing || previewing || !preview?.valid || !host}
						onclick={() => install(true)}
					>
						{installing ? m.app_installing() : m.app_install()}
					</button>
					<button
						type="button"
						class="btn btn-secondary h-10 justify-center text-ink"
						disabled={installing || previewing || !preview?.valid || !host}
						onclick={() => install(false)}
					>
						{m.app_save_draft()}
					</button>
				</section>

				<LiveHelp
					text={m.app_ihelp_text()}
					bullets={[m.app_ihelp_b1(), m.app_ihelp_b2()]}
					handbook="app-vorlagen/installieren"
					handbookLabel={m.app_ihelp_link()}
					question={m.app_iai_q({ host: host?.name ?? '', app: app.name })}
					answer={m.app_iai_a({
						app: app.name,
						memory: (app.resources.memoryMB / 1024).toLocaleString(undefined, {
							maximumFractionDigits: 1
						})
					})}
					prompt={m.app_iai_q({ host: host?.name ?? '', app: app.name })}
				/>
			</div>
		</div>
	</div>

	<Modal bind:open={composeOpen} title="compose.yaml" size="lg">
		<pre
			class="max-h-[60vh] overflow-auto rounded-lg bg-line-soft p-3 font-mono text-xs">{preview?.compose ??
				''}</pre>
		<h3 class="mt-3 font-mono text-xs font-semibold">.env</h3>
		<pre
			class="max-h-[30vh] overflow-auto rounded-lg bg-line-soft p-3 font-mono text-xs">{preview?.env ??
				''}</pre>
	</Modal>

	<AppResultDialog bind:open={resultOpen} name={app.name} {result} />
{/if}
