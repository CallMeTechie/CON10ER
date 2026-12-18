<script lang="ts">
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import PermissionPicker from './PermissionPicker.svelte';
	import {
		api,
		call,
		errorMessage,
		type PermissionInfo,
		type RoleDefinition
	} from '#lib/api/client.ts';
	import { roleDescription } from '#lib/access.ts';
	import { roles } from '#lib/roles.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		role,
		catalog,
		canManage,
		ondone
	}: {
		open?: boolean;
		/** Role to show or edit; undefined creates a custom role. */
		role?: RoleDefinition;
		catalog: PermissionInfo[];
		canManage: boolean;
		ondone: () => void;
	} = $props();

	const NAME_RE = /^[a-z0-9][a-z0-9._-]{0,63}$/;
	let name = $state('');
	let description = $state('');
	let requireMfa = $state(false);
	let permissions = $state<string[]>([]);
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	const builtin = $derived(!!role?.builtin);
	// Built-in roles keep their permissions; description and the 2FA duty stay editable.
	const permsLocked = $derived(!canManage || builtin);
	const nameError = $derived(
		!role && name.length > 0 && !NAME_RE.test(name) ? m.role_name_invalid() : undefined
	);
	const hasHostShell = $derived(permissions.includes('host:shell'));

	onOpen(
		() => open,
		() => {
			name = role?.name ?? '';
			description = role ? (role.builtin ? roleDescription(role) : role.description) : '';
			requireMfa = role?.requireMfa ?? false;
			permissions = role ? [...role.permissions] : [];
			failure = '';
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!canManage) return;
		busy = true;
		failure = '';
		try {
			if (role) {
				await call(
					api.PATCH('/roles/{roleName}', {
						params: { path: { roleName: role.name } },
						body: builtin
							? { requireMfa, description: description.trim() }
							: { requireMfa, description: description.trim(), permissions }
					})
				);
				toasts.success(m.role_saved({ name: roleLabel(role.name) }));
			} else {
				await call(
					api.POST('/roles', {
						body: { name, description: description.trim() || undefined, permissions, requireMfa }
					})
				);
				toasts.success(m.role_created({ name }));
			}
			open = false;
			await roles.load(true).catch(() => undefined);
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
	title={role
		? canManage
			? m.role_edit_title({ name: roleLabel(role.name) })
			: m.role_view_title({ name: roleLabel(role.name) })
		: m.role_create_title()}
	size="xl"
>
	<form id="{id}-form" class="flex flex-col gap-5" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if builtin}
			<Notice kind="info">{m.role_builtin_note()}</Notice>
		{/if}
		<div class="grid gap-4 md:grid-cols-2">
			{#if role}
				<div class="flex flex-col gap-1.5">
					<span class="text-sm font-medium">{m.role_name()}</span>
					<code class="font-mono text-sm">{role.name}</code>
				</div>
			{:else}
				<Field
					label={m.role_name()}
					hint={m.role_name_hint()}
					error={nameError}
					bind:value={name}
					autocomplete="off"
					autocapitalize="none"
					spellcheck={false}
					maxlength={64}
					required
				/>
			{/if}
			<Field
				label={m.role_description()}
				hint={m.field_optional()}
				bind:value={description}
				maxlength={500}
				autocomplete="off"
				disabled={!canManage}
			/>
		</div>
		<label class="flex items-start gap-3 text-sm">
			<input
				type="checkbox"
				class="mt-0.5 size-4 accent-brand-blue"
				bind:checked={requireMfa}
				disabled={!canManage}
			/>
			<span>
				<span class="font-medium">{m.role_require_mfa()}</span>
				<span class="block text-ink-muted">{m.role_require_mfa_hint()}</span>
			</span>
		</label>
		{#if hasHostShell}
			<Notice kind="warning">{m.role_host_shell_note()}</Notice>
		{/if}
		<PermissionPicker
			{catalog}
			bind:value={permissions}
			disabled={permsLocked}
			legend={m.role_permissions()}
		/>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{canManage ? m.common_cancel() : m.common_close()}
		</button>
		{#if canManage}
			<button
				type="submit"
				form="{id}-form"
				class="btn btn-primary"
				disabled={busy || (!role && (!NAME_RE.test(name) || permissions.length === 0))}
			>
				{role ? m.common_save() : m.role_create()}
			</button>
		{/if}
	{/snippet}
</Modal>
