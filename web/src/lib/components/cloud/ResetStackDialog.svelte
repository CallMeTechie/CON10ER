<script lang="ts">
	import { goto } from '$app/navigation';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import { api, call, errorMessage, type StackOperation } from '#lib/api/client.ts';
	import type { CloudStackBackup } from '#lib/cloud.svelte.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { backupWhen } from '#lib/cloudbackup.ts';
	import { formatRelative, m } from '#lib/i18n.ts';
	import { stackHref } from '#lib/stacks.ts';

	/** "Stack zurücksetzen": back to the state of one of the daily backups. */
	let {
		open = $bindable(false),
		stacks,
		stackId,
		onstarted
	}: {
		open?: boolean;
		/** Stacks to choose from; with one there is nothing to choose. */
		stacks: { id: string; name: string }[];
		stackId?: string;
		/** Called instead of opening the page of the stack. */
		onstarted?: (op: StackOperation) => void;
	} = $props();
	const id = $props.id();

	let chosen = $state('');
	let backups = $state<CloudStackBackup[] | undefined>();
	let backupId = $state('');
	let failure = $state('');
	let busy = $state(false);

	onOpen(
		() => open,
		() => {
			chosen = stackId ?? stacks[0]?.id ?? '';
			failure = '';
		}
	);

	$effect(() => {
		if (!open || !chosen) return;
		backups = undefined;
		backupId = '';
		let gone = false;
		call(api.GET('/stacks/{stackId}/cloud-backups', { params: { path: { stackId: chosen } } }))
			.then((l) => {
				if (gone) return;
				backups = l;
				backupId = l.find(usable)?.id ?? '';
				failure = '';
			})
			.catch((err) => {
				if (gone) return;
				backups = [];
				failure = errorMessage(err);
			});
		return () => (gone = true);
	});

	/** A backup without data has nothing to go back to. */
	const usable = (b: CloudStackBackup) => b.status === 'ok' && b.volumes > 0;
	const anyUsable = $derived((backups ?? []).some(usable));
	const name = $derived(stacks.find((s) => s.id === chosen)?.name ?? '');

	async function reset() {
		busy = true;
		failure = '';
		try {
			const op = await call(
				api.POST('/stacks/{stackId}/cloud-backups/{backupId}/restore', {
					params: { path: { stackId: chosen, backupId } }
				})
			);
			open = false;
			if (onstarted) onstarted(op);
			else await goto(stackHref(chosen));
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.cloud_reset_title()} description={m.cloud_reset_text()}>
	<div class="flex flex-col gap-4">
		{#if stacks.length > 1}
			<div class="flex flex-col gap-1.5">
				<label for="{id}-s" class="text-[13px] font-semibold">{m.cloud_reset_which()}</label>
				<select id="{id}-s" class="input" bind:value={chosen}>
					{#each stacks as s (s.id)}<option value={s.id}>{s.name}</option>{/each}
				</select>
			</div>
		{/if}
		{#if !backups}
			<Spinner label={m.common_loading()} />
		{:else if !anyUsable}
			{#if !failure}<p class="text-sm text-ink-muted">{m.cloud_reset_none()}</p>{/if}
		{:else}
			<fieldset class="flex max-h-[40vh] flex-col gap-2 overflow-y-auto">
				<legend class="mb-1.5 text-[13px] font-semibold">{m.cloud_reset_when()}</legend>
				{#each backups as b (b.id)}
					<label
						class="flex items-center gap-3 rounded-lg border px-3 py-2.5 text-sm has-disabled:opacity-60
							{backupId === b.id ? 'border-brand-blue bg-[#F4F7FC]' : 'border-line'}"
					>
						<input
							type="radio"
							name="{id}-b"
							value={b.id}
							bind:group={backupId}
							disabled={!usable(b)}
							class="size-4 accent-brand-blue"
						/>
						<span class="flex flex-1 flex-wrap justify-between gap-x-3">
							<b class="font-semibold">{backupWhen(b.createdAt)}</b>
							<span class="text-ink-muted">
								{b.status !== 'ok'
									? m.cloud_reset_failed()
									: b.volumes === 0
										? m.cloud_reset_empty()
										: formatRelative(b.createdAt)}
							</span>
						</span>
					</label>
				{/each}
			</fieldset>
			<Notice kind="warning">{m.cloud_reset_warning({ name })}</Notice>
		{/if}
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-secondary text-ink" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="button" class="btn btn-danger" disabled={!backupId || busy} onclick={reset}>
			{m.cloud_reset_do()}
		</button>
	{/snippet}
</Modal>
