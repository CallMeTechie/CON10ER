<script lang="ts">
	import {
		CircleAlert,
		CircleCheck,
		Save,
		Search,
		ShieldCheck,
		TriangleAlert
	} from '@lucide/svelte';
	import { untrack } from 'svelte';
	import CodeEditor from './CodeEditor.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import Tabs, { tabIds, type TabItem } from './Tabs.svelte';
	import {
		ApiFailure,
		api,
		call,
		errorMessage,
		type StackDetail,
		type StackDraft,
		type ValidationResult
	} from '#lib/api/client.ts';
	import type { EditorIssue } from '#lib/codemirror.ts';
	import type { StackGit } from '#lib/git.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let {
		stack,
		canWrite,
		visible,
		dirty = $bindable(false),
		onsaved,
		onshowsecrets,
		git,
		onshowgit
	}: {
		stack: StackDetail;
		canWrite: boolean;
		/** The panel stays mounted while hidden, so undo history and cursor survive tab changes. */
		visible: boolean;
		dirty?: boolean;
		onsaved: (draft: StackDraft) => void;
		onshowsecrets: () => void;
		/** Git source of the stack, if connected. */
		git?: StackGit | null;
		onshowgit?: () => void;
	} = $props();

	const stackId = $derived(stack.id ?? '');

	// What the server has (last load or save) and what the editors show now.
	let base = $state(
		untrack(() => ({
			compose: stack.draft.compose,
			env: stack.draft.env,
			version: stack.draft.version
		}))
	);
	let compose = $state(untrack(() => stack.draft.compose));
	let env = $state(untrack(() => stack.draft.env));
	let file = $state<'compose' | 'env'>('compose');
	let saving = $state(false);
	let conflict = $state('');
	let saveFailure = $state('');
	let remoteChanged = $state(false);

	let validation = $state<ValidationResult | undefined>();
	let validating = $state(false);
	let validationFailure = $state('');
	/** The shown result belongs to an older text; a new check is scheduled. */
	let stale = $state(false);
	let validateSeq = 0;
	let validateTimer: ReturnType<typeof setTimeout> | undefined;

	let composeEditor: CodeEditor | undefined = $state();
	let envEditor: CodeEditor | undefined = $state();

	$effect(() => {
		dirty = compose !== base.compose || env !== base.env;
	});

	function loadDraft(d: Pick<StackDraft, 'compose' | 'env' | 'version'>) {
		base = { compose: d.compose, env: d.env, version: d.version };
		compose = d.compose;
		env = d.env;
		composeEditor?.setDoc(d.compose);
		envEditor?.setDoc(d.env);
		conflict = '';
		remoteChanged = false;
		scheduleValidate(0);
	}

	// Someone else saved (or a rollback replaced the draft): follow if nothing is unsaved here.
	$effect(() => {
		const d = stack.draft;
		untrack(() => {
			if (d.version === base.version) return;
			if (!dirty) loadDraft(d);
			else remoteChanged = true;
		});
	});

	export async function save(force = false) {
		if (!canWrite || saving || (!dirty && !force)) return;
		saving = true;
		saveFailure = '';
		const content = { compose, env };
		try {
			const draft = await call(
				api.PUT('/stacks/{stackId}/draft', {
					params: { path: { stackId } },
					body: { ...content, version: base.version }
				})
			);
			base = { compose: content.compose, env: content.env, version: draft.version };
			conflict = '';
			remoteChanged = false;
			toasts.success(m.editor_saved({ version: draft.version }));
			onsaved(draft);
		} catch (err) {
			if (err instanceof ApiFailure && err.code === 'draft_conflict') {
				conflict = err.message;
			} else {
				saveFailure = errorMessage(err);
			}
		} finally {
			saving = false;
		}
	}

	/** Discard local changes and load what the server has now. */
	async function reload() {
		try {
			const fresh = await call(api.GET('/stacks/{stackId}', { params: { path: { stackId } } }));
			loadDraft(fresh.draft);
			onsaved(fresh.draft);
		} catch (err) {
			toasts.error(m.editor_reload_failed(), errorMessage(err));
		}
	}

	/** Keep local changes and save them over the newer server version. */
	async function overwrite() {
		try {
			const fresh = await call(api.GET('/stacks/{stackId}', { params: { path: { stackId } } }));
			base = { ...base, version: fresh.draft.version };
			await save(true);
		} catch (err) {
			toasts.error(m.editor_save_failed(), errorMessage(err));
		}
	}

	function scheduleValidate(delay = 800) {
		if (!canWrite) return;
		clearTimeout(validateTimer);
		validateTimer = setTimeout(() => void validate(), delay);
	}

	async function validate() {
		if (!canWrite || !compose.trim()) return;
		clearTimeout(validateTimer);
		const seq = ++validateSeq;
		validating = true;
		const checked = { compose, env };
		try {
			const result = await call(
				api.POST('/stacks/{stackId}/validate', {
					params: { path: { stackId } },
					body: { compose, env }
				})
			);
			if (seq !== validateSeq) return;
			validation = result;
			stale = checked.compose !== compose || checked.env !== env;
			validationFailure = '';
			const issues: EditorIssue[] = result.issues
				.filter((i) => i.line != null)
				.map((i) => ({ line: i.line!, severity: i.severity, message: i.message }));
			composeEditor?.setIssues(issues);
		} catch (err) {
			if (seq === validateSeq) validationFailure = errorMessage(err);
		} finally {
			if (seq === validateSeq) validating = false;
		}
	}

	$effect(() => () => clearTimeout(validateTimer));

	// First check once the panel is shown.
	let checkedOnce = false;
	$effect(() => {
		if (visible && !checkedOnce) {
			checkedOnce = true;
			scheduleValidate(0);
		}
	});

	function onComposeChange(doc: string) {
		compose = doc;
		stale = true;
		scheduleValidate();
	}

	function onEnvChange(doc: string) {
		env = doc;
		stale = true;
		scheduleValidate();
	}

	function jumpTo(line: number) {
		file = 'compose';
		// Wait until the compose editor is visible before moving the cursor there.
		requestAnimationFrame(() => composeEditor?.gotoLine(line));
	}

	function onWindowKeydown(e: KeyboardEvent) {
		if (!visible || e.defaultPrevented) return;
		if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 's') {
			e.preventDefault();
			void save();
		}
	}

	const fileTabs: TabItem[] = $derived([
		{ id: 'compose', label: 'compose.yaml' },
		{ id: 'env', label: '.env' }
	]);

	const composeIds = tabIds('file', 'compose');
	const envIds = tabIds('file', 'env');

	const errors = $derived(validation?.issues.filter((i) => i.severity === 'error').length ?? 0);
	const warnings = $derived(validation?.issues.filter((i) => i.severity === 'warning').length ?? 0);
