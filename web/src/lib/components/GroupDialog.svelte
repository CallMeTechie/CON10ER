<script lang="ts">
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage, type Group } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		group,
		ondone
	}: { open?: boolean; group?: Group; ondone: (created?: Group) => void } = $props();

	let name = $state('');
	let description = $state('');
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	onOpen(
		() => open,
		() => {
			name = group?.name ?? '';
			description = group?.description ?? '';
			failure = '';
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!name.trim()) return;
		busy = true;
		failure = '';
		try {
			const body = { name: name.trim(), description: description.trim() };
			if (group) {
				await call(
					api.PATCH('/groups/{groupId}', { params: { path: { groupId: group.id } }, body })
				);
				toasts.success(m.group_saved({ name: body.name }));
				open = false;
				ondone();
			} else {
				const created = await call(api.POST('/groups', { body }));
				toasts.success(m.group_created({ name: body.name }));
				open = false;
				ondone(created);
			}
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={group ? m.group_edit_title({ name: group.name }) : m.group_create_title()}
	size="sm"
>
	<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<Field label={m.group_name()} bind:value={name} maxlength={64} autocomplete="off" required />
		<Field
			label={m.role_description()}
			hint={m.field_optional()}
			bind:value={description}
			maxlength={500}
			autocomplete="off"
		/>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{id}-form" class="btn btn-primary" disabled={busy || !name.trim()}>
			{group ? m.common_save() : m.group_create()}
		</button>
	{/snippet}
</Modal>
