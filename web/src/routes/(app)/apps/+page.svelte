<script lang="ts">
	import { goto } from '$app/navigation';
	import { RefreshCw, Search } from '@lucide/svelte';
	import AppIcon from '#lib/components/apps/AppIcon.svelte';
	import AppTile from '#lib/components/apps/AppTile.svelte';
	import CatalogSourceDialog from '#lib/components/apps/CatalogSourceDialog.svelte';
	import StartAppCard from '#lib/components/cloud/StartAppCard.svelte';
	import { limitReached, mayStart, meCloud, planLimit, workspace } from '#lib/cloud.svelte.ts';
	import { shortAppName, startAppsFirst } from '#lib/cloudapps.ts';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		categoryLabel,
		installHref,
		shortRepo,
		sourceName,
		type AppCatalogSource,
		type AppCatalogSourceList,
		type AppSummary,
		type AppUpdate
	} from '#lib/apps.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { formatRelative, m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { meTenant } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// App-Katalog (M33): tiles of the official catalog and the tenant's catalogs from Git.
	let apps = $state<AppSummary[] | undefined>();
	let categories = $state<string[]>([]);
	let sources = $state<AppCatalogSourceList | undefined>();
	let updates = $state<AppUpdate[]>([]);
	let failure = $state('');
	let query = $state('');
	let category = $state('');
	let source = $state('');
	let dialogOpen = $state(false);
	let editing = $state<AppCatalogSource | undefined>();
	let refreshing = $state('');

	useBreadcrumbs(() => [{ label: m.app_nav() }]);

	async function load() {
		try {
			const [list, srcs] = await Promise.all([
				call(api.GET('/apps')),
				call(api.GET('/app-catalogs'))
			]);
			apps = list.apps;
			categories = list.categories;
			sources = srcs;
			updates = canAnywhere('stack:read')
				? (await call(api.GET('/app-updates')).catch(() => ({ updates: [] }))).updates
				: [];
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	usePolling(load, 60_000);

	/** CON10ER Cloud: choose and start; a full plan is told before the form. */
	const cloud = $derived(!!meCloud());
	$effect(() => {
		if (cloud) void workspace.refresh().catch(() => undefined);
	});
	function start(a: AppSummary) {
		if (workspace.value && limitReached(workspace.value, 'stacks'))
			planLimit.show('stacks', shortAppName(a));
		else void goto(installHref(a));
	}

	const tenantName = $derived(meTenant()?.activeName);
	const shown = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (apps ?? []).filter(
			(a) =>
				(!category || a.category === category) &&
				(!source || a.sourceId === source) &&
				(!q ||
					`${a.name} ${a.description.de} ${a.description.en} ${a.id} ${(a.keywords ?? []).join(' ')}`
						.toLowerCase()
						.includes(q))
		);
	});
	const canManage = $derived(session.can('git:manage'));
	const gitAllowed = $derived(sources?.gitAllowed ?? false);

	function sourceLine(s: AppCatalogSource): string {
		const count = m.app_src_count({ count: s.appCount });
		if (s.kind === 'official') {
			const parts = [];
			if (s.version) parts.push(m.app_src_version({ version: s.version }));
			parts.push(count);
			if (s.fetchedAt) parts.push(m.app_src_checked({ when: formatRelative(s.fetchedAt) }));
			return parts.join(' · ');
		}
		return `${s.ref ? ' @ ' + s.ref : ''} · ${count}`;
	}

	function edit(s: AppCatalogSource) {
		editing = s;
		dialogOpen = true;
	}

	function add() {
		editing = undefined;
		dialogOpen = true;
	}

	async function refresh(s: AppCatalogSource) {
		refreshing = s.id;
		try {
			const r = await call(
				api.POST('/app-catalogs/{sourceId}/refresh', { params: { path: { sourceId: s.id } } })
			);
			if (r.lastError) toasts.error(m.app_src_read_failed({ name: r.name }), r.lastError);
			else toasts.success(m.app_src_refreshed({ name: r.name, count: r.appCount }));
			await load();
		} catch (err) {
			toasts.error(m.app_src_read_failed({ name: s.name }), errorMessage(err));
		} finally {
			refreshing = '';
		}
	}
</script>

