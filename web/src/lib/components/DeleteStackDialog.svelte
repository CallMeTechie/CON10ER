<script lang="ts">
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		stackId,
		name,
		deployed,
		cloud = false,
		ondeleted
	}: {
		open?: boolean;
		stackId: string;
		name: string;
		/** The stack has containers on the host. */
		deployed: boolean;
		/** In CON10ER Cloud the data goes with the stack, unless the person says otherwise. */
		cloud?: boolean;
		ondeleted: () => void;
	} = $props();

	let down = $state(true);
	let volumes = $state(false);
	let busy = $state(false);
	let failure = $state('');

	$effect(() => {
		if (open) {
			down = true;
			volumes = cloud;
			failure = '';
		}
	});

	$effect(() => {
		if (!down) volumes = false;
	});

	async function confirm() {
		busy = true;
		failure = '';
		try {
			await call(
				api.DELETE('/stacks/{stackId}', {
					params: { path: { stackId }, query: { down, volumes } }
				})
			);
			toasts.success(m.stack_deleted({ name }));
			open = false;
			ondeleted();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<ConfirmDialog
	bind:open
	title={m.stack_delete_title({ name })}
	description={m.stack_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	{busy}
	onconfirm={confirm}
>
	<div class="flex flex-col gap-4">
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<fieldset class="flex flex-col gap-3">
			<legend class="sr-only">{m.remove_options()}</legend>
			<label class="flex items-start gap-3 text-sm">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={down} />
				<span>
					<span class="font-medium">{m.stack_delete_down()}</span>
					<span class="block text-ink-muted">
						{deployed ? m.stack_delete_down_hint() : m.stack_delete_down_hint_none()}
					</span>
				</span>
			</label>
			<label class="flex items-start gap-3 text-sm {down ? '' : 'opacity-50'}">
				<input
					type="checkbox"
					class="mt-0.5 size-4 accent-brand-blue"
					disabled={!down}
					bind:checked={volumes}
				/>
				<span>
					<span class="font-medium">{m.stack_remove_volumes()}</span>
					<span class="block text-ink-muted">{m.stack_remove_volumes_hint()}</span>
				</span>
			</label>
		</fieldset>
		{#if down && deployed && !volumes}
			<p class="text-xs text-ink-faint">{m.stack_delete_keep_volumes()}</p>
		{/if}
		{#if !down && deployed}
			<Notice kind="warning">{m.stack_delete_keep_running()}</Notice>
		{/if}
	</div>
</ConfirmDialog>
