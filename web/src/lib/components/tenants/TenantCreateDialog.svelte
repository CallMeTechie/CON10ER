<script lang="ts">
	import Field from '../Field.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import QuotaFields from './QuotaFields.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';

	let {
		open = $bindable(false),
		oncreated,
		providerMode = false,
		providers = []
	}: {
		open?: boolean;
		oncreated: () => void;
		/** A provider administrator creates a sub-tenant of the own provider (0.6.0). */
		providerMode?: boolean;
		/** Providers the operator may put the new tenant under. */
		providers?: { id: string; name: string }[];
	} = $props();

	let name = $state('');
	let email = $state('');
	let hosts = $state('');
	let stacks = $state('');
	let storageGb = $state('');
	let isProvider = $state(false);
	let subTenants = $state('');
	let parentId = $state('');
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	$effect(() => {
		if (!open) return;
		name = email = hosts = stacks = storageGb = subTenants = parentId = '';
		isProvider = false;
		failure = '';
	});

	const num = (v: string) => Math.max(0, Math.floor(Number(v) || 0));

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!name.trim()) return;
		busy = true;
		failure = '';
		try {
			const body = {
				name: name.trim(),
				contactEmail: email.trim() || undefined,
				quota: {
					hosts: num(hosts),
					stacks: num(stacks),
					storageBytes: num(storageGb) * 1024 ** 3,
					tenants: isProvider ? num(subTenants) : undefined
				},
				provider: isProvider || undefined,
				parentId: parentId || undefined
			};
			const t = providerMode
				? await call(api.POST('/provider/sub-tenants', { body }))
				: await call(api.POST('/tenants', { body }));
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

<Modal
	bind:open
	title={providerMode ? m.vb06_create_sub() : m.ten_create()}
	description={providerMode ? m.vb06_create_sub_text() : m.ten_create_text()}
	size="md"
>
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
		{#if !providerMode}
			{#if providers.length && !isProvider}
				<div class="flex flex-col gap-1.5">
					<label for="{id}-parent" class="text-sm font-medium">{m.vb06_create_parent()}</label>
					<select id="{id}-parent" class="input" bind:value={parentId}>
						<option value="">{m.vb06_create_parent_none()}</option>
						{#each providers as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
					</select>
				</div>
			{/if}
			{#if !parentId}
				<label class="flex items-start gap-2.5 text-sm">
					<input
						type="checkbox"
						class="mt-0.5 size-4 accent-lv-provider"
						bind:checked={isProvider}
					/>
					<span>
						<b>{m.vb06_create_provider()}</b>
						<span class="block text-xs text-ink-muted">{m.vb06_create_provider_hint()}</span>
					</span>
				</label>
				{#if isProvider}
					<Field
						label={m.vb06_quota_sub_tenants()}
						type="number"
						min="0"
						inputmode="numeric"
						bind:value={subTenants}
						hint={m.ten_quota_hint()}
					/>
				{/if}
			{/if}
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{id}-form" class="btn btn-primary" disabled={busy || !name.trim()}>
			{providerMode ? m.vb06_create_sub() : m.ten_create()}
		</button>
	{/snippet}
</Modal>
