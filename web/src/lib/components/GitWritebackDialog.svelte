<script lang="ts">
	import { ExternalLink } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { ApiFailure, api, call, errorMessage, type StackDetail } from '#lib/api/client.ts';
	import { pollIntervalLabel, shortSha, type StackGit } from '#lib/git.ts';
	import {
		PROVIDERS,
		pathDiff,
		suggestCommit,
		type GitProvider,
		type GitWritebackInfo,
		type GitWritebackResult
	} from '#lib/git-writeback.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		stack,
		compose,
		env,
		dirty,
		onsave,
		ondone,
		git
	}: {
		open?: boolean;
		stack: StackDetail;
		/** Editor contents: they are saved before the commit. */
		compose: string;
		env: string;
		dirty: boolean;
		onsave: () => Promise<boolean>;
		/** After a successful write (to reload Git state). */
		ondone: () => void;
		/** Git source of the stack (for the remembered provider). */
		git?: StackGit | null;
	} = $props();

	const stackId = $derived(stack.id ?? '');

	let info = $state<GitWritebackInfo | undefined>();
	let loadFailure = $state('');
	let loading = $state(false);
	let provider = $state<GitProvider | undefined>();
	let mode = $state<'direct' | 'request'>('request');
	/** The user picked the mode; a new provider answer does not change it then. */
	let modeTouched = $state(false);
	const defaultMode = (i: GitWritebackInfo): 'direct' | 'request' =>
		i.branchProtected || i.canPush === false || i.apiAvailable ? 'request' : 'direct';
	let branch = $state('');
	let asDraft = $state(false);
	let deployAfterMerge = $state(false);
	let message = $state('');
	let force = $state(false);
	let sending = $state(false);
	let failure = $state('');
	let failureCode = $state('');
	let result = $state<GitWritebackResult | undefined>();

	$effect(() => {
		if (open) untrack(() => void load());
	});

	/** Provider chosen by hand for a repository (self-hosted instances on own domains). */
	const providerKey = (url: string) => `c10.stk2.provider.${url}`;
	function storedProvider(url: string | undefined): GitProvider | undefined {
		if (!url) return undefined;
		try {
			const v = localStorage.getItem(providerKey(url));
			return PROVIDERS.some((p) => p.id === v) ? (v as GitProvider) : undefined;
		} catch {
			return undefined;
		}
	}

	/** Asks again with another provider; the inputs stay. */
	async function chooseProvider(p: GitProvider) {
		provider = p;
		if (!info) return;
		try {
			if (info.providerDetected && p === info.provider)
				localStorage.removeItem(providerKey(info.repoUrl));
			else localStorage.setItem(providerKey(info.repoUrl), p);
		} catch {
			// Not remembered; works for this dialog anyway.
		}
		try {
			const i = await call(
				api.GET('/stacks/{stackId}/git/writeback', {
					params: { path: { stackId }, query: { provider: p } }
				})
			);
			info = i;
			if (!modeTouched) mode = defaultMode(i);
		} catch (err) {
			loadFailure = errorMessage(err);
		}
	}

	async function load() {
		loading = true;
		loadFailure = '';
		failure = '';
		failureCode = '';
		result = undefined;
		force = false;
		try {
			const remembered = storedProvider(info?.repoUrl ?? git?.repoUrl);
			const i = await call(
				api.GET('/stacks/{stackId}/git/writeback', {
					params: { path: { stackId }, query: remembered ? { provider: remembered } : {} }
				})
			);
			info = i;
			provider = i.provider;
			modeTouched = false;
			mode = defaultMode(i);
			const s = suggestCommit(stack.name, i.repoCompose, compose, i.suggestedBranch);
			branch = s.branch;
			message = s.message;
			asDraft = false;
			deployAfterMerge = (i.webhookConfigured || i.pollIntervalSeconds > 0) && !i.autoDeploy;
		} catch (err) {
			loadFailure = errorMessage(err);
		} finally {
			loading = false;
		}
	}

	const composeDiff = $derived(info ? pathDiff(info.repoCompose, compose) : undefined);
	const envDiff = $derived(
		info?.envPath && info.repoEnv != null && info.repoEnv !== env
			? pathDiff(info.repoEnv, env)
			: undefined
	);
	const files = $derived(
		[
			composeDiff && composeDiff.lines.length
				? { path: info?.composePath ?? '', d: composeDiff }
				: undefined,
			envDiff && envDiff.lines.length ? { path: info?.envPath ?? '', d: envDiff } : undefined
		].filter((f) => f != null)
	);
	const isGitLab = $derived(provider === 'gitlab');
	const requestWord = $derived(isGitLab ? m.stk2_merge_request() : m.stk2_pull_request());
	const deployHow = $derived(
		!info
			? ''
			: info.webhookConfigured
				? m.stk2_deploy_webhook()
				: info.pollIntervalSeconds > 0
					? m.stk2_deploy_poll({ interval: pollIntervalLabel(info.pollIntervalSeconds) })
					: m.stk2_deploy_none()
	);
	const canDeployAfterMerge = $derived(
		!!info && (info.webhookConfigured || info.pollIntervalSeconds > 0)
	);
	const openRequests = $derived(info?.requests.filter((r) => r.state === 'open') ?? []);

	const credentialNote = $derived.by(() => {
		if (!info?.credentialName) return m.stk2_cred_none();
		if (info.credentialKind === 'ssh') return m.stk2_cred_ssh();
		if (info.canPush === true) return m.stk2_cred_token_checked();
		if (info.canPush === false) return m.stk2_cred_token_no_write();
		return m.stk2_cred_token();
	});

	const submitLabel = $derived(
		mode === 'direct'
			? m.stk2_submit_direct({ branch: info?.baseBranch ?? '' })
			: info?.apiAvailable && provider
				? m.stk2_submit_request({ kind: requestWord })
				: m.stk2_submit_branch()
	);

	async function submit() {
		if (!info || sending) return;
		failure = '';
		failureCode = '';
		sending = true;
		try {
			if (dirty && !(await onsave())) {
				failure = m.stk2_save_failed();
				return;
			}
			const res = await call(
				api.POST('/stacks/{stackId}/git/writeback', {
					params: { path: { stackId } },
					body: {
						mode,
						draftVersion: stack.draft.version,
						baseCommit: info.baseCommit,
						message,
						provider,
						branch: mode === 'request' ? branch.trim() : undefined,
						draft: mode === 'request' && asDraft,
						deployAfterMerge: mode === 'request' && canDeployAfterMerge && deployAfterMerge,
						force
					}
				})
			);
			result = res;
			if (res.mode === 'direct') {
				toasts.success(m.stk2_done_direct({ branch: res.branch, commit: shortSha(res.commit) }));
				open = false;
			}
			ondone();
		} catch (err) {
			failure = errorMessage(err);
			failureCode = err instanceof ApiFailure ? (err.code ?? '') : '';
		} finally {
			sending = false;
		}
	}