<svelte:head><title>{m.app_nav()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader
		title={m.app_nav()}
		subtitle={cloud
			? m.cloud_apps_text()
			: tenantName
				? m.app_subtitle_tenant({ tenant: tenantName })
				: m.app_subtitle()}
	/>

	{#if failure}<Notice kind="error" title={m.app_load_failed()}>{failure}</Notice>{/if}

	<div class="grid items-start gap-4 {cloud ? '' : '@main-xl:grid-cols-[minmax(0,1fr)_300px]'}">
		<div class="flex min-w-0 flex-col gap-4">
			{#if !cloud}
				<div
					class="flex items-start gap-2.5 rounded-[10px] border border-[#A5E3F8] bg-[#E8F7FD] px-3.5 py-3 text-[13px] leading-[1.55]"
					role="note"
				>
					<svg
						class="mt-0.5 size-4 shrink-0 text-[#075985]"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						stroke-width="2"
						stroke-linecap="round"
						aria-hidden="true"
					>
						<circle cx="12" cy="12" r="9" /><path d="M12 11v5M12 8h.01" />
					</svg>
					<span>{m.app_notice()}</span>
				</div>
			{/if}

			<div class="flex flex-wrap gap-2.5">
				<label
					class="flex h-[38px] min-w-0 flex-[1_1_260px] items-center gap-2 rounded-lg border border-line-strong bg-card px-2.5"
				>
					<Search class="size-[15px] shrink-0 text-[#5B6478]" aria-hidden="true" />
					<input
						bind:value={query}
						placeholder={m.app_search()}
						aria-label={m.app_search()}
						class="min-w-0 flex-1 border-0 bg-transparent text-[13px] outline-none"
					/>
				</label>
				{#if !cloud || (sources?.sources.length ?? 0) > 1}
					<label
						class="inline-flex h-[38px] items-center gap-1 rounded-lg border border-line bg-card pr-1 pl-3 text-[13px]"
					>
						<span>{m.app_catalog_label()}</span>
						<select
							bind:value={source}
							class="h-full cursor-pointer border-0 bg-transparent pr-1 text-[13px] outline-none"
							aria-label={m.app_catalog_filter()}
						>
							<option value="">{m.app_catalog_all()}</option>
							{#each sources?.sources ?? [] as s (s.id)}
								<option value={s.id}>{sourceName(s.id, s.name)}</option>
							{/each}
						</select>
					</label>
				{/if}
				{#if cloud && mayStart()}
					<a href="/stacks?env=cloud&new=1" class="btn btn-secondary h-[38px] text-ink">
						{m.cloud_paste_compose()}
					</a>
					{#if session.can('git:manage')}
						<a
							href="/stacks?env=cloud&new=1&source=git"
							class="btn btn-secondary h-[38px] text-ink"
						>
							{m.cloud_from_git()}
						</a>
					{/if}
				{/if}
			</div>

			<div class="flex flex-wrap gap-1.5" role="group" aria-label={m.app_categories()}>
				{#each ['', ...categories] as c (c)}
					<button
						type="button"
						aria-pressed={category === c}
						onclick={() => (category = c)}
						class="h-8 rounded-full border px-3 text-[13px] font-semibold {category === c
							? 'border-brand-blue bg-[#EAF1FC] text-brand-blue'
							: 'border-line bg-card text-ink'}"
					>
						{c ? categoryLabel(c) : m.app_cat_all()}
					</button>
				{/each}
			</div>

			{#if !apps}
				<div class="card p-6"><Spinner label={m.common_loading()} /></div>
			{:else if shown.length === 0}
				<div class="card p-6 text-sm text-ink-muted">{m.app_none()}</div>
			{:else if cloud}
				<div class="grid grid-cols-1 gap-3 sm:grid-cols-2 @main-lg:grid-cols-3">
					{#each startAppsFirst(shown) as a (a.sourceId + '/' + a.id)}
						<StartAppCard app={a} disabled={!mayStart()} onstart={() => start(a)} />
					{/each}
				</div>
			{:else}
				<div class="grid grid-cols-1 gap-4 sm:grid-cols-2 @main-lg:grid-cols-4">
					{#each shown as a (a.sourceId + '/' + a.id)}<AppTile app={a} />{/each}
				</div>
			{/if}
		</div>

		<div class={cloud ? 'grid items-start gap-4 @main-lg:grid-cols-2' : 'flex flex-col gap-4'}>
			{#if !cloud || (canManage && gitAllowed)}
				<section class="card flex flex-col gap-3.5 p-4">
					<h2 class="font-display text-base font-bold">{m.app_catalogs()}</h2>
					{#each sources?.sources ?? [] as s (s.id)}
						<div class="flex flex-col gap-1 rounded-lg border border-line px-3 py-2.5">
							<span class="flex items-center justify-between gap-2">
								{#if s.kind === 'git' && s.editable && canManage}
									<button
										type="button"
										class="text-left text-[13px] font-bold hover:text-brand-blue"
										onclick={() => edit(s)}
									>
										{s.name}
									</button>
								{:else}
									<b class="text-[13px]">{sourceName(s.id, s.name)}</b>
								{/if}
								{#if s.kind === 'official'}
									{#if s.signature === 'signed'}
										<span
											class="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap text-[#0F766E]"
										>
											<span class="size-[7px] shrink-0 rounded-full bg-[#14B8A6]"
											></span>{m.app_signed()}
										</span>
									{:else}
										<span class="text-xs font-semibold text-danger-ink">{m.app_sig_invalid()}</span>
									{/if}
								{:else}
									<span class="flex items-center gap-1.5">
										{#if canManage && gitAllowed}
											<button
												type="button"
												class="text-ink-muted hover:text-brand-blue"
												title={m.app_src_refresh()}
												aria-label={m.app_src_refresh_named({ name: s.name })}
												disabled={refreshing === s.id}
												onclick={() => refresh(s)}
											>
												<RefreshCw
													class="size-3.5 {refreshing === s.id ? 'animate-spin' : ''}"
													aria-hidden="true"
												/>
											</button>
										{/if}
										<span
											class="rounded bg-[#EEF2FF] px-[7px] py-0.5 text-[10.5px] font-bold tracking-[.05em] whitespace-nowrap text-[#3730A3]"
										>
											PRO
										</span>
									</span>
								{/if}
							</span>
							<span class="text-xs text-ink-muted">
								{#if s.kind === 'git'}<span class="font-mono text-[11.5px]">
										{shortRepo(s.url)}
									</span>{/if}{sourceLine(s)}
							</span>
							{#if s.kind === 'git' && s.signature === 'unsigned'}
								<span class="text-xs font-semibold text-warning-ink">{m.app_src_unsigned()}</span>
							{:else if s.kind === 'git' && s.signature === 'signed'}
								<span class="text-xs font-semibold text-[#0F766E]">{m.app_signed()}</span>
							{:else if s.kind === 'git' && s.signature === 'invalid'}
								<span class="text-xs font-semibold text-danger-ink">{m.app_sig_invalid()}</span>
							{/if}
							{#if s.lastError}
								<span class="text-xs text-danger-ink">{s.lastError}</span>
							{/if}
							{#if !s.enabled}
								<span class="text-xs text-ink-muted">{m.app_src_disabled()}</span>
							{/if}
						</div>
					{/each}
					{#if canManage}
						<button
							type="button"
							class="btn btn-secondary h-9 justify-center"
							disabled={!gitAllowed}
							onclick={add}
						>
							{m.app_src_add()}
						</button>
						{#if sources && !gitAllowed}
							<p class="text-xs text-ink-muted">
								{m.app_src_pro()}
								<a href="/settings/server/license" class="font-semibold">{m.app_src_pro_link()}</a>
							</p>
						{/if}
					{/if}
				</section>
			{/if}
			{#if !cloud || updates.length}
				<section class="card flex flex-col gap-3.5 p-4">
					<h2 class="font-display text-base font-bold">{m.app_updates()}</h2>
					{#if updates.length === 0}
						<p class="text-[13px] text-ink-muted">{m.app_updates_none()}</p>
					{/if}
					{#each updates as u (u.stackId)}
						{@const ua = apps?.find((a) => a.id === u.appId && a.sourceId === u.sourceId)}
						<div class="flex flex-col gap-1">
							<div class="flex items-center justify-between gap-2 text-[13px]">
								<span class="flex min-w-0 items-center gap-2">
									{#if ua}<AppIcon
											text={ua.icon.text}
											color={ua.icon.color}
											logo={ua.icon.logoUrl}
											size="sm"
										/>{/if}
									<span><b>{u.appName}</b> {u.fromVersion} → {u.toVersion}</span>
								</span>
								<a href="/stacks/{u.stackId}?app=update" class="font-semibold">{m.app_preview()}</a>
							</div>
							<span class="text-xs text-ink-muted">
								{m.app_update_where({ stack: u.stackName, host: u.environmentName })}
							</span>
						</div>
					{/each}
				</section>
			{/if}
			{#if !cloud}
				<LiveHelp
					text={m.app_help_text()}
					bullets={[m.app_help_b1(), m.app_help_b2()]}
					handbook="app-vorlagen/katalog"
					handbookLabel={m.app_help_link()}
					question={m.app_ai_q()}
					answer={m.app_ai_a()}
					prompt={m.app_ai_q()}
				/>
			{/if}
		</div>
	</div>
</div>

<CatalogSourceDialog bind:open={dialogOpen} source={editing} onsaved={load} />
