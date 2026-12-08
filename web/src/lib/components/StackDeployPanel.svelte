<script lang="ts">
	import { Eye, Rocket, Save } from '@lucide/svelte';
	import DiffView from './DiffView.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type StackDetail,
		type StackOperation,
		type StackPlan
	} from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';

	let {
		stack,
		canDeploy,
		busy,
		dirty,
		onsave,
		onstarted
	}: {
		stack: StackDetail;
		canDeploy: boolean;
		/** An operation is running for this stack. */
		busy: boolean;
		/** The editor has unsaved changes. */
		dirty: boolean;
		onsave: () => void;
		onstarted: (op: StackOperation) => void;
	} = $props();

	const stackId = $derived(stack.id ?? '');

	let plan = $state<StackPlan | undefined>();
	let planning = $state(false);
	let planFailure = $state('');
	let comment = $state('');
	let pull = $state(false);
	let deploying = $state(false);
	let deployFailure = $state('');

	// A preview belongs to one draft version.
	let planVersion = -1;
	$effect(() => {
		if (stack.draft.version !== planVersion) plan = undefined;
	});

	async function preview() {
		planning = true;
		planFailure = '';
		try {
			const version = stack.draft.version;
			plan = await call(api.POST('/stacks/{stackId}/plan', { params: { path: { stackId } } }));
			planVersion = version;
		} catch (err) {
			planFailure = errorMessage(err);
		} finally {
			planning = false;
		}
	}

	async function deploy() {
		deploying = true;
		deployFailure = '';
		try {
			const op = await call(
				api.POST('/stacks/{stackId}/deploy', {
					params: { path: { stackId } },
					body: { comment: comment.trim() || undefined, pull }
				})
			);
			comment = '';
			plan = undefined;
			onstarted(op);
		} catch (err) {
			deployFailure = errorMessage(err);
		} finally {
			deploying = false;
		}
	}

	const firstDeploy = $derived(stack.activeRevision == null);
	const unchanged = $derived(!firstDeploy && stack.draft.differsFromActive === false);
	const envChanged = $derived(!!plan && (plan.activeEnv ?? '') !== (plan.draftEnv ?? ''));
	const activeLabel = $derived(
		firstDeploy
			? m.deploy_nothing_active()
			: m.deploy_active_rev({ rev: stack.activeRevision ?? 0 })
	);
</script>

<div class="flex flex-col gap-5">
	{#if !canDeploy}
		<Notice kind="info">{m.deploy_no_permission()}</Notice>
	{/if}
	{#if dirty}
		<Notice kind="warning" title={m.deploy_unsaved_title()}>
			<p>{m.deploy_unsaved()}</p>
			<button type="button" class="btn btn-secondary btn-sm mt-3" onclick={onsave}>
				<Save class="size-3.5" aria-hidden="true" />{m.deploy_save_first()}
			</button>
		</Notice>
	{/if}
	{#if unchanged}
		<Notice kind="info">{m.deploy_unchanged()}</Notice>
	{/if}

	<section class="card flex flex-col gap-4 p-5" aria-labelledby="preview-heading">
		<div class="flex flex-wrap items-center justify-between gap-3">
			<div>
				<h2 id="preview-heading" class="font-semibold">{m.deploy_preview()}</h2>
				<p class="text-sm text-ink-muted">{m.deploy_preview_hint()}</p>
			</div>
			<button
				type="button"
				class="btn btn-secondary"
				disabled={!canDeploy || planning}
				onclick={preview}
			>
				<Eye class="size-4" aria-hidden="true" />{m.deploy_preview_button()}
			</button>
		</div>
		{#if planning}
			<Spinner label={m.deploy_planning()} />
		{/if}
		{#if planFailure}
			<Notice kind="error" title={m.deploy_plan_failed()}>{planFailure}</Notice>
		{/if}
		{#if plan && !planning}
			<DiffView
				before={plan.activeCompose}
				after={plan.draftCompose}
				label="compose.yaml"
				beforeLabel={activeLabel}
				afterLabel={m.deploy_draft()}
			/>
			{#if envChanged}
				<DiffView
					before={plan.activeEnv ?? ''}
					after={plan.draftEnv ?? ''}
					label=".env"
					beforeLabel={activeLabel}
					afterLabel={m.deploy_draft()}
				/>
			{/if}
			<div class="flex flex-col gap-2">
				<h3 class="flex flex-wrap items-center gap-2 text-sm font-semibold">
					{m.deploy_dry_run()}
					{#if !plan.valid}
						<span class="text-danger-ink">{m.deploy_dry_run_failed()}</span>
					{/if}
				</h3>
				<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
				<pre
					class="on-dark max-h-72 overflow-auto rounded-lg bg-term px-4 py-3 font-mono text-[12.5px] leading-[1.6] break-all whitespace-pre-wrap text-term-ink"
					tabindex="0"
					aria-label={m.deploy_dry_run()}>{plan.output || m.op_no_output()}</pre>
			</div>
		{/if}
	</section>

	<section class="card flex flex-col gap-4 p-5" aria-labelledby="deploy-heading">
		<h2 id="deploy-heading" class="font-semibold">{m.deploy_title()}</h2>
		{#if deployFailure}
			<Notice kind="error" title={m.deploy_failed_start()}>{deployFailure}</Notice>
		{/if}
		<div class="flex flex-col gap-1.5">
			<label for="deploy-comment" class="text-sm font-medium">{m.deploy_comment()}</label>
			<textarea
				id="deploy-comment"
				class="input h-20 resize-y py-2"
				maxlength={500}
				placeholder={m.deploy_comment_placeholder()}
				disabled={!canDeploy}
				bind:value={comment}></textarea>
		</div>
		<label class="flex items-start gap-3 text-sm">
			<input
				type="checkbox"
				class="mt-0.5 size-4 accent-brand-blue"
				disabled={!canDeploy}
				bind:checked={pull}
			/>
			<span>
				<span class="font-medium">{m.deploy_pull()}</span>
				<span class="block text-ink-muted">{m.deploy_pull_hint()}</span>
			</span>
		</label>
		<div class="flex flex-wrap items-center gap-3">
			<button
				type="button"
				class="btn btn-primary"
				disabled={!canDeploy || busy || deploying}
				onclick={deploy}
			>
				<Rocket class="size-4" aria-hidden="true" />{m.deploy_button()}
			</button>
			{#if busy}
				<span class="text-sm text-ink-muted">{m.stack_busy()}</span>
			{:else}
				<span class="text-sm text-ink-muted">
					{m.deploy_uses_saved({ version: stack.draft.version })}
				</span>
			{/if}
		</div>
	</section>
</div>
