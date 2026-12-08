<script lang="ts">
	import { untrack } from 'svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		env,
		onsaved
	}: { open?: boolean; env?: Environment; onsaved: () => void } = $props();

	let name = $state('');
	let busy = $state(false);
	let failure = $state('');

	$effect(() => {
		if (!open) return;
		const current = untrack(() => env?.name ?? '');
		name = current;
		failure = '';
	});

	const nameError = $derived(name.trim().length > 64 ? m.hosts_name_too_long() : undefined);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!env || !name.trim() || nameError) return;
		busy = true;
		failure = '';
		try {
			await call(
				api.PATCH('/environments/{envId}', {
					params: { path: { envId: env.id } },
					body: { name: name.trim() }
				})
			);
			toasts.success(m.hosts_renamed({ name: name.trim() }));
			open = false;
			onsaved();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.hosts_rename_title({ name: env?.name ?? '' })} size="sm">
	<form id="rename-host-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<Field
			label={m.hosts_field_name()}
			error={nameError}
			bind:value={name}
			maxlength={64}
			autocomplete="off"
			required
		/>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="rename-host-form"
			class="btn btn-primary"
			disabled={busy || !name.trim() || !!nameError}
		>
			{m.common_save()}
		</button>
	{/snippet}
</Modal>
