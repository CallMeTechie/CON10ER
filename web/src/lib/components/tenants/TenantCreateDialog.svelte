<script lang="ts">
	import Field from '../Field.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import QuotaFields from './QuotaFields.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';

	let { open = $bindable(false), oncreated }: { open?: boolean; oncreated: () => void } = $props();

	let name = $state('');
	let email = $state('');
	let hosts = $state('');
	let stacks = $state('');
	let storageGb = $state('');
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	$effect(() => {
		if (!open) return;
		name = email = hosts = stacks = storageGb = '';
		failure = '';
	});

	const num = (v: string) => Math.max(0, Math.floor(Number(v) || 0));

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!name.trim()) return;
		busy = true;
		failure = '';
		try {
			const t = await call(
				api.POST('/tenants', {
					body: {
						name: name.trim(),
						contactEmail: email.trim() || undefined,
						quota: {
							hosts: num(hosts),
							stacks: num(stacks),
							storageBytes: num(storageGb) * 1024 ** 3
						}
					}
				})
			);
			toasts.success(m.ten_created({ name: t.name }));
			open = false;
			await session.refresh();
			oncreated();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.ten_create()} description={m.ten_create_text()} size="md">
	<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<Field label={m.ten_name()} bind:value={name} maxlength={64} autocomplete="off" required />
		<Field
			label={m.ten_contact()}
			hint={m.field_optional()}
			type="email"
			bind:value={email}
			autocomplete="off"
		/>
		<QuotaFields bind:hosts bind:stacks bind:storageGb />
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{id}-form" class="btn btn-primary" disabled={busy || !name.trim()}>
			{m.ten_create()}
		</button>
	{/snippet}
</Modal>
