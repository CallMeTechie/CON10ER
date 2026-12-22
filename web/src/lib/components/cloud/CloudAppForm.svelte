<script lang="ts">
	import { goto } from '$app/navigation';
	import { Cloud, Play, Server } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import AppIcon from '../apps/AppIcon.svelte';
	import AppResultDialog from '../apps/AppResultDialog.svelte';
	import Notice from '../Notice.svelte';
	import Toggle from '../Toggle.svelte';
	import AddressField from './AddressField.svelte';
	import { api, call, errorMessage, type Environment, type StackSummary } from '#lib/api/client.ts';
	import {
		appText,
		type AppDetail,
		type AppInstallInput,
		type AppInstallPreview,
		type AppInstallResult,
		type AppSummary
	} from '#lib/apps.ts';
	import {
		limitReached,
		mayStart,
		planLimit,
		workspace,
		type CloudWorkspace
	} from '#lib/cloud.svelte.ts';
	import {
		addressLabel,
		cloudStackName,
		freeName,
		ownHostsOnly,
		shortAppName,
		shortAppText
	} from '#lib/cloudapps.ts';
	import { CLOUD_ID, ownHosts } from '#lib/cloudenv.ts';
	import { handbookHref } from '#lib/handbook.ts';
	import { m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * Starts an app with as few questions as possible: the address and, with own hosts, where it
	 * runs. The rest has good values and waits behind "Weitere Einstellungen". `start` is the
	 * card of the start page, `page` the one of an app.
	 */
	let {
		app,
		ws,
		stacks,
		environments,
		look = 'page'
	}: {
		app: AppSummary;
		ws: CloudWorkspace;
		/** Stacks that already run in CON10ER Cloud (for a free name). */
		stacks: StackSummary[];
		environments: Environment[];
		look?: 'start' | 'page';
	} = $props();
	const id = $props.id();
	const name = $derived(shortAppName(app));

	let detail = $state<AppDetail | undefined>();
	let failure = $state('');
	let target = $state(CLOUD_ID);
	let stackName = $state('');
	let values = $state<Record<string, string>>({});
	let domain = $state('');
	let addressReady = $state(false);
	let custom = $state(false);
	let preview = $state<AppInstallPreview | undefined>();
	let previewing = $state(false);
	let starting = $state(false);
	let result = $state<AppInstallResult | undefined>();
	let resultOpen = $state(false);

	const hosts = $derived(
		ownHosts(environments).filter(
			(e) =>
				(e.runtime ?? 'docker') !== 'swarm' &&
				e.runtime !== 'kubernetes' &&
				session.canEnv('stack:write', e.id) &&
				session.canEnv('stack:deploy', e.id)
		)
	);
	const cloud = $derived(target === CLOUD_ID);
	/** The app runs on own hosts only; the reason comes with the catalog. */
	const ownOnly = $derived(ownHostsOnly(app));
	const online = $derived(hosts.find((h) => h.status === 'online')?.id ?? '');
	$effect(() => {
		if (ownOnly && (target === CLOUD_ID || !target)) target = online;
	});
	const appParams = $derived({
		path: { appId: app.id },
		query: { sourceId: app.sourceId }
	});

	$effect(() => {
		const p = appParams;
		untrack(() => {
			detail = preview = undefined;
			failure = '';
			custom = false;
		});
		let gone = false;
		call(api.GET('/apps/{appId}', { params: p }))
			.then((d) => {
				if (gone) return;
				stackName = freeName(cloudStackName(app, d.stackName), stacks);
				values = Object.fromEntries(
					d.parameters.filter((x) => x.type !== 'password').map((x) => [x.name, x.default ?? ''])
				);
				detail = d;
			})
			.catch((err) => {
				if (!gone) failure = errorMessage(err);
			});
		return () => (gone = true);
	});

	const hasAddress = $derived((detail?.domainRoutes.length ?? 0) > 0);
	/** Host ports and resources are nothing to choose in CON10ER Cloud. */
	const settings = $derived(
		(detail?.parameters ?? []).filter(
			(p) =>
				p.group !== 'resources' &&
				p.type !== 'password' &&
				p.type !== 'volume' &&
				!(cloud && (p.cloudHidden || p.type === 'hostport'))
		)
	);

	function input(): AppInstallInput {
		// What CON10ER Cloud settles itself is not sent along.
		const hidden = new Set(
			cloud ? (detail?.parameters ?? []).filter((p) => p.cloudHidden).map((p) => p.name) : []
		);
		const body: AppInstallInput = {
			environmentId: target,
			stackName: stackName.trim(),
			values: Object.fromEntries(Object.entries(values).filter(([k]) => !hidden.has(k))),
			deploy: true
		};
		if (hasAddress && addressReady && (cloud || domain)) body.domain = domain;
		if (!cloud && preview?.backup?.available && preview.backup.repositoryId)
			body.backupRepositoryId = preview.backup.repositoryId;
		return body;
	}

	let seq = 0;
	$effect(() => {
		// Checked again whenever something changes.
		void [JSON.stringify(values), stackName, target, domain, addressReady];
		if (!detail || !target || (ownOnly && cloud)) return;
		const mine = ++seq;
		previewing = true;
		const t = setTimeout(async () => {
			try {
				const pv = await call(
					api.POST('/apps/{appId}/preview', { params: appParams, body: untrack(input) })
				);
				if (mine !== seq) return;
				preview = pv;
				failure = '';
			} catch (err) {
				if (mine === seq) failure = errorMessage(err);
			} finally {
				if (mine === seq) previewing = false;
			}
		}, 350);
		return () => clearTimeout(t);
	});

	const problemFor = (p: string) => preview?.problems.find((x) => x.param === p)?.message;
	/** The template needs something CON10ER Cloud does not allow (e.g. the Docker socket). */
	const unfit = $derived(
		cloud && !!preview?.validation?.issues.some((i) => i.severity === 'error')
	);
	const shownParams = $derived(new Set(['stackName', ...settings.map((s) => s.name)]));
	const problems = $derived(
		unfit
			? []
			: (preview?.problems ?? []).filter(
					(p) => (!p.param || !shownParams.has(p.param)) && !(p.param === 'domain' && !addressReady)
				)
	);
	const settingsProblem = $derived(
		(preview?.problems ?? []).some((p) => p.param && shownParams.has(p.param))
	);
	let settingsOpen = $state(false);
	$effect(() => {
		if (settingsProblem) settingsOpen = true;
	});

	const full = $derived(limitReached(ws, 'stacks'));
	const noRoom = $derived(cloud && !full && !ws.cloudAvailable);
	const left = $derived(ws.limits.stacks < 0 ? -1 : ws.limits.stacks - ws.usage.stacks - 1);
	const after = $derived.by(() => {
		if (left < 0) return m.cloud_start_note();
		return left === 0
			? m.cloud_start_note_last()
			: m.cloud_start_note_left({ left, limit: ws.limits.stacks });
	});

	async function start() {
		if (full) {
			planLimit.show('stacks', name);
			return;
		}
		starting = true;
		failure = '';
		try {
			const res = await call(
				api.POST('/apps/{appId}/install', { params: appParams, body: untrack(input) })
			);
			void workspace.refresh().catch(() => undefined);
			for (const w of res.warnings) toasts.error(m.app_install_warning(), w);
			result = res;
			if (res.shownSecrets.length || res.approvalId) resultOpen = true;
			else await goto(`/stacks/${res.stackId}`);
		} catch (err) {
			if (!planLimit.handle(err, name)) failure = errorMessage(err);
		} finally {
			starting = false;
		}
	}
	const blocked = $derived(
		!full &&
			(!detail ||
				previewing ||
				!preview?.valid ||
				noRoom ||
				unfit ||
				(ownOnly && (cloud || !target)) ||
				(hasAddress && !addressReady) ||
				!mayStart())
	);
</script>

<form
	class="flex flex-col gap-3.5 rounded-xl bg-card {look === 'start'
		? 'border-2 border-brand-blue p-[18px]'
		: 'max-w-[760px] border border-line p-5 sm:p-6'}"
	aria-labelledby="{id}-h"
	onsubmit={(e) => {
		e.preventDefault();
		if (!blocked && !starting) void start();
	}}
