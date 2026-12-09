<script lang="ts">
	import { Plus } from '@lucide/svelte';
	import { tick } from 'svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import HostCard from '#lib/components/HostCard.svelte';
	import HostEnrollPanel from '#lib/components/HostEnrollPanel.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import RenameHostDialog from '#lib/components/RenameHostDialog.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { olderVersion } from '#lib/agentcommand.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { useHostStats } from '#lib/hoststats.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_hosts() }]);

	let environments = $state<Environment[] | undefined>();
	let failure = $state('');

	let enrollTarget = $state<Environment | undefined>();
	let nameInput = $state<HTMLInputElement | undefined>();
	let enrollPanel = $state<HTMLDivElement | undefined>();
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

	const canManage = $derived(session.can('environment:manage'));

	async function load() {
		try {
			const list = await call(api.GET('/environments'));
			// Local host first, then by name.
			environments = list.sort(
				(a, b) =>
					(a.kind === 'local' ? 0 : 1) - (b.kind === 'local' ? 0 : 1) ||
					a.name.localeCompare(b.name)
			);
			failure = '';
			void loadStackCounts(list);
		} catch (err) {
			failure = errorMessage(err);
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

	const summary = $derived.by(() => {
		const list = environments ?? [];
		return m.host_page_subtitle({
			total: list.length,
			online: list.filter((e) => e.status === 'online').length
		});
	});

	const shellHosts = $derived((environments ?? []).filter((e) => e.hostShellEnabled).length);

	async function openAdd() {
		enrollTarget = undefined;
		enrollPanel?.scrollIntoView({ behavior: 'smooth', block: 'center' });
		await tick();
		nameInput?.focus({ preventScroll: true });
	}

	function openEnroll(env: Environment) {
		enrollTarget = env;
		enrollPanel?.scrollIntoView({ behavior: 'smooth', block: 'center' });
	}

	function openRename(env: Environment) {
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
			{#if canManage}
				<button type="button" class="btn btn-primary" onclick={openAdd}>
					<Plus class="size-4" aria-hidden="true" />
					{m.hosts_add()}
				</button>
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
		<div class="grid grid-cols-[repeat(auto-fill,minmax(280px,1fr))] gap-4">
			{#each environments as env (env.id)}
				<HostCard
					{env}
					{canManage}
					stats={hostStats.state.stats[env.id]}
					statsFailed={hostStats.state.failed[env.id]}
					stackCount={stackCounts[env.id]}
					updateAvailable={env.kind === 'agent' && olderVersion(env.agentVersion, serverVersion)}
					onenroll={() => openEnroll(env)}
					onrename={() => openRename(env)}
					ondelete={() => openDelete(env)}
					onhostshell={(on) => toggleHostShell(env, on)}
				/>
			{/each}
		</div>
	{/if}

	<div class="grid items-start gap-4 lg:grid-cols-[minmax(0,1.4fr)_minmax(280px,1fr)]">
		{#if canManage}
			<div bind:this={enrollPanel}>
				<HostEnrollPanel target={enrollTarget} bind:nameInput onchange={() => refresh()} />
			</div>
		{/if}
		<section class="card flex flex-col gap-3 p-5" aria-labelledby="agent-rights-title">
			<h2 id="agent-rights-title" class="font-display text-base font-bold">
				{m.host_rights_title()}
			</h2>
			<p class="text-[13px] leading-relaxed text-ink-muted">{m.host_rights_text()}</p>
			<dl class="flex flex-col gap-2 text-[13px]">
				<div class="flex justify-between gap-3">
					<dt>{m.host_rights_docker()}</dt>
					<dd class="font-semibold text-success-ink">{m.host_rights_allowed()}</dd>
				</div>
				<div class="flex justify-between gap-3">
					<dt>{m.host_rights_exec()}</dt>
					<dd class="font-semibold text-success-ink">{m.host_rights_allowed_logged()}</dd>
				</div>
				<div class="flex justify-between gap-3">
					<dt>{m.host_rights_files()}</dt>
					<dd class="font-semibold text-success-ink">{m.host_rights_allowed()}</dd>
				</div>
				<div class="flex justify-between gap-3">
					<dt>{m.host_rights_shell()}</dt>
					<dd class="font-semibold {shellHosts ? 'text-warning-ink' : 'text-danger-ink'}">
						{shellHosts ? m.host_rights_shell_on({ count: shellHosts }) : m.host_rights_off()}
					</dd>
				</div>
			</dl>
			<p class="rounded-lg bg-page p-2.5 text-xs leading-normal text-ink-muted">
				{m.host_rights_shell_note_before()}
				<code class="font-mono">host:shell</code>{m.host_rights_shell_note_after()}
			</p>
		</section>
	</div>
	{#if environments?.length}
		<p class="text-[13px] text-ink-muted">{m.hosts_auto_refresh()}</p>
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
		<p class="text-sm text-ink-muted">{m.hosts_delete_agent_note()}</p>
	</ConfirmDialog>
{/if}
