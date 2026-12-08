<script lang="ts">
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Notice from './Notice.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		title,
		description,
		forceLabel,
		forceHint,
		warning,
		onconfirm
	}: {
		open?: boolean;
		title: string;
		description: string;
		/** Offer a "force" option when set. */
		forceLabel?: string;
		forceHint?: string;
		warning?: string;
		/** Removes the resource; a thrown error is shown in the dialog. */
		onconfirm: (force: boolean) => Promise<void>;
	} = $props();

	let force = $state(false);
	let busy = $state(false);
	let failure = $state('');

	$effect(() => {
		if (open) {
			force = false;
			failure = '';
		}
	});

	async function confirm() {
		busy = true;
		failure = '';
		try {
			await onconfirm(force);
			open = false;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<ConfirmDialog
	bind:open
	{title}
	{description}
	confirmLabel={m.action_remove()}
	danger
	{busy}
	onconfirm={confirm}
>
	<div class="flex flex-col gap-4">
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if warning}<Notice kind="warning">{warning}</Notice>{/if}
		{#if forceLabel}
			<label class="flex items-start gap-3 text-sm">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={force} />
				<span>
					<span class="font-medium">{forceLabel}</span>
					{#if forceHint}<span class="block text-ink-muted">{forceHint}</span>{/if}
				</span>
			</label>
		{/if}
	</div>
</ConfirmDialog>
