<script lang="ts">
	import { Plus } from '@lucide/svelte';
	import AddHostDialog from '#lib/components/AddHostDialog.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import HostCard from '#lib/components/HostCard.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import RenameHostDialog from '#lib/components/RenameHostDialog.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { useHostStats } from '#lib/hoststats.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_hosts() }]);

	let environments = $state<Environment[] | undefined>();
	let failure = $state('');

	let addOpen = $state(false);
	let enrollTarget = $state<Environment | undefined>();
	let renameOpen = $state(false);
	let renameTarget = $state<Environment | undefined>();
	let deleteOpen = $state(false);
	let deleteTarget = $state<Environment | undefined>();
	let deleting = $state(false);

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
		} catch (err) {
			failure = errorMessage(err);
		}
	}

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
		return m.hosts_subtitle({
			total: list.length,
			online: list.filter((e) => e.status === 'online').length,
			pending: list.filter((e) => e.status === 'pending').length
		});
	});

	function openAdd() {
		enrollTarget = undefined;
		addOpen = true;
	}

	function openEnroll(env: Environment) {
		enrollTarget = env;
		addOpen = true;
	}

	function openRename(env: Environment) {
		renameTarget = env;
		renameOpen = true;
	}

	function openDelete(env: Environment) {
		deleteTarget = env;
		deleteOpen = true;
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

<div class="flex flex-col gap-6">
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
		<div class="grid gap-4 xl:grid-cols-2">
			{#each environments as env (env.id)}
				<HostCard
					{env}
					{canManage}
					stats={hostStats.state.stats[env.id]}
					statsFailed={hostStats.state.failed[env.id]}
					onenroll={() => openEnroll(env)}
					onrename={() => openRename(env)}
					ondelete={() => openDelete(env)}
				/>
			{/each}
		</div>
		<p class="text-[13px] text-ink-muted">{m.hosts_auto_refresh()}</p>
	{/if}
</div>

{#if canManage}
	<AddHostDialog bind:open={addOpen} env={enrollTarget} onchange={() => refresh()} />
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
