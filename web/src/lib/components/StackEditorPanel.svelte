<script lang="ts">
	import { cloudHeld } from '#lib/cloud.svelte.ts';
	import { Check, CircleAlert, Sparkles } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import CodeEditor from './CodeEditor.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import StackPlanSummary from './StackPlanSummary.svelte';
	import {
		ApiFailure,
		api,
		call,
		errorMessage,
		type StackDetail,
		type StackDraft,
		type StackPlan,
		type StackRevision,
		type ValidationResult
	} from '#lib/api/client.ts';
	import type { EditorIssue } from '#lib/codemirror.ts';
	import { FormatError, formatYaml, referencedVariables } from '#lib/compose-outline.ts';
	import { missingVariables, placeOf, type VarPlace } from '#lib/stackvars.ts';
	import type { StackGit } from '#lib/git.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let {
		stack,
		file,
		canWrite,
		canDeploy,
		visible,
		busy,
		reloadKey,
		dirty = $bindable(false),
		compose = $bindable(''),
		env = $bindable(''),
		plan = $bindable(),
		validation = $bindable(),
		onsaved,
		onshowsecrets,
		onshowvar,
		chosenPlaces = {},
		onshowhistory,
		onrollback,
		git,
		onshowgit,
		baseline = $bindable()
	}: {
		stack: StackDetail;
		/** File shown in the editor. */
		file: 'compose' | 'env';
		canWrite: boolean;
		canDeploy: boolean;
		/** The panel stays mounted while hidden, so undo history and cursor survive tab changes. */
		visible: boolean;
		/** An operation runs for the stack. */
		busy: boolean;
		/** Changes after operations, to reload the revisions. */
		reloadKey: number;
		dirty?: boolean;
		/** Current editor contents. */
		compose?: string;
		env?: string;
		/** Prediction of the deploy for the current contents. */
		plan?: StackPlan;
		validation?: ValidationResult;
		onsaved: (draft: StackDraft) => void;
		onshowsecrets: () => void;
		/** Show the input for a missing variable in the secrets or .env tab. */
		onshowvar?: (name: string, place: VarPlace) => void;
		/** Where the user moved missing variables (default: the server's suggestion). */
		chosenPlaces?: Record<string, VarPlace>;
		onshowhistory: () => void;
		onrollback: (revision: StackRevision) => void;
		/** Git source of the stack, if connected. */
		git?: StackGit | null;
		onshowgit?: () => void;
		/** compose.yaml of the active revision (baseline of the change marks); undefined if never deployed. */
		baseline?: string;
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
	compose = untrack(() => stack.draft.compose);
	env = untrack(() => stack.draft.env);
	let saving = $state(false);
	let conflict = $state('');
	let saveFailure = $state('');
	let remoteChanged = $state(false);

	let validating = $state(false);
	let validationFailure = $state('');
	/** The shown result belongs to an older text; a new check is scheduled. */
	let stale = $state(false);
	let validateSeq = 0;
	let validateTimer: ReturnType<typeof setTimeout> | undefined;

	let planning = $state(false);
	let planFailure = $state('');
	let planSeq = 0;

	let cursor = $state({ line: 1, column: 1 });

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

	/** Saves the editor contents; true if they are saved afterwards. */
	export async function save(force = false): Promise<boolean> {
		if (!canWrite || saving) return false;
		if (!dirty && !force) return true;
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
			return compose === content.compose && env === content.env;
		} catch (err) {
			if (err instanceof ApiFailure && err.code === 'draft_conflict') {
				conflict = err.message;
			} else {
				saveFailure = errorMessage(err);
			}
			return false;
		} finally {
			saving = false;
		}
	}

	/** Drops unsaved changes and shows the saved draft again. */
	export function discard() {
		loadDraft({ compose: base.compose, env: base.env, version: base.version });
	}

	/** Re-indents compose.yaml (keeps comments; undoable). */
	export function format() {
		try {
			const out = formatYaml(compose);
			if (out !== compose) composeEditor?.replaceDoc(out);
		} catch (err) {
			toasts.error(
				m.stk_format_failed(),
				err instanceof FormatError ? err.message : errorMessage(err)
			);
		}
	}

	/** Replaces compose.yaml with an edit from the graphical view (one undoable change). */
	export function replaceCompose(text: string) {
		if (!canWrite || text === compose) return;
		composeEditor?.replaceDoc(text);
		// Before CodeMirror is loaded the change arrives here directly.
		if (compose !== text) onComposeChange(text);
	}

	/** Replaces the .env text (one undoable change), e.g. with values for missing variables. */
	export function replaceEnv(text: string) {
		if (!canWrite || text === env) return;
		envEditor?.replaceDoc(text);
		if (env !== text) onEnvChange(text);
	}

	/**
	 * Shows the saved draft again when nothing is unsaved and highlights the lines
	 * the assistant changed (0.8.0).
	 */
	export async function followAssistant(lines: number[]) {
		if (dirty) return;
		try {
			const fresh = await call(api.GET('/stacks/{stackId}', { params: { path: { stackId } } }));
			if (fresh.draft.version !== base.version) loadDraft(fresh.draft);
		} catch {
			// The page's polling picks the change up later.
		}
		if (lines.length) setTimeout(() => composeEditor?.flashLines(lines), 50);
	}

	/** Validates and predicts the deploy now. */
	export function check() {
		void validate();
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
		clearTimeout(validateTimer);
		validateTimer = setTimeout(() => void validate(), delay);
	}

	async function validate() {
		clearTimeout(validateTimer);
		if (!compose.trim()) return;
		const seq = ++validateSeq;
		validating = true;
		const checked = { compose, env };
		try {
			const result = await call(
				api.POST('/stacks/{stackId}/validate', {
					params: { path: { stackId } },
					body: checked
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
			if (result.valid) void predict(checked);
			else plan = undefined;
		} catch (err) {
			if (seq === validateSeq) validationFailure = errorMessage(err);
		} finally {
			if (seq === validateSeq) validating = false;
		}
	}

	/** Dry run of the given contents (needs the deploy permission). */
	async function predict(content: { compose: string; env: string }) {
		if (!canDeploy) return;
		const seq = ++planSeq;
		planning = true;
		try {
			const result = await call(
				api.POST('/stacks/{stackId}/plan', { params: { path: { stackId } }, body: content })
			);
			if (seq !== planSeq) return;
			plan = result;
			planFailure = '';
		} catch (err) {
			if (seq === planSeq) planFailure = errorMessage(err);
		} finally {
			if (seq === planSeq) planning = false;
		}
	}

	$effect(() => () => clearTimeout(validateTimer));

	// First check right away: the secrets and .env tabs also show what the Compose file expects.
	let checkedOnce = false;
	$effect(() => {
		if (!checkedOnce) {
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

	// Revisions and the content of the active one (baseline of the change marks).
	let revisions = $state<StackRevision[] | undefined>();
	let revisionsFailure = $state('');
	let baselineRev: number | undefined;

	$effect(() => {
		void reloadKey;
		const active = stack.activeRevision;
		const id = stackId;
		untrack(() => void loadRevisions(id, active));
	});

	async function loadRevisions(id: string, active: number | null | undefined) {
		try {
			revisions = await call(
				api.GET('/stacks/{stackId}/revisions', { params: { path: { stackId: id } } })
			);
			revisionsFailure = '';
		} catch (err) {
			revisionsFailure = errorMessage(err);
		}
		if (active == null) {
			baselineRev = undefined;
			baseline = undefined;
			composeEditor?.setBaseline(undefined);
			envEditor?.setBaseline(undefined);
			return;
		}
		if (baselineRev === active) return;
		try {
			const r = await call(
				api.GET('/stacks/{stackId}/revisions/{revision}', {
					params: { path: { stackId: id, revision: active } }
				})
			);
			baselineRev = active;
			baseline = r.compose ?? '';
			composeEditor?.setBaseline(r.compose ?? '');
			envEditor?.setBaseline(r.env ?? '');
		} catch {
			// Without the baseline the editor simply shows no change marks.
		}
	}

	// Assistant: only offered when it is switched on and set up for chats.
	let assistantReady = $state(false);
	$effect(() => {
		if (!session.can('assistant:use')) return;
		call(api.GET('/assistant/status'))
			.then((st) => (assistantReady = st.enabled && st.chatConfigured))
			.catch(() => (assistantReady = false));
	});
	const assistantHref = $derived(
		`/assistant?prompt=${encodeURIComponent(m.stk_assistant_prompt({ name: stack.name }))}`
	);

	const varList = $derived(validation?.variables);
	/** Missing variables: from the analysis, else (older servers) what Compose reported. */
	const missingVars = $derived(missingVariables(varList));
	const missing = $derived(
		varList ? missingVars.map((v) => v.name) : (validation?.missingVariables ?? [])
	);
	const missingRequired = $derived(missingVars.filter((v) => v.required));
	/** "required variable X is missing a value": listed with the missing variables instead. */
	const requiredRe = /required variable (\w+) is missing a value/;
	const errors = $derived(
		validation?.issues.filter((i) => {
			if (i.severity !== 'error') return false;
			const name = requiredRe.exec(i.message)?.[1];
			return !(name && missing.includes(name));
		}) ?? []
	);
	const warnings = $derived(
		validation?.issues.filter((i) => i.severity === 'warning' && i.service) ?? []
	);
	const variables = $derived(varList ? varList.map((v) => v.name) : referencedVariables(compose));

	/** "privileged: true gibt …" → code part and the rest. */
	function splitMessage(msg: string): [string, string] {
		const match = /^([a-z_]+: \S+) (.*)$/.exec(msg);
		return match ? [match[1] ?? '', match[2] ?? ''] : ['', msg];
	}

	const shownRevisions = $derived((revisions ?? []).slice(0, 4));
	const fileName = $derived(file === 'compose' ? 'compose.yaml' : '.env');
</script>

<svelte:window onkeydown={onWindowKeydown} />

{#snippet dot(color: string)}
	<span class="mt-[5px] size-2 shrink-0 rounded-full {color}" aria-hidden="true"></span>
{/snippet}

<div class="flex flex-col gap-4">
	{#if !canWrite && !cloudHeld()}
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

	<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1.75fr)_minmax(300px,1fr)]">
		<section
			class="card flex min-w-0 flex-col overflow-hidden"
			aria-label={m.stk_editor_region({ file: fileName })}
		>
			<div
				class="flex flex-wrap items-center gap-x-2.5 gap-y-2 border-b border-line px-3.5 py-2.5 text-[13px] text-ink-muted"
			>
				<span class="font-mono font-medium text-ink">{fileName}</span>
				<span class="inline-flex items-center gap-1.5 font-semibold" role="status">
					{#if validating && !validation}
						<Spinner />{m.stk_checking()}
					{:else if validationFailure}
						<CircleAlert class="size-3.5 text-danger-ink" aria-hidden="true" />
						<span class="text-danger-ink">{m.stk_check_failed()}</span>
					{:else if validation && !validation.valid}
						<CircleAlert class="size-3.5 text-danger-ink" aria-hidden="true" />
						<span class="text-danger-ink">
							{errors[0]?.line != null
								? m.stk_invalid_line({ line: errors[0].line })
								: !errors.length && missingRequired.length
									? m.v041_header_missing({ count: missingRequired.length })
									: m.editor_invalid()}
						</span>
					{:else if validation}
						<Check class="size-3.5 text-success-ink" strokeWidth={2.4} aria-hidden="true" />
						<span class="text-success-ink">{m.stk_valid_spec()}</span>
						{#if stale || validating}<span class="sr-only">{m.editor_validation_stale()}</span>{/if}
					{/if}
				</span>
				<span class="flex-1"></span>
				{#if file === 'compose' && canWrite}
					<button
						type="button"
						class="h-7 rounded-md border border-line bg-card px-2.5 text-xs font-medium text-ink hover:bg-line-soft"
						onclick={format}
					>
						{m.stk_format()}
					</button>
				{/if}
				{#if assistantReady}
					<a
						href={assistantHref}
						class="inline-flex h-7 items-center gap-1.5 rounded-md border border-[#a5e3f8] bg-chip-info px-2.5 text-xs font-semibold text-ink hover:bg-[#d6f1fb]"
					>
						<Sparkles
							class="size-3.5 text-brand-blue"
							aria-hidden="true"
						/>{m.stk_assistant_suggest()}
					</a>
				{/if}
			</div>
			<div class={file === 'compose' ? '' : 'hidden'}>
				<CodeEditor
					bind:this={composeEditor}
					doc={compose}
					language="yaml"
					readOnly={!canWrite}
					label={m.editor_compose_label()}
					frameless
					onchange={onComposeChange}
					onsave={() => save()}
					oncheck={check}
					oncursor={(line, column) => (cursor = { line, column })}
				/>
			</div>
			<div class={file === 'env' ? '' : 'hidden'}>
				<CodeEditor
					bind:this={envEditor}
					doc={env}
					language="text"
					readOnly={!canWrite}
					label={m.editor_env_label()}
					frameless
					onchange={onEnvChange}
					onsave={() => save()}
					oncheck={check}
					oncursor={(line, column) => (cursor = { line, column })}
				/>
			</div>
			<div
				class="flex flex-wrap gap-x-[18px] gap-y-1 border-t border-line px-3.5 py-2 text-xs text-ink-faint"
			>
				<span>{m.stk_cursor({ line: cursor.line, column: cursor.column })}</span>
				<span>{file === 'compose' ? m.stk_file_yaml() : m.stk_file_env()}</span>
				<span class="ml-auto" title={m.editor_keyboard_hint()}>{m.stk_shortcuts()}</span>
			</div>
		</section>

		<aside class="flex min-w-0 flex-col gap-4">
			<section class="card flex flex-col gap-3 p-[18px]" aria-labelledby="stk-check-h">
				<div class="flex items-center justify-between gap-2">
					<h2 id="stk-check-h" class="font-display text-base font-bold">
						{m.editor_validation()}
					</h2>
					{#if validating}<Spinner />{/if}
				</div>
				<div class="flex flex-col gap-3 text-[13px] leading-normal" aria-live="polite">
					{#if validationFailure}
						<p class="text-danger-ink">{validationFailure}</p>
					{:else if !validation}
						<p class="text-ink-muted">{m.editor_validation_pending()}</p>
					{:else}
						{#if validation.valid}
							<div class="flex items-start gap-2.5">
								{@render dot('bg-dot-ok')}<span>{m.stk_check_valid()}</span>
							</div>
						{/if}
						{#each errors as issue, i (i)}
							<button
								type="button"
								class="flex items-start gap-2.5 rounded-lg border border-status-danger/40 bg-chip-error p-2.5 text-left disabled:cursor-default"
								disabled={issue.line == null}
								onclick={() => issue.line != null && jumpTo(issue.line)}
							>
								{@render dot('bg-status-danger')}
								<span class="min-w-0 break-words">
									<span class="sr-only">{m.editor_severity_error()}:</span>
									{#if issue.line != null}<b>{m.stk_line({ line: issue.line })}</b>{/if}
									{issue.message}
								</span>
							</button>
						{/each}
						{#if variables.length}
							{#if missing.length === 0}
								<div class="flex items-start gap-2.5">
									{@render dot('bg-dot-ok')}
									<span class="min-w-0 break-words">
										{m.stk_check_vars_set({ names: variables.join(', ') })}
									</span>
								</div>
							{:else if !varList}
								<div class="flex items-start gap-2.5">
									{@render dot('bg-status-warning')}
									<span class="min-w-0 break-words">
										{m.stk_check_vars_missing({ names: missing.join(', ') })}
										<button
											type="button"
											class="ml-1 font-semibold text-brand-blue hover:underline"
											onclick={onshowsecrets}
										>
											{m.editor_to_secrets()}
										</button>
									</span>
								</div>
							{:else}
								<div
									class="flex flex-col gap-1.5 rounded-lg border p-2.5 {missingRequired.length
										? 'border-status-danger/40 bg-chip-error'
										: 'border-[#f6ddb0] bg-[#fffaf0]'}"
								>
									<div class="flex items-start gap-2.5">
										{@render dot(missingRequired.length ? 'bg-status-danger' : 'bg-status-warning')}
										<span class="min-w-0 font-semibold break-words">
											{missingRequired.length && missingRequired.length === missing.length
												? m.v041_check_missing_all_required({ count: missing.length })
												: missingRequired.length
													? m.v041_check_missing_required({
															count: missingRequired.length,
															total: missing.length
														})
													: missing.length === 1
														? m.fx050_missing_optional_one()
														: m.v041_check_missing_optional({ count: missing.length })}
										</span>
									</div>
									<ul class="flex flex-col gap-1 pl-[18px]">
										{#each missingVars as v (v.name)}
											{@const place = placeOf(v, chosenPlaces)}
											<li class="flex flex-wrap items-baseline gap-x-2">
												<button
													type="button"
													class="font-mono text-[12.5px] font-semibold text-brand-blue hover:underline"
													onclick={() => onshowvar?.(v.name, place)}
												>
													{v.name}
												</button>
												<span class="text-xs text-ink-muted">
													{v.required ? m.v041_required() : m.v041_stays_empty()} ·
													{place === 'secret' ? m.v041_goes_secret() : m.v041_goes_env()}
												</span>
											</li>
										{/each}
									</ul>
								</div>
							{/if}
						{/if}
						{#each warnings as issue, i (i)}
							{@const [code, rest] = splitMessage(issue.message)}
							<button
								type="button"
								class="flex items-start gap-2.5 rounded-lg border border-[#f6ddb0] bg-[#fffaf0] p-2.5 text-left hover:border-status-warning disabled:cursor-default"
								disabled={issue.line == null}
								onclick={() => issue.line != null && jumpTo(issue.line)}
							>
								{@render dot('bg-status-warning')}
								<span class="min-w-0 break-words">
									<span class="sr-only">{m.editor_severity_warning()}:</span>
									{#if issue.line != null}<b>{m.stk_line({ line: issue.line })}</b>{/if}
									{#if code}<code class="font-mono">{code}</code>{/if}
									{rest}
									<span class="text-ink-muted">
										({m.editor_issue_service({ service: issue.service ?? '' })})
									</span>
								</span>
							</button>
						{/each}
						{#if validation.valid && warnings.length === 0}
							<div class="flex items-start gap-2.5">
								{@render dot('bg-dot-ok')}<span>{m.stk_check_no_warnings()}</span>
							</div>
						{/if}
					{/if}
				</div>
			</section>

			<section class="card flex flex-col gap-2.5 p-[18px]" aria-labelledby="stk-plan-h">
				<div class="flex items-center justify-between gap-2">
					<h2 id="stk-plan-h" class="font-display text-base font-bold">{m.stk_plan_title()}</h2>
					{#if planning}<Spinner />{/if}
				</div>
				<div class="flex flex-col gap-2.5" aria-live="polite">
					{#if !canDeploy}
						<p class="text-[13px] text-ink-muted">
							{cloudHeld() ? m.cloud_held_plan() : m.stk_plan_needs_deploy()}
						</p>
					{:else if planFailure}
						<p class="text-[13px] text-danger-ink">{m.stk_plan_failed({ error: planFailure })}</p>
					{:else if validation && !validation.valid}
						<p class="text-[13px] text-ink-muted">{m.stk_plan_invalid()}</p>
					{:else if plan}
						<StackPlanSummary
							{plan}
							activeRevision={stack.activeRevision}
							envId={stack.environmentId}
						/>
					{:else}
						<p class="text-[13px] text-ink-muted">
							{planning ? m.stk_plan_running() : m.stk_plan_pending()}
						</p>
					{/if}
				</div>
			</section>

			<section class="card flex flex-col gap-2.5 p-[18px]" aria-labelledby="stk-rev-h">
				<div class="flex items-center justify-between gap-2">
					<h2 id="stk-rev-h" class="font-display text-base font-bold">{m.stk_revisions()}</h2>
					{#if (revisions?.length ?? 0) > shownRevisions.length}
						<button
							type="button"
							class="text-[13px] font-semibold text-brand-blue hover:underline"
							onclick={onshowhistory}
						>
							{m.stk_revisions_all({ count: revisions?.length ?? 0 })}
						</button>
					{/if}
				</div>
				{#if revisionsFailure}
					<p class="text-[13px] text-danger-ink">{revisionsFailure}</p>
				{:else if !revisions}
					<Spinner />
				{:else if revisions.length === 0}
					<p class="text-[13px] text-ink-muted">{m.stk_revisions_none()}</p>
				{:else}
					<ul class="flex flex-col gap-2.5">
						{#each shownRevisions as r (r.revision)}
							<li class="flex items-baseline justify-between gap-3 text-[13px]">
								<span class="shrink-0 {r.active ? 'font-semibold' : ''}" title={r.comment}>
									{r.active ? `#${r.revision} · ${m.stk_revision_active()}` : `#${r.revision}`}
								</span>
								<span class="min-w-0 text-right text-ink-muted">
									<span title={formatDateTime(r.createdAt)}>
										{r.createdBy} · {formatRelative(r.createdAt)}
									</span>
									{#if !r.active && canDeploy}
										<button
											type="button"
											class="ml-1 font-semibold text-brand-blue hover:underline disabled:opacity-50"
											disabled={busy}
											onclick={() => onrollback(r)}
										>
											{m.stk_rollback()}
										</button>
									{/if}
								</span>
							</li>
						{/each}
					</ul>
				{/if}
			</section>
		</aside>
	</div>
</div>