</script>

<Modal bind:open size="wide" title={m.stk2_wb_title()} description={m.stk2_wb_description()}>
	{#if loading && !info}
		<Spinner label={m.common_loading()} />
	{:else if loadFailure}
		<Notice kind="error" title={m.stk2_wb_load_failed()}>{loadFailure}</Notice>
	{:else if info && result?.mode === 'request'}
		{@const r = result.request}
		<div class="flex flex-col gap-3 text-sm" role="status">
			<p>{m.stk2_done_branch({ branch: result.branch, commit: shortSha(result.commit) })}</p>
			{#if result.requestError}
				<Notice kind="warning" title={m.stk2_request_not_opened({ kind: requestWord })}>
					{result.requestError}
				</Notice>
			{/if}
			{#if r?.url}
				<a
					href={r.url}
					target="_blank"
					rel="noopener noreferrer"
					class="inline-flex items-center gap-1.5 self-start font-semibold text-brand-blue hover:underline"
				>
					{r.number
						? m.stk2_open_request_n({ kind: requestWord, n: r.number })
						: m.stk2_open_request_manual({ kind: requestWord })}
					<ExternalLink class="size-3.5" aria-hidden="true" />
				</a>
			{/if}
			<p class="text-ink-muted">
				{r?.deployAfterMerge ? m.stk2_done_deploy_after_merge() : m.stk2_done_local_draft()}
			</p>
		</div>
	{:else if info}
		<div class="flex flex-col gap-[18px]">
			<div
				class="grid grid-cols-[120px_minmax(0,1fr)] items-center gap-x-4 gap-y-2.5 rounded-[10px] border border-line-soft bg-[#f8fafc] p-3.5 text-[13px]"
			>
				<span class="text-ink-muted">{m.stk2_provider()}</span>
				<span class="flex flex-wrap items-center gap-2.5">
					<span
						role="radiogroup"
						aria-label={m.stk2_provider()}
						class="inline-flex gap-0.5 rounded-lg bg-[#e9edf3] p-[3px]"
					>
						{#each PROVIDERS as p (p.id)}
							<button
								type="button"
								role="radio"
								aria-checked={provider === p.id}
								class="h-[26px] rounded-md px-2.5 text-xs {provider === p.id
									? 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,0.12)]'
									: 'font-medium text-ink-muted hover:text-ink'}"
								onclick={() => void chooseProvider(p.id)}
							>
								{p.label}
							</button>
						{/each}
					</span>
					<span class="text-xs text-ink-muted">
						{info.providerDetected && provider === info.provider
							? m.stk2_provider_detected()
							: provider
								? m.stk2_provider_chosen()
								: m.stk2_provider_unknown()}
					</span>
				</span>
				<span class="text-ink-muted">{m.stk2_repository()}</span>
				<span class="font-mono break-all">{info.repository}</span>
				<span class="text-ink-muted">{m.stk2_file()}</span>
				<span class="font-mono break-all">
					{info.composePath}{#if info.envPath}, {info.envPath}{/if}
				</span>
				<span class="text-ink-muted">{m.stk2_base()}</span>
				<span>
					<span class="font-mono">{info.baseBranch}</span> @
					<span class="font-mono">{shortSha(info.baseCommit).slice(0, 7)}</span> ·
					{#if info.upToDate}
						{m.stk2_base_current()}
					{:else if info.remoteChanged}
						<span class="text-warning-ink">{m.stk2_base_file_changed()}</span>
					{:else}
						<span class="text-warning-ink">{m.stk2_base_newer()}</span>
					{/if}
				</span>
				<span class="text-ink-muted">{m.stk2_credentials()}</span>
				<span>
					{info.credentialName ?? ''}
					<span class="text-ink-muted">({credentialNote})</span>
					{#if info.accessError}
						<span class="block text-xs text-warning-ink">{info.accessError}</span>
					{/if}
				</span>
			</div>

			{#if openRequests.length}
				<Notice kind="info" title={m.stk2_open_requests({ count: openRequests.length })}>
					<ul class="flex flex-col gap-1">
						{#each openRequests as r (r.id)}
							<li>
								<span class="font-mono">{r.branch}</span>
								{#if r.url}
									·
									<a
										href={r.url}
										target="_blank"
										rel="noopener noreferrer"
										class="font-semibold text-brand-blue hover:underline"
									>
										{r.number ? `#${r.number}` : m.stk2_open_link()}
									</a>
								{/if}
							</li>
						{/each}
					</ul>
				</Notice>
			{/if}

			<fieldset class="m-0 flex min-w-0 flex-col gap-2.5 border-0 p-0">
				<legend class="mb-2 p-0 text-xs font-semibold text-ink-muted">{m.stk2_how()}</legend>
				<div class="grid gap-2.5 sm:grid-cols-2">
					<label
						class="flex cursor-pointer items-start gap-2.5 rounded-[10px] p-3 {mode === 'direct'
							? 'border-2 border-brand-blue bg-[#f4f7fc]'
							: 'border border-line'}"
					>
						<input
							type="radio"
							name="stk2-mode"
							value="direct"
							bind:group={mode}
							onchange={() => (modeTouched = true)}
							class="mt-0.5 accent-brand-blue"
						/>
						<span class="flex flex-col gap-0.5">
							<b class="text-[13px]">{m.stk2_mode_direct({ branch: info.baseBranch })}</b>
							{#if info.branchProtected}
								<span class="text-xs text-[#92400e]">
									{m.stk2_mode_direct_protected({ branch: info.baseBranch })}
								</span>
							{:else if info.canPush === false}
								<span class="text-xs text-[#92400e]">{m.stk2_mode_direct_no_write()}</span>
							{:else}
								<span class="text-xs text-ink-muted">{m.stk2_mode_direct_hint()}</span>
							{/if}
						</span>
					</label>
					<label
						class="flex cursor-pointer items-start gap-2.5 rounded-[10px] p-3 {mode === 'request'
							? 'border-2 border-brand-blue bg-[#f4f7fc]'
							: 'border border-line'}"
					>
						<input
							type="radio"
							name="stk2-mode"
							value="request"
							bind:group={mode}
							onchange={() => (modeTouched = true)}
							class="mt-0.5 accent-brand-blue"
						/>
						<span class="flex flex-col gap-0.5">
							<b class="text-[13px]">{m.stk2_mode_request({ kind: requestWord })}</b>
							<span class="text-xs text-ink-muted">
								{!info.apiAvailable
									? m.stk2_mode_request_manual()
									: isGitLab
										? m.stk2_mode_request_github()
										: m.stk2_mode_request_gitlab()}
							</span>
						</span>
					</label>
				</div>
				{#if mode === 'request'}
					<div class="grid gap-3 sm:grid-cols-2">
						<label class="flex min-w-0 flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.stk2_new_branch()}</span>
							<input class="input h-[38px] font-mono text-[13px]" bind:value={branch} />
						</label>
						<label class="flex min-w-0 flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.stk2_target_branch()}</span>
							<select class="input h-[38px] font-mono text-[13px]" disabled={false}>
								<option>{info.baseBranch}</option>
							</select>
						</label>
					</div>
					<div class="flex flex-wrap gap-[18px] text-[13px]">
						<label class="flex items-center gap-2">
							<input
								type="checkbox"
								class="accent-brand-blue"
								bind:checked={asDraft}
								disabled={!info.apiAvailable}
							/>
							{m.stk2_as_draft()}
						</label>
						<label class="flex items-center gap-2">
							<input
								type="checkbox"
								class="accent-brand-blue"
								bind:checked={deployAfterMerge}
								disabled={!canDeployAfterMerge}
							/>
							{m.stk2_deploy_after_merge({ how: deployHow })}
						</label>
					</div>
				{/if}
			</fieldset>

			<label class="flex flex-col gap-1.5">
				<span class="text-xs font-semibold text-ink-muted">{m.stk2_commit_message()}</span>
				<textarea
					rows="5"
					class="input h-auto min-h-[126px] resize-y px-3 py-2.5 font-mono text-[13px] leading-relaxed"
					bind:value={message}></textarea>
				<span class="text-xs text-ink-muted">
					{m.stk2_author_line({ author: info.author, committer: info.committer })}
				</span>
			</label>

			{#if info.remoteChanged}
				<label class="flex items-start gap-2 text-[13px]">
					<input type="checkbox" class="mt-0.5 accent-brand-blue" bind:checked={force} />
					<span>{m.stk2_force()}</span>
				</label>
			{/if}

			{#if dirty}
				<Notice kind="info">{m.stk2_saves_first()}</Notice>
			{/if}

			{#if files.length === 0}
				<Notice kind="info">{m.stk2_no_diff()}</Notice>
			{/if}
			{#each files as f, i (f.path)}
				<div class="overflow-hidden rounded-[10px] border border-line">
					<div
						class="flex items-center justify-between gap-2 border-b border-line bg-[#f8fafc] px-3.5 py-2.5 text-[13px]"
					>
						<span class="font-mono break-all">{f.path}</span>
						<span class="shrink-0">
							<b class="text-success-ink">+{f.d.added}</b>
							<b class="text-danger-ink">−{f.d.removed}</b>
							{#if i === 0}· {files.length === 1
									? m.stk2_files_one()
									: m.stk2_files({ count: files.length })}{/if}
						</span>
					</div>
					<div class="max-h-72 overflow-auto py-1.5 font-mono text-xs leading-[1.8]">
						{#each f.d.lines as l, j (j)}
							<div
								class="px-3.5 whitespace-pre {l.kind === 'add'
									? 'bg-chip-ok text-success-ink'
									: l.kind === 'del'
										? 'bg-chip-error text-danger-ink'
										: 'text-ink-faint'}"
							>
								{l.kind === 'add' ? '+ ' : l.kind === 'del' ? '- ' : ''}{l.text}
							</div>
						{/each}
					</div>
				</div>
			{/each}

			{#if failure}
				<Notice kind="error" title={m.stk2_wb_failed()}>
					<p>{failure}</p>
					{#if failureCode === 'head_moved' || failureCode === 'draft_conflict'}
						<button
							type="button"
							class="mt-2 text-sm font-semibold text-brand-blue underline"
							onclick={load}
						>
							{m.stk2_reload()}
						</button>
					{/if}
				</Notice>
			{/if}
		</div>
	{/if}

	{#snippet footer()}
		{#if info && !result}
			<span class="flex-1 self-center text-xs text-ink-muted">
				{mode === 'request' ? m.stk2_footer_request({ kind: requestWord }) : m.stk2_footer_direct()}
			</span>
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
				{m.common_cancel()}
			</button>
			<button
				type="button"
				class="btn btn-primary"
				disabled={sending ||
					!message.trim() ||
					(mode === 'request' && !branch.trim()) ||
					(files.length === 0 && !dirty)}
				onclick={submit}
			>
				{#if sending}<Spinner />{/if}
				{submitLabel}
			</button>
		{:else}
			<button type="button" class="btn btn-secondary" onclick={() => (open = false)}>
				{m.common_close()}
			</button>
		{/if}
	{/snippet}
</Modal>
