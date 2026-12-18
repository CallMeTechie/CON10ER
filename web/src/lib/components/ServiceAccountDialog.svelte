<script lang="ts">
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import RoleSelect from './RoleSelect.svelte';
	import { api, call, errorMessage, type User } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		account,
		defaultRole = 'viewer',
		ondone
	}: {
		open?: boolean;
		account?: User;
		/** Role preselected for a new account. */
		defaultRole?: string;
		ondone: (created?: User) => void;
	} = $props();

	let name = $state('');
	let displayName = $state('');
	let role = $state('viewer');
	let disabled = $state(false);
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	onOpen(
		() => open,
		() => {
			name = account?.username ?? '';
			displayName = account?.displayName ?? '';
			role = account?.role ?? defaultRole;
			disabled = account?.disabled ?? false;
			failure = '';
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		failure = '';
		try {
			if (account) {
				await call(
					api.PATCH('/service-accounts/{userId}', {
						params: { path: { userId: account.id } },
						body: { displayName: displayName.trim(), role, disabled }
					})
				);
				toasts.success(m.sa_saved({ name: account.username }));
				open = false;
				ondone();
			} else {
				const created = await call(
					api.POST('/service-accounts', {
						body: { name: name.trim(), displayName: displayName.trim() || undefined, role }
					})
				);
				toasts.success(m.sa_created({ name: created.username }));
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
	title={account ? m.sa_edit_title({ name: account.username }) : m.sa_create_title()}
	description={account ? undefined : m.sa_create_description()}
>
	<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if !account}
			<Field
				label={m.sa_name()}
				hint={m.sa_name_hint()}
				bind:value={name}
				autocomplete="off"
				autocapitalize="none"
				spellcheck={false}
				required
			/>
		{/if}
		<Field
			label={m.field_display_name()}
			hint={m.field_optional()}
			bind:value={displayName}
			autocomplete="off"
		/>
		<RoleSelect bind:value={role} />
		{#if account}
			<label class="flex items-start gap-3 text-sm">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={disabled} />
				<span>
					<span class="font-medium">{m.sa_disabled()}</span>
					<span class="block text-ink-muted">{m.sa_disabled_hint()}</span>
				</span>
			</label>
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{id}-form"
			class="btn btn-primary"
			disabled={busy || (!account && !name.trim())}
		>
			{account ? m.common_save() : m.sa_create()}
		</button>
	{/snippet}
</Modal>