</script>

<svelte:window onkeydown={onWindowKeydown} />

<div class="flex flex-col gap-4">
	{#if !canWrite}
		<Notice kind="info">{m.editor_read_only()}</Notice>
	{/if}

	{#if git}
		<Notice kind="info" title={m.git_editor_banner_title()}>
			<p>{m.git_editor_banner({ repo: git.repoUrl })}</p>
			{#if onshowgit}
				<button
					type="button"
					class="mt-2 text-sm font-semibold text-brand-blue underline"
					onclick={onshowgit}
				>
					{m.git_editor_banner_link()}
				</button>
			{/if}
		</Notice>
	{/if}

	{#if conflict}
		<Notice kind="warning" title={m.editor_conflict_title()}>
			<p>{conflict}</p>
			<div class="mt-3 flex flex-wrap gap-2">
				<button type="button" class="btn btn-secondary btn-sm" onclick={reload}>
					{m.editor_reload()}
				</button>
				<button type="button" class="btn btn-secondary btn-sm" onclick={overwrite}>
					{m.editor_overwrite()}
				</button>
			</div>
		</Notice>
	{:else if remoteChanged}
		<Notice kind="warning" title={m.editor_remote_changed_title()}>
			<p>{m.editor_remote_changed()}</p>
			<div class="mt-3">
				<button type="button" class="btn btn-secondary btn-sm" onclick={reload}>
					{m.editor_reload()}
				</button>
			</div>
		</Notice>
	{/if}

	{#if saveFailure}
		<Notice kind="error" title={m.editor_save_failed()}>{saveFailure}</Notice>
	{/if}

	<div class="flex flex-wrap items-center gap-2">
		<div class="min-w-60 flex-1">
			<Tabs items={fileTabs} bind:value={file} prefix="file" label={m.editor_files()} />
		</div>
		<span class="text-[13px] text-ink-muted" role="status">
			{#if dirty}
				<span class="inline-flex items-center gap-1.5 font-semibold text-warning-ink">
					<span class="size-2 rounded-full bg-status-warning" aria-hidden="true"></span>
					{m.editor_unsaved()}
				</span>
			{:else}
				<span title={formatDateTime(stack.draft.updatedAt)}>
					{m.editor_saved_state({
						version: base.version,
						when: formatRelative(stack.draft.updatedAt),
						user: stack.draft.updatedBy ?? '–'
					})}
				</span>
			{/if}
		</span>
		<button
			type="button"
			class="btn btn-ghost btn-sm"
			onclick={() => (file === 'compose' ? composeEditor : envEditor)?.openSearch()}
		>
			<Search class="size-3.5" aria-hidden="true" />{m.editor_search()}
		</button>
		{#if canWrite}
			<button
				type="button"
				class="btn btn-secondary btn-sm"
				disabled={validating}
				onclick={validate}
			>
				<ShieldCheck class="size-3.5" aria-hidden="true" />{m.editor_validate()}
			</button>
			<button
				type="button"
				class="btn btn-primary btn-sm"
				disabled={!dirty || saving}
				onclick={() => save()}
				aria-keyshortcuts="Control+S Meta+S"
			>
				<Save class="size-3.5" aria-hidden="true" />{m.common_save()}
			</button>
		{/if}
	</div>

	<div class="grid gap-4 xl:grid-cols-[minmax(0,1fr)_22rem]">
		<div class="flex min-w-0 flex-col gap-2">
			<div
				id={composeIds.panel}
				role="tabpanel"
				aria-labelledby={composeIds.tab}
				class={file === 'compose' ? '' : 'hidden'}
			>
				<CodeEditor
					bind:this={composeEditor}
					doc={compose}
					language="yaml"
					readOnly={!canWrite}
					label={m.editor_compose_label()}
					onchange={onComposeChange}
					onsave={() => save()}
				/>
			</div>
			<div
				id={envIds.panel}
				role="tabpanel"
				aria-labelledby={envIds.tab}
				class={file === 'env' ? '' : 'hidden'}
			>
				<CodeEditor
					bind:this={envEditor}
					doc={env}
					language="text"
					readOnly={!canWrite}
					label={m.editor_env_label()}
					onchange={onEnvChange}
					onsave={() => save()}
				/>
				<p class="mt-2 text-xs text-ink-faint">{m.editor_env_hint()}</p>
			</div>
			<p class="text-xs text-ink-faint">{m.editor_keyboard_hint()}</p>
		</div>

		<section class="card flex flex-col self-start" aria-labelledby="validation-heading">
			<div class="flex items-center justify-between gap-2 border-b border-line px-4 py-3">
				<h2 id="validation-heading" class="font-semibold">{m.editor_validation()}</h2>
				{#if validating}<Spinner />{/if}
			</div>
			<div class="flex flex-col gap-3 px-4 py-3 text-sm" aria-live="polite">
				{#if !canWrite}
					<p class="text-ink-muted">{m.editor_validation_needs_write()}</p>
				{:else if validationFailure}
					<p class="text-danger-ink">{validationFailure}</p>
				{:else if !validation}
					<p class="text-ink-muted">{m.editor_validation_pending()}</p>
				{:else}
					{#if stale}
						<p class="text-xs text-ink-faint">{m.editor_validation_stale()}</p>
					{/if}
					<p class="flex items-center gap-2 font-medium">
						{#if validation.valid}
							<CircleCheck class="size-4 text-success-ink" aria-hidden="true" />
							{m.editor_valid({ services: validation.services.length })}
						{:else}
							<CircleAlert class="size-4 text-danger-ink" aria-hidden="true" />
							{m.editor_invalid()}
						{/if}
					</p>
					{#if errors || warnings}
						<p class="text-xs text-ink-muted">
							{m.editor_issue_counts({ errors, warnings })}
						</p>
					{/if}
					{#if validation.issues.length}
						<ul class="flex flex-col gap-1.5">
							{#each validation.issues as issue, i (i)}
								<li>
									<button
										type="button"
										class="flex w-full items-start gap-2 rounded-md px-2 py-1.5 text-left hover:bg-line-soft disabled:cursor-default disabled:hover:bg-transparent"
										disabled={issue.line == null}
										onclick={() => issue.line != null && jumpTo(issue.line)}
									>
										{#if issue.severity === 'error'}
											<CircleAlert
												class="mt-0.5 size-4 shrink-0 text-danger-ink"
												aria-hidden="true"
											/>
											<span class="sr-only">{m.editor_severity_error()}:</span>
										{:else}
											<TriangleAlert
												class="mt-0.5 size-4 shrink-0 text-warning-ink"
												aria-hidden="true"
											/>
											<span class="sr-only">{m.editor_severity_warning()}:</span>
										{/if}
										<span class="min-w-0 flex-1">
											<span class="block break-words">{issue.message}</span>
											<span class="block text-xs text-ink-faint">
												{#if issue.service}{m.editor_issue_service({ service: issue.service })}{/if}
												{#if issue.service && issue.line != null}
													·
												{/if}
												{#if issue.line != null}{m.editor_issue_line({ line: issue.line })}{/if}
											</span>
										</span>
									</button>
								</li>
							{/each}
						</ul>
					{/if}
					{#if validation.missingVariables?.length}
						<div class="rounded-md border border-status-warning/50 bg-chip-warn px-3 py-2">
							<p class="font-medium">{m.editor_missing_vars()}</p>
							<p class="mt-1 font-mono text-xs break-all">
								{validation.missingVariables.join(', ')}
							</p>
							<p class="mt-1.5 text-xs text-ink-muted">{m.editor_missing_vars_hint()}</p>
							<button
								type="button"
								class="mt-2 text-xs font-semibold text-brand-blue underline"
								onclick={onshowsecrets}
							>
								{m.editor_to_secrets()}
							</button>
						</div>
					{/if}
				{/if}
			</div>
		</section>
	</div>
</div>
