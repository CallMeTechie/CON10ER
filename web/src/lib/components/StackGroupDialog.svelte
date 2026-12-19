<script lang="ts">
	import { untrack } from 'svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage, type StackGroup, type StackGroupRef } from '#lib/api/client.ts';
	import { GROUP_NAME_MAX } from '#lib/stack-groups.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		mode,
		envId = '',
		project = '',
		group,
		groups = [],
		ondone
	}: {
		open?: boolean;
		/** assign: put project into a group; rename: rename group. */
		mode: 'assign' | 'rename';
		envId?: string;
		project?: string;
		group?: StackGroupRef;
		/** Existing groups (suggestions). */
		groups?: StackGroup[];
		ondone: () => void;
	} = $props();

	const uid = $props.id();
	let name = $state('');
	let busy = $state(false);
	let failure = $state('');

	$effect(() => {
		if (!open) return;
		name = untrack(() => (mode === 'rename' ? (group?.name ?? '') : ''));
		failure = '';
	});

	const clean = $derived(name.trim().replace(/\s+/g, ' '));
	const nameError = $derived(clean.length > GROUP_NAME_MAX ? m.sg_name_too_long() : undefined);
	const existing = $derived(
		groups.find((g) => g.name.toLowerCase() === clean.toLowerCase() && g.id !== group?.id)
	);
	const others = $derived(groups.filter((g) => g.id !== group?.id));

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!clean || nameError) return;
		busy = true;
		failure = '';
		try {
			if (mode === 'assign') {
				const g = await call(
					api.PUT('/environments/{envId}/compose-projects/{project}/group', {
						params: { path: { envId, project } },
						body: { name: clean }
					})
				);
				toasts.success(m.sg_assigned({ name: project, group: g.name }));
			} else if (group) {
				const g = await call(
					api.PATCH('/stack-groups/{groupId}', {
						params: { path: { groupId: group.id } },
						body: { name: clean }
					})
				);
				toasts.success(m.sg_renamed({ name: g.name }));
			}
			open = false;
			ondone();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={mode === 'assign'
		? m.sg_dialog_title({ name: project })
		: m.sg_rename_title({ name: group?.name ?? '' })}
	size="md"
>
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<Field
			label={m.sg_dialog_field()}
			hint={mode === 'assign' ? m.sg_dialog_hint() : undefined}
			error={nameError}
			bind:value={name}
			maxlength={GROUP_NAME_MAX}
			list="{uid}-groups"
			autocomplete="off"
			placeholder="CON10ER-Plattform"
			required
		/>
		<datalist id="{uid}-groups">
			{#each others as g (g.id)}
				<option value={g.name}></option>
			{/each}
		</datalist>
		{#if mode === 'assign' && clean && !nameError}
			<p class="text-sm text-ink-muted" aria-live="polite">
				{existing
					? m.sg_dialog_existing({ name: existing.name })
					: m.sg_dialog_new({ name: clean })}
			</p>
		{:else if mode === 'rename' && existing}
			<p class="text-sm font-medium text-danger-ink" aria-live="polite">
				{m.sg_rename_taken({ name: existing.name })}
			</p>
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{uid}-form"
			class="btn btn-primary"
			disabled={busy || !clean || !!nameError || (mode === 'rename' && !!existing)}
		>
			{mode === 'assign' ? m.sg_save() : m.common_save()}
		</button>
	{/snippet}
</Modal>
