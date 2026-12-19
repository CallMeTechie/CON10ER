<script lang="ts">
	import {
		Download,
		EllipsisVertical,
		GitBranch,
		GitCommitHorizontal,
		Pencil,
		Rocket,
		Unlink
	} from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import DiffView from './DiffView.svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import StackGitForm from './StackGitForm.svelte';
	import StackGitWebhook from './StackGitWebhook.svelte';
	import {
		ApiFailure,
		api,
		call,
		errorMessage,
		type StackDetail,
		type StackOperation
	} from '#lib/api/client.ts';
	import {
		commitTitle,
		pollIntervalLabel,
		shortSha,
		type GitSyncResult,
		type StackGit
	} from '#lib/git.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let {
		stack,
		git,
		failure,
		canManage,
		canManageGlobal,
		canDeploy,
		busy,
		dirty,
		onchanged,
		onstarted
	}: {
		stack: StackDetail;
		/** Git source; null when not connected, undefined while loading. */
		git: StackGit | null | undefined;
		/** Loading the Git source failed. */
		failure: string;
		/** `git:manage` for the stack's environment. */
		canManage: boolean;
		/** Global `git:manage` (attach credentials). */
		canManageGlobal: boolean;
		canDeploy: boolean;
		/** An operation is running for this stack. */
		busy: boolean;
		/** The editor has unsaved changes. */
		dirty: boolean;
		/** The Git source or the draft changed: reload the stack. */
		onchanged: () => Promise<void> | void;
		onstarted: (op: StackOperation) => void;
	} = $props();

	const stackId = $derived(stack.id ?? '');

	// Connect
	let connectBusy = $state(false);

	async function connected() {
		toasts.success(m.git_connected_toast({ name: stack.name }));
		await onchanged();
	}

	// Fetch preview (dry run), then take it over into the draft
	let preview = $state<GitSyncResult | undefined>();
	let fetching = $state(false);
	let fetchFailure = $state('');
	let syncing = $state(false);
	/** The server refused the sync because the draft was edited locally. */
	let localConflict = $state(false);

	async function fetchPreview() {
		fetching = true;
		fetchFailure = '';
		localConflict = false;
		preview = undefined;
		try {
			preview = await call(
				api.POST('/stacks/{stackId}/git/sync', {
					params: { path: { stackId } },
					body: { dryRun: true }
				})
			);
		} catch (err) {
			fetchFailure = errorMessage(err);
		} finally {
			fetching = false;
			void onchanged();
		}
	}

	async function refreshPreview() {
		try {
			preview = await call(
				api.POST('/stacks/{stackId}/git/sync', {
					params: { path: { stackId } },
					body: { dryRun: true }
				})
			);
		} catch {
			// Keep the earlier preview; the conflict notice stays.
		}
	}

	async function sync(force = false) {
		syncing = true;
		fetchFailure = '';
		try {
			const res = await call(
				api.POST('/stacks/{stackId}/git/sync', {
					params: { path: { stackId } },
					body: { force }
				})
			);
			preview = undefined;
			localConflict = false;
			if (res.updated) {
				toasts.success(
					m.git_synced_toast({ commit: shortSha(res.commit), version: res.draftVersion })
				);
			} else {
				toasts.success(m.git_synced_unchanged_toast({ commit: shortSha(res.commit) }));
			}
		} catch (err) {
			if (err instanceof ApiFailure && err.code === 'local_changes') {
				localConflict = true;
				// Show what would be discarded: compare against the draft as it is now.
				void refreshPreview();
			} else {
				fetchFailure = errorMessage(err);
			}
		} finally {
			syncing = false;
			await onchanged();
		}
	}

	// Fetch and deploy
	let applyOpen = $state(false);
	let applyPull = $state(false);
	let applyBusy = $state(false);
	let applyFailure = $state('');
	let applyConflict = $state(false);

	function openApply() {
		applyPull = false;
		applyFailure = '';
		applyConflict = false;
		applyOpen = true;
	}

	async function apply(force = false) {
		applyBusy = true;
		applyFailure = '';
		try {
			const res = await call(
				api.POST('/stacks/{stackId}/git/apply', {
					params: { path: { stackId } },
					body: { force, pull: applyPull }
				})
			);
			applyOpen = false;
			preview = undefined;
			localConflict = false;
			onstarted(res.operation);
			toasts.success(m.git_apply_started({ commit: shortSha(res.sync.commit) }));
		} catch (err) {
			if (err instanceof ApiFailure && err.code === 'local_changes') applyConflict = true;
			else applyFailure = errorMessage(err);
		} finally {
			applyBusy = false;
			void onchanged();
		}
	}

	// Edit / disconnect
	let editOpen = $state(false);
	let editBusy = $state(false);
	let disconnectOpen = $state(false);
	let disconnectBusy = $state(false);

	async function saved() {
		editOpen = false;
		toasts.success(m.git_settings_saved());
		await onchanged();
	}

	async function disconnect() {
		disconnectBusy = true;
		try {
			await call(api.DELETE('/stacks/{stackId}/git', { params: { path: { stackId } } }));
			disconnectOpen = false;
			preview = undefined;
			toasts.success(m.git_disconnected_toast({ name: stack.name }));
			await onchanged();
		} catch (err) {
			toasts.error(m.git_disconnect_failed(), errorMessage(err));
		} finally {
			disconnectBusy = false;
		}
	}

	const menuItems = $derived.by(() => {
		const list: MenuEntry[] = [];
		if (!canManage) return list;
		list.push({ label: m.git_edit_settings(), icon: Pencil, onselect: () => (editOpen = true) });
		list.push('separator');
		list.push({
			label: m.git_disconnect_ellipsis(),
			icon: Unlink,
			danger: true,
			onselect: () => (disconnectOpen = true)
		});
		return list;
	});

	const envDiff = $derived(
		!!preview && preview.env != null && (preview.previousEnv ?? '') !== preview.env
	);
	const commitLabel = $derived(
		preview ? m.git_commit_label({ commit: shortSha(preview.commit) }) : ''
	);
	// The server records the local-changes refusal as last error; the warning below says it already.
	const lastError = $derived(
		git?.lastError &&
			!(git.pendingCommit && git.localChanges && git.lastError.startsWith('Lokale Änderungen'))
			? git.lastError
			: ''
	);
	const notDeployed = $derived(
		!!git?.syncedCommit &&
			git.syncedCommit !== git.deployedCommit &&
			!!stack.draft.differsFromActive
	);
	const behind = $derived(!!git?.lastCommit && git.lastCommit !== git.syncedCommit);
