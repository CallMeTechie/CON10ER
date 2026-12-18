<script lang="ts">
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import RoleSelect from './RoleSelect.svelte';
	import { api, call, errorMessage, type Role, type User } from '#lib/api/client.ts';
	import { MIN_PASSWORD_LENGTH } from '#lib/passwords.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		user,
		onsaved
	}: {
		open?: boolean;
		/** User to edit; undefined creates a new one. */
		user?: User;
		onsaved: () => void;
	} = $props();

	let username = $state('');
	let displayName = $state('');
	let role = $state<Role>('viewer');
	let disabled = $state(false);
	let password = $state('');
	let email = $state('');
	let emailVerified = $state(false);
	let busy = $state(false);
	let failure = $state('');

	const editing = $derived(!!user);
	const managed = $derived(user?.authSource === 'external');
	const emailChanged = $derived(email.trim() !== (user?.email ?? ''));
	const isSelf = $derived(user?.id === session.user?.id);
	const passwordError = $derived(
		password.length > 0 && password.length < MIN_PASSWORD_LENGTH
			? m.password_too_short({ min: MIN_PASSWORD_LENGTH })
			: undefined
	);

	onOpen(
		() => open,
		() => {
			username = user?.username ?? '';
			displayName = user?.displayName ?? '';
			role = user?.role ?? 'viewer';
			disabled = user?.disabled ?? false;
			password = '';
			email = user?.email ?? '';
			emailVerified = false;
			failure = '';
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (passwordError || (!editing && !password)) return;
		busy = true;
		failure = '';
		try {
			if (user) {
				await call(
					api.PATCH('/users/{userId}', {
						params: { path: { userId: user.id } },
						body: {
							displayName: displayName.trim(),
							role,
							disabled,
							password: password || undefined,
							...(!managed && (emailChanged || (emailVerified && !user.emailVerified))
								? { email: email.trim(), emailVerified }
								: {})
						}
					})
				);
				toasts.success(m.users_saved({ name: user.username }));
				if (isSelf) await session.refresh();
			} else {
				await call(
					api.POST('/users', {
						body: {
							username: username.trim(),
							displayName: displayName.trim() || undefined,
							role,
							password,
							email: email.trim() || undefined,
							emailVerified: email.trim() ? emailVerified : undefined
						}
					})
				);
				toasts.success(m.users_created({ name: username.trim() }));
			}
			open = false;
			onsaved();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={editing ? m.users_edit_title({ name: user?.username ?? '' }) : m.users_create_title()}
>
	<form id="user-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if !editing}
			<Field
				label={m.field_username()}
				bind:value={username}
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
		{#if managed}
			<div class="flex flex-col gap-1.5">
				<span class="text-sm font-medium">{m.prof_field_email()}</span>
				<p class="input flex items-center bg-line-soft text-ink-muted">{user?.email || '–'}</p>
				<p class="text-xs text-ink-faint">{m.prof_email_managed()}</p>
			</div>
		{:else}
			<Field
				label={m.prof_field_email()}
				hint={m.field_optional()}
				bind:value={email}
				type="email"
				autocomplete="off"
				spellcheck={false}
			/>
			{#if email.trim() && (emailChanged || !user?.emailVerified)}
				<label class="-mt-2 flex items-start gap-3 text-sm">
					<input
						type="checkbox"
						class="mt-0.5 size-4 accent-brand-blue"
						bind:checked={emailVerified}
					/>
					<span>
						<span class="font-medium">{m.prof_admin_verified()}</span>
						<span class="block text-ink-muted">{m.prof_admin_verified_hint()}</span>
					</span>
				</label>
			{/if}
		{/if}
		{#if isSelf}
			<p class="text-sm text-ink-muted">{m.users_self_role_note()}</p>
		{:else}
			<RoleSelect bind:value={role} />
		{/if}
		<Field
			label={editing ? m.users_new_password() : m.field_password()}
			hint={editing ? m.users_new_password_hint() : m.password_rule({ min: MIN_PASSWORD_LENGTH })}
			error={passwordError}
			bind:value={password}
			type="password"
			autocomplete="new-password"
			required={!editing}
		/>
		{#if editing && !isSelf}
			<label class="flex items-start gap-3 text-sm">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={disabled} />
				<span>
					<span class="font-medium">{m.users_disabled()}</span>
					<span class="block text-ink-muted">{m.users_disabled_hint()}</span>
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
			form="user-form"
			class="btn btn-primary"
			disabled={busy || (!editing && (!username.trim() || !password))}
		>
			{editing ? m.common_save() : m.users_create()}
		</button>
	{/snippet}
</Modal>