>
	<div class="flex items-center gap-3">
		<AppIcon text={app.icon.text} color={app.icon.color} logo={app.icon.logoUrl} size="md" />
		<div class="min-w-0 flex-1">
			<h2 id="{id}-h" class="font-display text-[17px] leading-tight font-bold">
				{look === 'start' ? m.cloud_start_app({ name }) : name}
			</h2>
			<p class="mt-0.5 text-[13px] text-ink-muted">
				{look === 'start' ? m.cloud_start_nothing_else() : shortAppText(app)}
			</p>
		</div>
		{#if look === 'page'}
			<a href="/apps" class="shrink-0 text-[13px] font-semibold text-brand-blue hover:underline">
				{m.cloud_other_app()}
			</a>
		{/if}
	</div>

	{#each detail?.notes ?? [] as n, i (i)}
		{#if n.level === 'warning'}
			<Notice kind="warning">
				{appText(n.text)}
				{#if n.handbook}
					<a href={handbookHref(n.handbook)} class="font-semibold text-brand-blue hover:underline">
						{m.c40_note_handbook()}
					</a>
				{/if}
			</Notice>
		{/if}
	{/each}

	<div class={look === 'start' ? 'flex flex-col gap-2.5 @main-lg:flex-row' : 'contents'}>
		{#if hasAddress && target}
			<div class={look === 'start' ? 'min-w-0 flex-1' : 'contents'}>
				{#key `${app.sourceId}/${app.id}/${cloud}`}
					<AddressField
						suggestion={cloud ? addressLabel(stackName) : (preview?.domain?.domain ?? '')}
						suffix={cloud ? ws.addressSuffix : undefined}
						bind:domain
						bind:ready={addressReady}
						bind:custom
						showToggle={look === 'page'}
					/>
				{/key}
			</div>
		{/if}
		{#if look === 'start' && !hosts.length}
			<div class="flex flex-wrap gap-2.5 {hasAddress ? '@main-lg:mt-[26px]' : ''}">
				{@render buttons()}
			</div>
		{/if}
	</div>

	{#if hosts.length}
		<fieldset class="flex flex-col gap-2">
			<legend class="mb-1.5 text-[13px] font-semibold">{m.cloud_where()}</legend>
			{@render place(
				CLOUD_ID,
				m.cloud_brand(),
				ownOnly ? m.cloud_where_not() : m.cloud_where_cloud(),
				ownOnly
			)}
			{#each hosts as h (h.id)}
				{@render place(
					h.id,
					h.name,
					h.status === 'online' ? m.cloud_where_own() : m.cloud_where_own_offline(),
					h.status !== 'online'
				)}
			{/each}
		</fieldset>
	{/if}

	{#if look === 'start' && !full}
		<p class="text-xs text-ink-faint">
			{ws.backupEnabled ? m.cloud_start_https_backup() : m.cloud_start_https()}
			{after}
		</p>
	{/if}

	{#if hasAddress && !ownOnly && preview?.domain?.setupPending}
		<Notice kind="info" title={m.appsetup_form_title()}>
			{m.appsetup_form_text({ name })}
			<a
				href={handbookHref('erste-schritte/cloud#ersteinrichtung')}
				class="font-semibold text-brand-blue underline"
			>
				{m.cloud_login_link()}
			</a>
		</Notice>
	{:else if hasAddress && cloud && !ownOnly && preview?.domain?.routeLogin}
		<Notice kind="info" title={m.cloud_login_title()}>
			{m.cloud_login_text({ name })}
			<a
				href={handbookHref('erste-schritte/cloud#anmeldung-davor')}
				class="font-semibold text-brand-blue underline"
			>
				{m.cloud_login_link()}
			</a>
		</Notice>
	{/if}

	{#if detail && target && !(ownOnly && cloud)}
		<details class="text-[13px]" bind:open={settingsOpen}>
			<summary class="cursor-pointer font-semibold text-ink-muted hover:text-ink">
				{m.cloud_more_settings()}
			</summary>
			<div class="mt-3 grid gap-x-3 gap-y-3.5 sm:grid-cols-2">
				<div class="flex flex-col gap-1.5">
					<label for="{id}-name" class="text-xs font-semibold">{m.app_stack_name()}</label>
					<input
						id="{id}-name"
						class="input"
						bind:value={stackName}
						maxlength={63}
						autocomplete="off"
						spellcheck="false"
						aria-invalid={problemFor('stackName') ? 'true' : undefined}
					/>
					{#if problemFor('stackName')}
						<p class="text-xs font-medium text-danger-ink">{problemFor('stackName')}</p>
					{/if}
				</div>
				{#each settings as p (p.name)}
					{@const err = problemFor(p.name)}
					<div class="flex flex-col gap-1.5">
						<label for="{id}-{p.name}" class="text-xs font-semibold">
							{appText(p.label) || p.name}
						</label>
						{#if p.type === 'bool'}
							<span id="{id}-{p.name}" class="flex h-10 items-center">
								<Toggle
									checked={values[p.name] === 'true'}
									label={appText(p.label) || p.name}
									onchange={(on) => (values[p.name] = on ? 'true' : 'false')}
								/>
							</span>
						{:else if p.type === 'select'}
							<select id="{id}-{p.name}" class="input" bind:value={values[p.name]}>
								{#each p.options ?? [] as o (o.value)}
									<option value={o.value}>{appText(o.label) || o.value}</option>
								{/each}
							</select>
						{:else}
							<input
								id="{id}-{p.name}"
								class="input"
								inputmode={p.type === 'number' || p.type === 'hostport' ? 'numeric' : undefined}
								bind:value={values[p.name]}
								autocomplete="off"
								aria-invalid={err ? 'true' : undefined}
							/>
						{/if}
						{#if err}
							<p class="text-xs font-medium text-danger-ink">{err}</p>
						{:else if p.description}
							<p class="text-xs text-ink-faint">{appText(p.description)}</p>
						{/if}
					</div>
				{/each}
			</div>
			{#if !cloud}
				<a
					href="/apps/{encodeURIComponent(app.id)}?{new URLSearchParams({
						source: app.sourceId,
						env: target,
						full: '1'
					})}"
					class="mt-3 inline-block font-semibold text-brand-blue hover:underline"
				>
					{m.cloud_all_settings()}
				</a>
			{/if}
		</details>
	{/if}

	{#if ownOnly}
		<Notice kind="info" title={m.cloud_app_own_title({ name })}>
			{appText(app.cloud?.reason)}
			{#if !hosts.length}
				{#if ws.features.ownHosts}
					<a href="/hosts/new" class="font-semibold text-brand-blue underline">
						{m.cloud_hosts_add()}
					</a>
				{:else}
					{m.cloud_app_own_team()}
					<a
						href={ws.upgradeUrl}
						target="_blank"
						rel="noopener"
						class="font-semibold text-brand-blue underline"
					>
						{m.cloud_plans_view()}
					</a>
				{/if}
			{/if}
		</Notice>
	{:else if unfit}
		<Notice kind="warning" title={m.cloud_app_unfit({ name })}>
			{ws.features.ownHosts ? m.cloud_app_unfit_own() : m.cloud_app_unfit_text()}
		</Notice>
	{/if}
	{#each problems as p, i (i)}<Notice kind="error">{p.message}</Notice>{/each}
	{#if noRoom}<Notice kind="warning">{m.cloud_err_full()}</Notice>{/if}
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	{#if look === 'page' || hosts.length}
		<div class="flex flex-wrap justify-end gap-2.5">{@render buttons()}</div>
	{/if}
</form>

<!-- The app is started; closing the dialog leads to its stack like the button in it. -->
<AppResultDialog
	bind:open={resultOpen}
	{name}
	{result}
	onclose={() => void goto(`/stacks/${result?.stackId}`)}
/>

{#snippet buttons()}
	{#if look === 'page'}
		<a href="/stacks" class="btn btn-secondary text-ink max-sm:flex-1">{m.common_cancel()}</a>
	{:else if hasAddress && ws.addressSuffix}
		<button
			type="button"
			class="btn btn-secondary text-ink max-sm:flex-1"
			onclick={() => (custom = !custom)}
		>
			{custom ? m.cloud_domain_back() : m.cloud_domain_own_btn()}
		</button>
	{/if}
	<button
		type="submit"
		class="btn btn-primary max-sm:flex-1"
		disabled={blocked || starting}
		aria-busy={starting}
	>
		<Play class="size-4" aria-hidden="true" />
		{starting ? m.cloud_starting() : m.cloud_start_now()}
	</button>
{/snippet}

{#snippet place(value: string, title: string, text: string, disabled: boolean)}
	{@const on = target === value}
	<label
		class="flex cursor-pointer items-center gap-3 rounded-[10px] px-3.5 py-3 has-focus-visible:outline-2 has-focus-visible:outline-brand-blue has-disabled:cursor-not-allowed has-disabled:opacity-60
			{on ? 'border-2 border-brand-blue bg-[#F4F7FC]' : 'm-px border border-line'}"
	>
		<input
			type="radio"
			name="{id}-place"
			{value}
			bind:group={target}
			{disabled}
			class="size-[18px] shrink-0 accent-brand-blue"
		/>
		{#if value === CLOUD_ID}
			<Cloud class="size-5 shrink-0 text-brand-blue" aria-hidden="true" />
		{:else}
			<Server class="size-5 shrink-0 text-ink-muted" aria-hidden="true" />
		{/if}
		<span class="flex min-w-0 flex-col">
			<b class="truncate text-sm">{title}</b>
			<span class="text-xs text-ink-muted">{text}</span>
		</span>
	</label>
{/snippet}
