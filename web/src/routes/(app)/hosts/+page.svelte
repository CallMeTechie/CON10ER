<script lang="ts">
	import { Check, ChevronDown, Funnel, Plus, X } from '@lucide/svelte';
	import { goto } from '$app/navigation';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import HostCard from '#lib/components/HostCard.svelte';
	import HostEditPanel from '#lib/components/HostEditPanel.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import HostTable from '#lib/components/HostTable.svelte';
	import HostPlatformTable from '#lib/components/HostPlatformTable.svelte';
	import PlatformCards from '#lib/components/PlatformCards.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import RenameHostDialog from '#lib/components/RenameHostDialog.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type HostLabelSummary
	} from '#lib/api/client.ts';
	import { envRuntime, runtimeLabel, validLabel } from '#lib/hostlabels.ts';
	import { badgeKind } from '#lib/runtimes.ts';
	import { hostFilter } from '#lib/shell.svelte.ts';
	import { olderVersion } from '#lib/agentcommand.ts';
	import { limitReached, meCloud, planLimit, planName, workspace } from '#lib/cloud.svelte.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { useHostStats } from '#lib/hoststats.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { ingress } from '#lib/ingress.svelte.ts';
	import type { ProxyRoute } from '#lib/proxy.ts';

	useBreadcrumbs(() => [{ label: m.nav_hosts() }]);

	let environments = $state<Environment[] | undefined>();
	let failure = $state('');

	let serverVersion = $state<string | undefined>();
	let stackCounts = $state<Record<string, number>>({});
	let renameOpen = $state(false);
	let renameTarget = $state<Environment | undefined>();
	let deleteOpen = $state(false);
	let deleteTarget = $state<Environment | undefined>();
	let deleting = $state(false);
	let shellTarget = $state<Environment | undefined>();
	let shellOpen = $state(false);
	let shellAck = $state(false);
	let shellBusy = $state(false);
	let labelSummary = $state<HostLabelSummary | undefined>();
	let editId = $state('');
	const editTarget = $derived(environments?.find((e) => e.id === editId));

	const canManage = $derived(session.can('environment:manage'));
	// CON10ER Cloud (0.11.0): how many hosts the plan has left.
	$effect(() => {
		void environments?.length;
		if (meCloud()) void workspace.refresh().catch(() => undefined);
	});
	const hostsFull = $derived(!!meCloud() && !workspace.value?.features.ownHosts);
	// The column "Eingang" (M30): how GateControl or CON10ER Edge reaches each host.
	$effect(() => {
		if (canAnywhere('proxy:read')) void ingress.load(true);
	});
	const ingressHosts = $derived(
		ingress.value && ingress.value.mode !== 'none'
			? Object.fromEntries(ingress.value.hosts.map((h) => [h.environmentId, h]))
			: undefined
	);
	// All platforms (M31): every host with how the entrance reaches it.
	const platformHosts = $derived(
		ingress.value
			? Object.fromEntries(ingress.value.hosts.map((h) => [h.environmentId, h]))
			: undefined
	);
	const ingressName = $derived(
		ingress.value?.mode === 'edge'
			? 'CON10ER Edge'
			: ingress.value?.mode === 'gatecontrol'
				? 'GateControl'
				: m.plat_mode_none()
	);
	const modeText = $derived(
		ingress.value?.mode === 'edge'
			? m.plat_mode_edge()
			: ingress.value?.mode === 'gatecontrol'
				? m.plat_mode_gatecontrol()
				: m.plat_mode_none_text()
	);
	const tenantCount = $derived(
		new Set((environments ?? []).map((e) => e.tenantId).filter(Boolean)).size
	);
	const showTenants = $derived((session.me?.tenant?.tenants?.length ?? 0) > 1);
	/** Routes, for an example target on the cluster cards. */
	let routes = $state<ProxyRoute[]>([]);
	$effect(() => {
		if (!canAnywhere('proxy:read')) return;
		call(api.GET('/proxy/routes')).then(
			(list) => (routes = list),
			() => undefined
		);
	});
	/** The question of the assistant card: a host without entrance, else a swarm hint. */
	const aiExample = $derived.by(() => {
		const hosts = ingress.value?.hosts ?? [];
		const tcp = hosts.find((h) => h.state === 'needs_agent');
		if (tcp)
			return {
				q: m.plat_ai_q_none({ name: tcp.name }),
				a:
					tcp.connection === 'tcp'
						? m.plat_ai_a_tcp({ name: tcp.name })
						: m.plat_ai_a_rootless({ name: tcp.name })
			};
		const sw = hosts.find((h) => h.networks?.length);
		if (sw?.networks?.[0])
			return {
				q: m.plat_ai_q_swarm({ network: sw.networks[0].composeName }),
				a: m.plat_ai_a_swarm({ network: sw.networks[0].composeName })
			};
		return { q: m.plat_ai_q_k8s(), a: m.plat_ai_a_k8s() };
	});

	async function load() {
		try {
			const list = await call(api.GET('/environments'));
			// By name, this server (local) last as in the design.
			environments = list.sort(
				(a, b) =>
					(a.kind === 'local' ? 1 : 0) - (b.kind === 'local' ? 1 : 0) ||
					a.name.localeCompare(b.name)
			);
			failure = '';
			void loadStackCounts(list);
			void loadLabelSummary();
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	async function loadLabelSummary() {
		try {
			labelSummary = await call(api.GET('/host-labels'));
		} catch {
			// Only the suggestions are missing then.
		}
	}

	/** Stacks per online host for the card footers; failures only hide the number. */
	async function loadStackCounts(list: Environment[]) {
		if (!session.can('stack:read')) return;
		const counts: Record<string, number> = {};
		await Promise.all(
			list
				.filter((e) => e.status === 'online')
				.map((e) =>
					call(api.GET('/environments/{envId}/stacks', { params: { path: { envId: e.id } } })).then(
						(stacks) => (counts[e.id] = stacks.length),
						() => undefined
					)
				)
		);
		stackCounts = counts;
	}

	$effect(() => {
		call(api.GET('/system/info')).then(
			(info) => (serverVersion = info.version),
			() => undefined
		);
	});

	const refresh = usePolling(load, 10_000);

	const onlineIds = $derived(
		(environments ?? []).filter((e) => e.status === 'online').map((e) => e.id)
	);
	const hostStats = useHostStats(() => onlineIds);
	// Fetch stats as soon as a host comes online instead of waiting for the next tick.
	let knownOnline = '';
	$effect(() => {
		const key = onlineIds.join(',');
		if (key !== knownOnline) {
			knownOnline = key;
			if (key) void hostStats.refresh();
		}
	});

	const shown = $derived((environments ?? []).filter((e) => hostFilter.matches(e)));
	const hiddenCount = $derived((environments?.length ?? 0) - shown.length);

	const summary = $derived.by(() => {
		const list = environments ?? [];
		const online = list.filter((e) => e.status === 'online').length;
		if (!hostFilter.active && ingress.value)
			return [
				list.length === 1 ? m.plat_sub_host_one() : m.plat_sub_hosts({ count: list.length }),
				...(showTenants && tenantCount > 0
					? [
							tenantCount === 1
								? m.plat_sub_tenant_one()
								: m.plat_sub_tenants({ count: tenantCount })
						]
					: []),
				m.plat_sub_ingress({ ingress: ingressName })
			].join(' · ');
		return hostFilter.active
			? m.host2_subtitle_filtered({ total: list.length, online, shown: shown.length })
			: runtimeCount(list) === 1
				? m.rt_subtitle_one({ total: list.length, online })
				: m.rt_subtitle({ total: list.length, online, runtimes: runtimeCount(list) });
	});

	/** Distinct runtime badges (Docker, Podman, TCP, …) among the hosts. */
	function runtimeCount(list: Environment[]): number {
		return new Set(list.map(badgeKind)).size;
	}

	// Cards or list; remembered in this browser.
	const VIEW_KEY = 'con10er.hosts.view';
	let view = $state<'cards' | 'list'>(readView());

	function readView(): 'cards' | 'list' {
		try {
			return localStorage.getItem(VIEW_KEY) === 'list' ? 'list' : 'cards';
		} catch {
			return 'cards';
		}
	}

	function setView(v: 'cards' | 'list') {
		view = v;
		if (v === 'list') editId = '';
		try {
			localStorage.setItem(VIEW_KEY, v);
		} catch {
			// Private browsing: the choice lasts for this page only.
		}
	}

	const agentUpdate = (env: Environment) =>
		env.kind === 'agent' && olderVersion(env.agentVersion, serverVersion);

	// Filter bar: the sidebar switch and the frequent labels show while a
	// filter is set, the host editor is open or the filter has the focus.
	let filterText = $state(hostFilter.text);
	let filterFocus = $state(false);
	const filterCard = $derived(hostFilter.active || hostFilter.sidebar || !!editTarget);
	const locations = $derived(labelSummary?.locations ?? []);
	const runtimes = $derived(
		[...new Set((environments ?? []).map(envRuntime))].sort((a, b) => a.localeCompare(b))
	);
	const frequent = $derived(
		(labelSummary?.labels ?? [])
			.map((l) => l.value)
			.filter((v) => !hostFilter.labels.includes(v))
			.slice(0, 5)
	);

	const locationText = $derived(
		hostFilter.location
			? m.host2_filter_location({ location: hostFilter.location })
			: m.host2_filter_location_all()
	);
	const runtimeText = $derived(
		hostFilter.runtime
			? m.host2_filter_runtime({ runtime: runtimeLabel(hostFilter.runtime) })
			: m.host2_filter_runtime_all()
	);

	const dropClass =
		'inline-flex h-[38px] items-center gap-2 rounded-lg border border-line bg-card px-3 text-[13px] font-medium hover:border-line-strong';

	function setLocation(v: string) {
		hostFilter.location = v;
		hostFilter.save();
	}

	function setRuntime(v: string) {
		hostFilter.runtime = v;
		hostFilter.save();
	}

	const locationItems = $derived<MenuEntry[]>([
		{
			label: m.host2_filter_all(),
			icon: hostFilter.location ? undefined : Check,
			onselect: () => setLocation('')
		},
		...locations.map((l) => ({
			label: `${l.value} (${l.count})`,
			icon: hostFilter.location === l.value ? Check : undefined,
			onselect: () => setLocation(l.value)
		}))
	]);

	const runtimeItems = $derived<MenuEntry[]>([
		{
			label: m.host2_filter_all(),
			icon: hostFilter.runtime ? undefined : Check,
			onselect: () => setRuntime('')
		},
		...runtimes.map((r) => ({
			label: runtimeLabel(r),
			icon: hostFilter.runtime === r ? Check : undefined,
			onselect: () => setRuntime(r)
		}))
	]);

	function addFilterLabel(l: string) {
		if (!hostFilter.labels.includes(l)) hostFilter.labels = [...hostFilter.labels, l];
		hostFilter.save();
	}

	function removeFilterLabel(l: string) {
		hostFilter.labels = hostFilter.labels.filter((x) => x !== l);
		hostFilter.save();
	}

	$effect(() => {
		hostFilter.text = filterText;
	});

	/** Enter turns a known label (or any key=value) into a chip; other text filters by name. */
	function onFilterKey(e: KeyboardEvent) {
		const v = filterText.trim();
		if (e.key === 'Enter' && v) {
			const known = (labelSummary?.labels ?? []).some((l) => l.value === v);
			if (validLabel(v) && (known || v.includes('='))) {
				e.preventDefault();
				addFilterLabel(v);
				filterText = '';
			}
		} else if (e.key === 'Backspace' && !filterText) {
			const last = hostFilter.labels.at(-1);
			if (last) removeFilterLabel(last);
		}
	}

	function resetFilter() {
		filterText = '';
		hostFilter.reset();
	}

	function openEdit(env: Environment) {
		editId = env.id;
		if (view === 'list') setView('cards');
		void loadLabelSummary();
	}

	/** Enrolling a pending agent happens on "Host hinzufügen". */
	function openEnroll(env: Environment) {
		void goto(`/hosts/new?enroll=${encodeURIComponent(env.id)}`);
	}

	function openScanSettings(env: Environment) {
		renameTarget = env;
		renameOpen = true;
	}

	function openDelete(env: Environment) {
		deleteTarget = env;
		deleteOpen = true;
	}

	async function setHostShell(env: Environment, on: boolean) {
		shellBusy = true;
		try {
			await call(
				api.PATCH('/environments/{envId}', {
					params: { path: { envId: env.id } },
					body: { hostShellEnabled: on }
				})
			);
			toasts.success(
				on
					? m.host_shell_enabled_toast({ name: env.name })
					: m.host_shell_disabled_toast({ name: env.name })
			);
			shellOpen = false;
			await refresh();
		} catch (err) {
			toasts.error(m.host_shell_toggle_failed(), errorMessage(err));
		} finally {
			shellBusy = false;
		}
	}

	/** Switching on needs an explicit confirmation; switching off is always safe. */
	function toggleHostShell(env: Environment, on: boolean) {
		if (!on) {
			void setHostShell(env, false);
			return;
		}
		shellTarget = env;
		shellAck = false;
		shellOpen = true;
	}

	async function confirmDelete() {
		const env = deleteTarget;
		if (!env) return;
		deleting = true;
		try {
			await call(api.DELETE('/environments/{envId}', { params: { path: { envId: env.id } } }));
			toasts.success(m.hosts_deleted({ name: env.name }));
			deleteOpen = false;
			await refresh();
		} catch (err) {
			toasts.error(m.hosts_delete_failed({ name: env.name }), errorMessage(err));
		} finally {
			deleting = false;
		}
	}
</script>

<svelte:head><title>{m.nav_hosts()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.nav_hosts()} subtitle={environments ? summary : undefined}>
		{#snippet actions()}
			{#if canManage && !(view === 'list' && platformHosts)}
				{#if hostsFull && workspace.value}
					<!-- CON10ER Cloud: the plan is used up; the dialog explains the way on. -->
					<span
						class="self-center rounded-full bg-chip-warn px-2.5 py-1 text-[11px] font-semibold tracking-wide text-warning-ink uppercase"
					>
						{m.cloud_lim_badge_hosts({
							used: workspace.value.usage.stacks,
							limit: workspace.value.limits.stacks,
							plan: planName(workspace.value.plan)
						})}
					</span>
					<button type="button" class="btn btn-primary" onclick={() => planLimit.show('stacks')}>
						<Plus class="size-4" aria-hidden="true" />
						{m.hosts_add()}
					</button>
				{:else}
					<a href="/hosts/new" class="btn btn-primary">
						<Plus class="size-4" aria-hidden="true" />
						{m.hosts_add()}
					</a>
				{/if}
			{/if}
		{/snippet}
	</PageHeader>

	{#if failure}
		<Notice kind="error" title={m.hosts_load_failed()}>{failure}</Notice>
	{/if}

	{#if !environments && !failure}
		<Spinner label={m.common_loading()} />
	{:else if environments && environments.length === 0}
		<div class="card p-6 text-sm text-ink-muted">{m.dashboard_no_hosts()}</div>
	{:else if environments}
		<div
			class="grid items-start gap-4 {editTarget
				? '@main-xl:grid-cols-[minmax(0,1fr)_460px]'
				: 'grid-cols-1'}"
		>
			<div class="flex min-w-0 flex-col gap-4">
				<section
					aria-label={m.host2_filter_region()}
					class="flex flex-col {filterCard
						? 'gap-2.5 rounded-xl border border-line bg-card px-3.5 py-3'
						: 'gap-2'}"
					onfocusout={(e) => {
						const next = e.relatedTarget as Node | null;
						if (!next || !e.currentTarget.contains(next)) filterFocus = false;
					}}
				>
					<div class="flex flex-wrap items-center gap-2">
						<label
							class="flex min-h-[38px] flex-[1_1_320px] items-center gap-2 rounded-lg border border-line-strong bg-card px-2.5 focus-within:border-brand-blue"
						>
							<Funnel class="size-[15px] shrink-0 text-ink-faint" aria-hidden="true" />
							{#each hostFilter.labels as l (l)}
								<span
									class="inline-flex shrink-0 items-center gap-1.5 rounded-md bg-brand-blue px-2 py-[3px] font-mono text-xs text-white"
								>
									{l}
									<button
										type="button"
										class="grid"
										aria-label={m.host2_filter_remove({ label: l })}
										onclick={() => removeFilterLabel(l)}
									>
										<X class="size-2.5" strokeWidth={3} aria-hidden="true" />
									</button>
								</span>
							{/each}
							<input
								class="min-w-0 flex-1 border-0 bg-transparent text-[13px] outline-none"
								placeholder={m.host2_filter_placeholder()}
								aria-label={m.host2_filter_label()}
								bind:value={filterText}
								onkeydown={onFilterKey}
								onfocus={() => (filterFocus = true)}
							/>
						</label>
						<Menu label={locationText} items={locationItems} align="start" triggerClass={dropClass}>
							{#snippet trigger()}
								{locationText}
								<ChevronDown class="size-3 text-ink-muted" strokeWidth={2.4} aria-hidden="true" />
							{/snippet}
						</Menu>
						<Menu label={runtimeText} items={runtimeItems} align="start" triggerClass={dropClass}>
							{#snippet trigger()}
								{runtimeText}
								<ChevronDown class="size-3 text-ink-muted" strokeWidth={2.4} aria-hidden="true" />
							{/snippet}
						</Menu>
						{#if !editTarget}
							<div
								role="group"
								aria-label={m.rt_view_label()}
								class="inline-flex gap-0.5 rounded-[9px] bg-[#e9edf3] p-[3px]"
							>
								<button
									type="button"
									aria-pressed={view === 'cards'}
									class="h-[30px] rounded-[7px] px-3 text-[13px] {view === 'cards'
										? 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]'
										: 'font-medium text-ink-muted'}"
									onclick={() => setView('cards')}
								>
									{m.rt_view_cards()}
								</button>
								<button
									type="button"
									aria-pressed={view === 'list'}
									class="h-[30px] rounded-[7px] px-3 text-[13px] {view === 'list'
										? 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]'
										: 'font-medium text-ink-muted'}"
									onclick={() => setView('list')}
								>
									{m.rt_view_list()}
								</button>
							</div>
						{/if}
					</div>
					{#if filterCard || filterFocus}
						<span class="text-[13px]">
							<Toggle
								checked={hostFilter.sidebar}
								label={m.host2_filter_sidebar()}
								showLabel
								onchange={(on) => {
									hostFilter.sidebar = on;
									hostFilter.save();
								}}
							/>
						</span>
						{#if frequent.length}
							<div class="flex flex-wrap items-center gap-1.5 text-xs text-ink-muted">
								<span>{m.host2_filter_frequent()}</span>
								{#each frequent as l (l)}
									<button
										type="button"
										class="h-[26px] rounded-md border border-line bg-card px-[9px] font-mono text-xs text-ink hover:border-brand-blue"
										onclick={() => addFilterLabel(l)}
									>
										{l}
									</button>
								{/each}
							</div>
						{/if}
					{/if}
				</section>

				{#if view === 'list' && platformHosts}
					<HostPlatformTable
						environments={shown}
						ingressHosts={platformHosts}
						{modeText}
						{showTenants}
						{canManage}
						onenroll={openEnroll}
						onrename={openEdit}
						onscansettings={openScanSettings}
						ondelete={openDelete}
						onhostshell={toggleHostShell}
					/>
				{:else if view === 'list'}
					<HostTable
						environments={shown}
						{stackCounts}
						updateAvailable={agentUpdate}
						{canManage}
						onenroll={openEnroll}
						onrename={openEdit}
						onscansettings={openScanSettings}
						ondelete={openDelete}
						onhostshell={toggleHostShell}
						{ingressHosts}
					/>
				{:else}
					<div
						class="grid gap-4 {editTarget
							? 'grid-cols-[repeat(auto-fill,minmax(260px,1fr))]'
							: 'grid-cols-[repeat(auto-fill,minmax(280px,1fr))]'}"
					>
						{#each shown as env (env.id)}
							<HostCard
								{env}
								{canManage}
								selected={env.id === editId}
								compact={!!editTarget}
								stats={hostStats.state.stats[env.id]}
								statsFailed={hostStats.state.failed[env.id]}
								stackCount={stackCounts[env.id]}
								updateAvailable={agentUpdate(env)}
								onenroll={() => openEnroll(env)}
								onrename={() => openEdit(env)}
								onscansettings={() => openScanSettings(env)}
								ondelete={() => openDelete(env)}
								onhostshell={(on) => toggleHostShell(env, on)}
							/>
						{/each}
					</div>
				{/if}
				{#if platformHosts && !editTarget}
					{@const hasClusters = shown.some(
						(e) => (e.runtime === 'kubernetes' || e.runtime === 'swarm') && platformHosts?.[e.id]
					)}
					<div
						class="grid items-start gap-4 {hasClusters
							? '@main-xl:grid-cols-[minmax(0,1fr)_300px]'
							: ''}"
					>
						{#if hasClusters}
							<div class="min-w-0">
								<PlatformCards environments={shown} ingressHosts={platformHosts} {routes} />
							</div>
						{/if}
						<LiveHelp
							row={!hasClusters}
							text={m.plat_help_text()}
							bullets={[m.plat_help_b1(), m.plat_help_b2(), m.plat_help_b3()]}
							handbook="hosts/plattformen"
							handbookLabel={m.plat_help_link()}
							question={aiExample.q}
							answer={aiExample.a}
							prompt={aiExample.q}
						/>
					</div>
				{/if}
				{#if hiddenCount > 0}
					<p class="text-[13px] text-ink-muted">
						{hiddenCount === 1 ? m.host2_hidden_one() : m.host2_hidden({ count: hiddenCount })} ·
						<button
							type="button"
							class="font-semibold text-brand-blue hover:underline"
							onclick={resetFilter}
						>
							{m.common_reset_filter()}
						</button>
					</p>
				{/if}
			</div>
			{#if editTarget}
				<HostEditPanel
					env={editTarget}
					summary={labelSummary}
					onclose={() => (editId = '')}
					onsaved={() => {
						editId = '';
						void refresh();
					}}
				/>
			{/if}
		</div>
	{/if}
</div>

<ConfirmDialog
	bind:open={shellOpen}
	title={m.host_shell_enable_title({ name: shellTarget?.name ?? '' })}
	confirmLabel={m.host_shell_enable_confirm()}
	danger
	busy={shellBusy || !shellAck}
	onconfirm={() => shellTarget && setHostShell(shellTarget, true)}
>
	<div class="flex flex-col gap-3 text-sm">
		<Notice kind="warning">{m.host_shell_enable_warning()}</Notice>
		<p class="text-ink-muted">{m.host_shell_enable_conditions()}</p>
		<label class="flex items-start gap-3">
			<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={shellAck} />
			<span class="font-medium">{m.host_shell_enable_ack()}</span>
		</label>
	</div>
</ConfirmDialog>

{#if canManage}
	<RenameHostDialog bind:open={renameOpen} env={renameTarget} onsaved={() => refresh()} />
	<ConfirmDialog
		bind:open={deleteOpen}
		title={m.hosts_delete_title({ name: deleteTarget?.name ?? '' })}
		description={m.hosts_delete_description()}
		confirmLabel={m.hosts_delete_confirm()}
		danger
		busy={deleting}
		onconfirm={confirmDelete}
	>
		<p class="text-sm text-ink-muted">
			{deleteTarget?.kind === 'agent' ? m.hosts_delete_agent_note() : m.rt_delete_direct_note()}
		</p>
	</ConfirmDialog>
{/if}
