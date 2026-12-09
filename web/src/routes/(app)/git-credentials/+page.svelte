<script lang="ts">
	import { KeyRound, Pencil, Plus, Trash2, TriangleAlert } from '@lucide/svelte';
	import CopyButton from '#lib/components/CopyButton.svelte';
	import GitCredentialDialog from '#lib/components/GitCredentialDialog.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { ApiFailure, api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import type { GitCredential } from '#lib/git.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.git_creds_title() }]);

	const canManage = $derived(session.can('git:manage'));

	let items = $state<GitCredential[] | undefined>();
	let failure = $state('');

	async function load() {
		try {
			items = await call(api.GET('/git-credentials'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	// Create / edit
	let dialogOpen = $state(false);
	let editTarget = $state<GitCredential | undefined>();

	function openCreate() {
		editTarget = undefined;
		dialogOpen = true;
	}

	function openEdit(c: GitCredential) {
		editTarget = c;
		dialogOpen = true;
	}

	function saved(c: GitCredential) {
		toasts.success(
			editTarget ? m.git_cred_saved({ name: c.name }) : m.git_cred_created({ name: c.name })
		);
		void load();
	}

	// Public key
	let keyTarget = $state<GitCredential | undefined>();
	let keyOpen = $state(false);

	// Delete; a credential in use needs a second, explicit confirmation.
	interface StackRef {
		id: string;
		name: string;
		environment: string;
	}
	let deleteTarget = $state<GitCredential | undefined>();
	let deleteOpen = $state(false);
	let deleteBusy = $state(false);
	let deleteFailure = $state('');
	let inUse = $state('');
	let users = $state<StackRef[] | undefined>();

	function openDelete(c: GitCredential) {
		deleteTarget = c;
		deleteFailure = '';
		inUse = '';
		users = undefined;
		deleteOpen = true;
		if (c.usedBy > 0) void findUsers(c);
	}

	/** Looks up which stacks use the credential (the API only reports the number). */
	async function findUsers(c: GitCredential) {
		try {
			const envs = await call(api.GET('/environments'));
			const found: StackRef[] = [];
			await Promise.all(
				envs.map(async (env) => {
					const stacks = await call(
						api.GET('/environments/{envId}/stacks', { params: { path: { envId: env.id } } })
					).catch(() => []);
					await Promise.all(
						stacks
							.filter((s) => s.managed && s.id)
							.map(async (s) => {
								const g = await call(
									api.GET('/stacks/{stackId}/git', { params: { path: { stackId: s.id! } } })
								).catch(() => undefined);
								if (g?.credentialId === c.id)
									found.push({ id: s.id!, name: s.name, environment: env.name });
							})
					);
				})
			);
			if (deleteTarget?.id === c.id) users = found.sort((a, b) => a.name.localeCompare(b.name));
		} catch {
			if (deleteTarget?.id === c.id) users = [];
		}
	}

	async function confirmDelete(force: boolean) {
		const c = deleteTarget;
		if (!c) return;
		deleteBusy = true;
		deleteFailure = '';
		try {
			await call(
				api.DELETE('/git-credentials/{gitCredentialId}', {
					params: { path: { gitCredentialId: c.id }, query: force ? { force: true } : undefined }
				})
			);
			deleteOpen = false;
			toasts.success(m.git_cred_deleted({ name: c.name }));
			await load();
		} catch (err) {
			if (err instanceof ApiFailure && err.code === 'in_use') {
				inUse = err.message;
				if (!users) void findUsers(c);
			} else {
				deleteFailure = errorMessage(err);
			}
		} finally {
			deleteBusy = false;
		}
	}

	const needsForce = $derived(!!inUse || (deleteTarget?.usedBy ?? 0) > 0);
</script>

<svelte:head><title>{m.git_creds_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.git_creds_title()} subtitle={m.git_creds_subtitle()}>
		{#snippet actions()}
			{#if canManage}
				<button type="button" class="btn btn-primary" onclick={openCreate}>
					<Plus class="size-4" aria-hidden="true" />{m.git_cred_add()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	{#if !canManage}
		<Notice kind="info">{m.git_creds_read_only()}</Notice>
	{/if}

	{#if failure}
		<Notice kind="error" title={m.git_creds_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card overflow-x-auto">
		{#if !items}
			{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
		{:else}
			<table class="data-table min-w-[1080px]">
				<caption class="sr-only">{m.git_creds_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.col_name()}</th>
						<th scope="col">{m.git_cred_kind()}</th>
						<th scope="col">{m.git_cred_username()}</th>
						<th scope="col">{m.git_cred_fingerprint()}</th>
						<th scope="col">{m.git_creds_col_used_by()}</th>
						<th scope="col">{m.git_creds_col_updated()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each items as c (c.id)}
						<tr>
							<td>
								<span class="inline-flex items-center gap-2 font-semibold whitespace-nowrap">
									<KeyRound class="size-3.5 text-ink-faint" aria-hidden="true" />{c.name}
								</span>
							</td>
							<td>
								<span class="flex items-center gap-1.5 whitespace-nowrap">
									<StatusChip
										small
										tone={c.kind === 'ssh' ? 'info' : 'neutral'}
										label={c.kind === 'ssh' ? 'SSH' : 'HTTPS'}
									/>
									{#if c.kind === 'ssh' && !c.knownHosts}
										<span
											class="inline-flex items-center gap-1 text-xs text-warning-ink"
											title={m.git_cred_known_hosts_missing()}
										>
											<TriangleAlert class="size-3.5" aria-hidden="true" />
											{m.git_cred_host_unverified()}
										</span>
									{/if}
								</span>
							</td>
							<td class="font-mono text-[13px]">{c.username || 'git'}</td>
							<td class="max-w-56 truncate font-mono text-[12px]" title={c.fingerprint ?? ''}>
								{c.fingerprint ?? '–'}
							</td>
							<td>
								{c.usedBy > 0 ? m.git_creds_used_by({ count: c.usedBy }) : m.git_creds_unused()}
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								<time datetime={c.updatedAt} title={formatDateTime(c.updatedAt)}>
									{formatRelative(c.updatedAt)}
								</time>
							</td>
							<td class="text-right whitespace-nowrap">
								<div class="inline-flex justify-end gap-1.5">
									{#if c.publicKey}
										<button
											type="button"
											class="btn btn-ghost btn-sm"
											onclick={() => {
												keyTarget = c;
												keyOpen = true;
											}}
										>
											<KeyRound class="size-3.5" aria-hidden="true" />{m.git_cred_public_key()}
											<span class="sr-only">: {c.name}</span>
										</button>
									{/if}
									{#if canManage}
										<button type="button" class="btn btn-ghost btn-sm" onclick={() => openEdit(c)}>
											<Pencil class="size-3.5" aria-hidden="true" />{m.git_cred_edit()}
											<span class="sr-only">: {c.name}</span>
										</button>
										<button
											type="button"
											class="btn btn-ghost btn-sm text-danger-ink"
											onclick={() => openDelete(c)}
										>
											<Trash2 class="size-3.5" aria-hidden="true" />{m.common_delete()}
											<span class="sr-only">: {c.name}</span>
										</button>
									{/if}
								</div>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="7" class="py-10 text-center text-ink-muted">{m.git_creds_empty()}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</div>
</div>

<GitCredentialDialog bind:open={dialogOpen} credential={editTarget} onsaved={saved} />

<Modal
	bind:open={keyOpen}
	size="lg"
	title={m.git_cred_public_key_title({ name: keyTarget?.name ?? '' })}
>
	{#if keyTarget}
		<div class="flex flex-col gap-3">
			<p class="text-sm text-ink-muted">{m.git_cred_deploy_key_hint()}</p>
			<pre
				class="max-h-40 overflow-auto rounded-lg border border-line bg-line-soft px-3 py-2 font-mono text-[12.5px] break-all whitespace-pre-wrap">{keyTarget.publicKey}</pre>
			<div>
				<CopyButton text={keyTarget.publicKey ?? ''} label={m.git_cred_copy_public_key()} />
			</div>
			{#if keyTarget.fingerprint}
				<p class="text-xs text-ink-muted">
					{m.git_cred_fingerprint()}: <code class="font-mono">{keyTarget.fingerprint}</code>
				</p>
			{/if}
		</div>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (keyOpen = false)}>
			{m.common_close()}
		</button>
	{/snippet}
</Modal>

<Modal
	bind:open={deleteOpen}
	size="sm"
	title={m.git_cred_delete_title({ name: deleteTarget?.name ?? '' })}
>
	<div class="flex flex-col gap-3">
		<p class="text-sm text-ink-muted">{m.git_cred_delete_description()}</p>
		{#if deleteFailure}<Notice kind="error">{deleteFailure}</Notice>{/if}
		{#if needsForce}
			<Notice kind="warning" title={m.git_cred_in_use_title()}>
				<p>{inUse || m.git_creds_used_by({ count: deleteTarget?.usedBy ?? 0 })}</p>
				<p class="mt-1">{m.git_cred_in_use_hint()}</p>
				{#if users === undefined}
					<div class="mt-2"><Spinner label={m.git_cred_in_use_searching()} /></div>
				{:else if users.length}
					<ul class="mt-2 flex list-disc flex-col gap-0.5 pl-5">
						{#each users as u (u.id)}
							<li>
								<a
									href="/stacks/{encodeURIComponent(u.id)}?tab=git"
									class="font-semibold text-brand-blue underline"
								>
									{u.name}
								</a>
								<span class="text-ink-muted">({u.environment})</span>
							</li>
						{/each}
					</ul>
				{/if}
			</Notice>
		{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (deleteOpen = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="button"
			class="btn btn-danger"
			disabled={deleteBusy}
			onclick={() => confirmDelete(needsForce)}
		>
			{needsForce ? m.git_cred_delete_force() : m.common_delete()}
		</button>
	{/snippet}
</Modal>
