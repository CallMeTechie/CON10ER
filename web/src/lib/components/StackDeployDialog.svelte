<script lang="ts">
	import { Rocket } from '@lucide/svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import StackPlanSummary from './StackPlanSummary.svelte';
	import {
		api,
		call,
		errorMessage,
		type StackDetail,
		type StackOperation,
		type StackPlan,
		type ValidationResult
	} from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		stack,
		dirty,
		plan,
		validation,
		busy,
		onsave,
		onstarted
	}: {
		open?: boolean;
		stack: StackDetail;
		/** The editor has unsaved changes; they are saved before the deploy. */
		dirty: boolean;
		/** Prediction for the editor contents (from the editor panel). */
		plan?: StackPlan;
		validation?: ValidationResult;
		busy: boolean;
		/** Saves the editor; resolves to false if that failed. */
		onsave: () => Promise<boolean>;
		onstarted: (op: StackOperation) => void;
	} = $props();

	const stackId = $derived(stack.id ?? '');

	let comment = $state('');
	let pull = $state(false);
	let deploying = $state(false);
	let failure = $state('');

	$effect(() => {
		if (open) failure = '';
	});

	const invalid = $derived(validation != null && !validation.valid);
	const missing = $derived(validation?.missingVariables ?? []);

	async function deploy() {
		deploying = true;
		failure = '';
		try {
			if (dirty && !(await onsave())) {
				failure = m.stk_deploy_save_failed();
				return;
			}
			const op = await call(
				api.POST('/stacks/{stackId}/deploy', {
					params: { path: { stackId } },
					body: { comment: comment.trim() || undefined, pull }
				})
			);
			comment = '';
			pull = false;
			open = false;
			onstarted(op);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			deploying = false;
		}
	}
</script>

<Modal bind:open title={m.stk_deploy_title({ name: stack.name })} size="lg">
	<div class="flex flex-col gap-4">
		{#if failure}
			<Notice kind="error" title={m.deploy_failed_start()}>{failure}</Notice>
		{/if}
		{#if dirty}
			<Notice kind="info">{m.stk_deploy_saves_first()}</Notice>
		{/if}
		{#if invalid}
			<Notice kind="error" title={m.editor_invalid()}>{m.stk_deploy_invalid()}</Notice>
		{:else if missing.length}
			<Notice kind="warning">{m.stk_check_vars_missing({ names: missing.join(', ') })}</Notice>
		{/if}
		<section class="flex flex-col gap-2" aria-labelledby="stk-deploy-plan">
			<h3 id="stk-deploy-plan" class="text-sm font-semibold">{m.stk_plan_title()}</h3>
			{#if plan}
				<StackPlanSummary {plan} activeRevision={stack.activeRevision} />
			{:else if !invalid}
				<Spinner label={m.stk_plan_running()} />
			{/if}
		</section>
		<div class="flex flex-col gap-1.5">
			<label for="stk-deploy-comment" class="text-sm font-medium">{m.deploy_comment()}</label>
			<textarea
				id="stk-deploy-comment"
				class="input h-20 resize-y py-2"
				maxlength={500}
				placeholder={m.deploy_comment_placeholder()}
				bind:value={comment}></textarea>
		</div>
		<label class="flex items-start gap-3 text-sm">
			<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={pull} />
			<span>
				<span class="font-medium">{m.deploy_pull()}</span>
				<span class="block text-ink-muted">{m.deploy_pull_hint()}</span>
			</span>
		</label>
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="button"
			class="btn btn-primary"
			disabled={busy || deploying || invalid}
			onclick={deploy}
		>
			<Rocket class="size-4" aria-hidden="true" />{m.deploy_button()}
		</button>
	{/snippet}
</Modal>