</script>

{#snippet commit(sha: string | undefined, message?: string)}
	{#if sha}
		<span class="flex min-w-0 flex-col">
			<code class="font-mono text-[13px] font-semibold" title={sha}>{shortSha(sha)}</code>
			{#if message}
				<span class="truncate text-xs text-ink-muted" title={message}>{commitTitle(message)}</span>
			{/if}
		</span>
	{:else}
		<span class="text-ink-faint">–</span>
	{/if}
{/snippet}

<div class="flex flex-col gap-5">
	{#if failure}
		<Notice kind="error" title={m.git_load_failed()}>{failure}</Notice>
	{/if}

	{#if git === undefined}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else if git === null}
		<section class="card flex flex-col gap-4 p-5" aria-labelledby="git-connect-heading">
			<div>
				<h2 id="git-connect-heading" class="flex items-center gap-2 font-semibold">
					<GitBranch class="size-4 text-ink-muted" aria-hidden="true" />{m.git_connect_title()}
				</h2>
				<p class="mt-1 max-w-3xl text-sm text-ink-muted">{m.git_connect_intro()}</p>
			</div>
			{#if !canManage}
				<Notice kind="info">{m.git_not_connected_read_only()}</Notice>
			{:else}
				<div class="max-w-3xl">
					<StackGitForm
						{stackId}
						formId="git-connect-form"
						{canManageGlobal}
						bind:busy={connectBusy}
						onsaved={connected}
					/>
				</div>
				<div class="flex flex-wrap items-center gap-3">
					<button
						type="submit"
						form="git-connect-form"
						class="btn btn-primary"
						disabled={connectBusy}
					>
						<GitBranch class="size-4" aria-hidden="true" />{m.git_connect_button()}
					</button>
					<span class="text-sm text-ink-muted">{m.git_connect_draft_hint()}</span>
				</div>
			{/if}
		</section>
	{:else}
		<section class="card flex flex-col gap-4 p-5" aria-labelledby="git-source-heading">
			<div class="flex flex-wrap items-start justify-between gap-3">
				<div class="min-w-0">
					<h2 id="git-source-heading" class="flex items-center gap-2 font-semibold">
						<GitBranch class="size-4 text-ink-muted" aria-hidden="true" />{m.git_source_title()}
					</h2>
					<p class="mt-1 font-mono text-[13px] break-all">{git.repoUrl}</p>
				</div>
				<div class="flex flex-wrap items-center gap-2">
					{#if canManage}
						<button
							type="button"
							class="btn btn-secondary"
							disabled={fetching || syncing}
							onclick={fetchPreview}
						>
							<Download class="size-4" aria-hidden="true" />{m.git_fetch_now()}
						</button>
						{#if canDeploy}
							<button
								type="button"
								class="btn btn-primary"
								disabled={busy || applyBusy}
								onclick={openApply}
							>
								<Rocket class="size-4" aria-hidden="true" />{m.git_apply()}
							</button>
						{/if}
						<Menu label={m.git_more_actions()} items={menuItems}>
							{#snippet trigger()}
								<EllipsisVertical class="size-[18px]" aria-hidden="true" />
							{/snippet}
						</Menu>
					{/if}
				</div>
			</div>

			<dl class="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-2 @main-xl:grid-cols-4">
				<div>
					<dt class="text-xs text-ink-muted">{m.git_ref()}</dt>
					<dd class="font-mono text-[13px]">{git.ref || m.git_ref_default()}</dd>
				</div>
				<div>
					<dt class="text-xs text-ink-muted">{m.git_compose_path()}</dt>
					<dd class="font-mono text-[13px] break-all">{git.composePath}</dd>
				</div>
				<div>
					<dt class="text-xs text-ink-muted">{m.git_env_path()}</dt>
					<dd class="text-[13px] break-all">
						{#if git.envPath}<span class="font-mono">
								{git.envPath}
							</span>{:else}{m.git_env_local()}{/if}
					</dd>
				</div>
				<div>
					<dt class="text-xs text-ink-muted">{m.git_credential()}</dt>
					<dd>
						{git.credentialName ?? (git.credentialId ? git.credentialId : m.git_credential_none())}
					</dd>
				</div>
				<div>
					<dt class="text-xs text-ink-muted">{m.git_auto_deploy()}</dt>
					<dd>{git.autoDeploy ? m.git_auto_deploy_on() : m.git_auto_deploy_off()}</dd>
				</div>
				<div>
					<dt class="text-xs text-ink-muted">{m.git_poll()}</dt>
					<dd>{pollIntervalLabel(git.pollIntervalSeconds)}</dd>
				</div>
				<div>
					<dt class="text-xs text-ink-muted">{m.git_last_checked()}</dt>
					<dd>
						{#if git.lastCheckedAt}
							<time datetime={git.lastCheckedAt} title={formatDateTime(git.lastCheckedAt)}>
								{formatRelative(git.lastCheckedAt)}
							</time>
						{:else}
							{m.git_never_checked()}
						{/if}
					</dd>
				</div>
				<div>
					<dt class="text-xs text-ink-muted">{m.git_updated()}</dt>
					<dd>
						<time datetime={git.updatedAt} title={formatDateTime(git.updatedAt)}>
							{formatRelative(git.updatedAt)}
						</time>
						{#if git.updatedBy}<span class="text-ink-muted"> · {git.updatedBy}</span>{/if}
					</dd>
				</div>
			</dl>

			<div class="grid gap-3 border-t border-line pt-4 text-sm sm:grid-cols-2 @main-xl:grid-cols-4">
				<div class="flex flex-col gap-1">
					<span class="text-xs text-ink-muted">{m.git_last_commit()}</span>
					{@render commit(git.lastCommit, git.lastCommitMessage)}
				</div>
				<div class="flex flex-col gap-1">
					<span class="text-xs text-ink-muted">{m.git_synced_commit()}</span>
					{@render commit(git.syncedCommit)}
				</div>
				<div class="flex flex-col gap-1">
					<span class="text-xs text-ink-muted">{m.git_deployed_commit()}</span>
					{@render commit(git.deployedCommit)}
				</div>
				<div class="flex flex-col gap-1">
					<span class="text-xs text-ink-muted">{m.git_pending_commit()}</span>
					{#if git.pendingCommit}
						<span class="flex items-center gap-1.5 font-semibold text-warning-ink">
							<GitCommitHorizontal class="size-4" aria-hidden="true" />
							<code class="font-mono text-[13px]" title={git.pendingCommit}>
								{shortSha(git.pendingCommit)}
							</code>
						</span>
					{:else}
						<span class="text-ink-faint">–</span>
					{/if}
				</div>
			</div>

			{#if lastError}
				<Notice kind="error" title={m.git_last_error()}>
					<p class="break-words">{lastError}</p>
				</Notice>
			{/if}
			{#if git.localChanges}
				<Notice kind="warning" title={m.git_local_changes_title()}>
					{m.git_local_changes()}
				</Notice>
			{:else if !git.syncedCommit}
				<Notice kind="info">{m.git_not_synced_yet()}</Notice>
			{:else if behind}
				<Notice kind="info">
					{m.git_behind({ commit: shortSha(git.lastCommit) })}
				</Notice>
			{:else if notDeployed}
				<Notice kind="info">
					{m.git_not_deployed({ commit: shortSha(git.syncedCommit) })}
				</Notice>
			{/if}
		</section>

		{#if dirty && canManage}
			<Notice kind="warning">{m.git_editor_unsaved()}</Notice>
		{/if}

		{#if fetching}
			<Spinner label={m.git_fetching()} />
		{/if}
		{#if fetchFailure}
			<Notice kind="error" title={m.git_fetch_failed()}>
				<p class="break-words">{fetchFailure}</p>
			</Notice>
		{/if}

		{#if preview && !fetching}
			<section class="card flex flex-col gap-4 p-5" aria-labelledby="git-preview-heading">
				<div class="flex flex-col gap-1">
					<h2 id="git-preview-heading" class="font-semibold">{m.git_preview_title()}</h2>
					<p class="flex flex-wrap items-center gap-x-2 text-sm text-ink-muted">
						<code class="font-mono text-[13px] font-semibold text-ink" title={preview.commit}>
							{shortSha(preview.commit)}
						</code>
						{#if preview.message}<span class="text-ink">{commitTitle(preview.message)}</span>{/if}
						{#if preview.author}<span>· {preview.author}</span>{/if}
						{#if preview.committedAt}
							<time datetime={preview.committedAt} title={formatDateTime(preview.committedAt)}>
								· {formatRelative(preview.committedAt)}
							</time>
						{/if}
					</p>
				</div>

				{#if localConflict || preview.localChanges}
					<Notice kind="warning" title={m.git_local_changes_title()}>
						<p>{m.git_local_conflict()}</p>
						<div class="mt-3 flex flex-wrap gap-2">
							<button
								type="button"
								class="btn btn-danger btn-sm"
								disabled={syncing}
								onclick={() => sync(true)}
							>
								{m.git_discard_local()}
							</button>
						</div>
					</Notice>
				{/if}

				{#if !preview.changed}
					<Notice kind="info">{m.git_preview_unchanged()}</Notice>
				{:else}
					<DiffView
						before={preview.previousCompose}
						after={preview.compose}
						label={git.composePath}
						beforeLabel={m.git_diff_draft()}
						afterLabel={commitLabel}
					/>
					{#if envDiff}
						<DiffView
							before={preview.previousEnv ?? ''}
							after={preview.env ?? ''}
							label={git.envPath || '.env'}
							beforeLabel={m.git_diff_draft()}
							afterLabel={commitLabel}
						/>
					{/if}
				{/if}

				<div class="flex flex-wrap items-center gap-2">
					{#if !(localConflict || preview.localChanges)}
						<button
							type="button"
							class="btn btn-primary"
							disabled={syncing}
							onclick={() => sync(false)}
						>
							<Download class="size-4" aria-hidden="true" />{m.git_take_over()}
						</button>
					{/if}
					<button
						type="button"
						class="btn btn-ghost"
						disabled={syncing}
						onclick={() => {
							preview = undefined;
							localConflict = false;
						}}
					>
						{m.common_cancel()}
					</button>
					<span class="text-sm text-ink-muted">{m.git_take_over_hint()}</span>
				</div>
			</section>
		{/if}

		<StackGitWebhook {stackId} {git} {canManage} {onchanged} />
	{/if}
</div>

{#if git}
	<Modal bind:open={editOpen} size="lg" title={m.git_edit_title()}>
		<StackGitForm
			{stackId}
			formId="git-edit-form"
			initial={git}
			{canManageGlobal}
			bind:busy={editBusy}
			onsaved={saved}
		/>
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (editOpen = false)}>
				{m.common_cancel()}
			</button>
			<button type="submit" form="git-edit-form" class="btn btn-primary" disabled={editBusy}>
				{m.common_save()}
			</button>
		{/snippet}
	</Modal>

	<ConfirmDialog
		bind:open={disconnectOpen}
		title={m.git_disconnect_title({ name: stack.name })}
		description={m.git_disconnect_description()}
		confirmLabel={m.git_disconnect()}
		danger
		busy={disconnectBusy}
		onconfirm={disconnect}
	/>

	<Modal bind:open={applyOpen} title={m.git_apply_title({ name: stack.name })}>
		<div class="flex flex-col gap-4">
			<p class="text-sm text-ink-muted">{m.git_apply_description()}</p>
			{#if applyFailure}
				<Notice kind="error" title={m.git_apply_failed()}>
					<p class="break-words">{applyFailure}</p>
				</Notice>
			{/if}
			{#if applyConflict}
				<Notice kind="warning" title={m.git_local_changes_title()}>{m.git_local_conflict()}</Notice>
			{/if}
			{#if dirty}
				<Notice kind="warning">{m.git_editor_unsaved()}</Notice>
			{/if}
			<label class="flex items-start gap-3 text-sm">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={applyPull} />
				<span>
					<span class="font-medium">{m.deploy_pull()}</span>
					<span class="block text-ink-muted">{m.deploy_pull_hint()}</span>
				</span>
			</label>
		</div>
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (applyOpen = false)}>
				{m.common_cancel()}
			</button>
			{#if applyConflict}
				<button
					type="button"
					class="btn btn-danger"
					disabled={applyBusy || busy}
					onclick={() => apply(true)}
				>
					{m.git_apply_discard_local()}
				</button>
			{:else}
				<button
					type="button"
					class="btn btn-primary"
					disabled={applyBusy || busy}
					onclick={() => apply(false)}
				>
					<Rocket class="size-4" aria-hidden="true" />{m.git_apply()}
				</button>
			{/if}
		{/snippet}
	</Modal>
{/if}
