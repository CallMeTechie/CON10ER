<script lang="ts">
	import { ArrowRight, Mail } from '@lucide/svelte';
	import Field from './Field.svelte';
	import IconField from './IconField.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import RoleSelect from './RoleSelect.svelte';
	import { api, call, errorMessage, type Role, type User } from '#lib/api/client.ts';
	import { planLimit } from '#lib/cloud.svelte.ts';
	import { MIN_PASSWORD_LENGTH } from '#lib/passwords.ts';
	import { session } from '#lib/session.svelte.ts';
	import { isPlatformAdmin, meTenant } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { userLabel } from '#lib/users.ts';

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

	let displayName = $state('');
	let role = $state<Role>('viewer');
	let tenantId = $state('');
	let disabled = $state(false);
	let password = $state('');
	let changeAtFirstLogin = $state(true);
	let email = $state('');
	let emailVerified = $state(false);
	/** New accounts: send an invitation (the person sets the password) or set it now (0.10.0). */
	let mode = $state<'invite' | 'password'>('invite');
	let busy = $state(false);
	let failure = $state('');
	let touched = $state(false);
	/** Whether system mail is set up (invitations need it) and its sender. */
	let mailAvailable = $state(true);
	let sender = $state('');

	const editing = $derived(!!user);
	const managed = $derived(user?.authSource === 'external');
	const emailChanged = $derived(email.trim() !== (user?.email ?? ''));
	const isSelf = $derived(user?.id === session.user?.id);
	const emailValid = $derived(/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.trim()));
	const tenants = $derived(isPlatformAdmin() ? (meTenant()?.tenants ?? []) : []);
	const passwordError = $derived(
		password.length > 0 && password.length < MIN_PASSWORD_LENGTH
			? m.password_too_short({ min: MIN_PASSWORD_LENGTH })
			: undefined
	);
	const inviting = $derived(!editing && mode === 'invite');

	onOpen(
		() => open,
		() => {
			displayName = user?.displayName ?? '';
			role = user?.role ?? 'viewer';
			tenantId = user?.tenantId ?? (meTenant()?.activeId || meTenant()?.homeId || '');
			disabled = user?.disabled ?? false;
			password = '';
			changeAtFirstLogin = true;
			email = user?.email ?? '';
			emailVerified = false;
			failure = '';
			touched = false;
			if (!user) {
				// The server says whether "Passwort vergessen" works, i.e. system mail is set up.
				mailAvailable = session.status?.passwordReset ?? false;
				mode = mailAvailable ? 'invite' : 'password';
				sender = '';
				if (mailAvailable && isPlatformAdmin()) {
					call(api.GET('/settings/system-email'))
						.then((s) => (sender = s.from ?? ''))
						.catch(() => (sender = ''));
				}
			}
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		if (passwordError) return;
		if (!editing && (!emailValid || (mode === 'password' && !password))) return;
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
							passwordChangeRequired: password ? changeAtFirstLogin && !isSelf : undefined,
							...(!managed && (emailChanged || (emailVerified && !user.emailVerified))
								? { email: email.trim(), emailVerified }
								: {})
						}
					})
				);
				toasts.success(m.users_saved({ name: userLabel(user) }));
				if (isSelf) await session.refresh();
			} else {
				await call(
					api.POST('/users', {
						body: {
							email: email.trim(),
							displayName: displayName.trim() || undefined,
							role,
							tenantId: tenants.length > 1 && tenantId ? tenantId : undefined,
							...(mode === 'invite'
								? { invite: true }
								: { password, passwordChangeRequired: changeAtFirstLogin })
						}
					})
				);
				toasts.success(
					mode === 'invite'
						? m.email_users_invited({ email: email.trim() })
						: m.users_created({ name: email.trim() })
				);
			}
			open = false;
			onsaved();
		} catch (err) {
			if (planLimit.handle(err)) open = false;
			else failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={editing
		? m.users_edit_title({ name: user ? userLabel(user) : '' })
		: m.users_create_title()}
	size="form"
>
	<form id="user-form" class="flex flex-col gap-5" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if managed}
			<div class="flex flex-col gap-1.5">
				<span class="text-sm font-medium">{m.email_login_field()}</span>
				<p class="input flex items-center bg-line-soft text-ink-muted">{user?.email || '–'}</p>
				<p class="text-xs text-ink-faint">{m.prof_email_managed()}</p>
			</div>
		{:else}
			<IconField
				label={editing ? m.email_login_field() : m.email_users_field_required()}
				icon={Mail}
				hint={editing && user?.usernameLogin && user.loginName && !user.email
					? m.email_users_still_username({ name: user.loginName })
					: m.email_users_email_hint()}
				bind:value={email}
				type="email"
				autocomplete="off"
				autocapitalize="none"
				spellcheck={false}
				invalid={touched && !editing && !emailValid}
				placeholder={m.email_login_placeholder()}
				required={!editing}
			/>
			{#if editing && email.trim() && (emailChanged || !user?.emailVerified)}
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
		<Field
			label={m.field_display_name()}
			hint={m.email_users_display_hint()}
			bind:value={displayName}
			autocomplete="off"
		/>
		{#if isSelf}
			<p class="text-sm text-ink-muted">{m.users_self_role_note()}</p>
		{:else}
			<div class="grid gap-4 {!editing && tenants.length > 1 ? 'sm:grid-cols-2' : ''}">
				{#if !editing && tenants.length > 1}
					<div class="flex flex-col gap-1.5">
						<label for="user-tenant" class="text-sm font-medium">{m.email_users_tenant()}</label>
						<select id="user-tenant" class="input" bind:value={tenantId}>
							{#each tenants as t (t.id)}
								<option value={t.id}>{t.name}</option>
							{/each}
						</select>
					</div>
				{/if}
				<RoleSelect bind:value={role} />
			</div>
		{/if}
		{#if editing}
			{#if !managed}
				<Field
					label={m.users_new_password()}
					hint={m.users_new_password_hint()}
					error={passwordError}
					bind:value={password}
					type="password"
					autocomplete="new-password"
				/>
				{#if password && !isSelf}
					<label class="-mt-2 flex items-center gap-2 text-sm">
						<input
							type="checkbox"
							class="size-4 accent-brand-blue"
							bind:checked={changeAtFirstLogin}
						/>
						{m.email_users_change_first()}
					</label>
				{/if}
			{/if}
			{#if !isSelf}
				<label class="flex items-start gap-3 text-sm">
					<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={disabled} />
					<span>
						<span class="font-medium">{m.users_disabled()}</span>
						<span class="block text-ink-muted">{m.users_disabled_hint()}</span>
					</span>
				</label>
			{/if}
		{:else}
			<fieldset class="flex flex-col gap-3">
				<legend class="mb-2 text-sm font-medium">{m.field_password()}</legend>
				<label
					class="flex cursor-pointer items-start gap-3 rounded-lg border-2 p-4 {mode === 'invite'
						? 'border-brand-blue bg-select'
						: 'border-line'} {mailAvailable ? '' : 'cursor-not-allowed opacity-60'}"
				>
					<input
						type="radio"
						name="user-mode"
						value="invite"
						class="mt-1 size-4 accent-brand-blue"
						bind:group={mode}
						disabled={!mailAvailable}
					/>
					<span class="text-sm">
						<span class="font-semibold">{m.email_users_invite()}</span>
						<span
							class="ml-2 rounded bg-chip-info px-1.5 py-0.5 text-[11px] font-semibold tracking-wide text-brand-blue uppercase"
						>
							{m.email_users_recommended()}
						</span>
						<span class="mt-1 block text-ink-muted">
							{mailAvailable
								? m.email_users_invite_hint({ name: displayName.trim() || m.email_users_person() })
								: m.email_users_invite_unavailable()}
						</span>
					</span>
				</label>
				<label
					class="flex cursor-pointer items-start gap-3 rounded-lg border-2 p-4 {mode === 'password'
						? 'border-brand-blue bg-select'
						: 'border-line'}"
				>
					<input
						type="radio"
						name="user-mode"
						value="password"
						class="mt-1 size-4 accent-brand-blue"
						bind:group={mode}
					/>
					<span class="min-w-0 flex-1 text-sm">
						<span class="font-semibold">{m.email_users_set_now()}</span>
						<span class="mt-1 block text-ink-muted">{m.email_users_set_now_hint()}</span>
						{#if mode === 'password'}
							<span class="mt-3 flex flex-wrap items-center gap-3">
								<input
									class="input min-w-0 flex-1"
									type="password"
									autocomplete="new-password"
									aria-label={m.field_password()}
									placeholder={m.email_users_pw_placeholder({ min: MIN_PASSWORD_LENGTH })}
									aria-invalid={passwordError || (touched && !password) ? 'true' : undefined}
									bind:value={password}
								/>
								<span class="flex items-center gap-2 whitespace-nowrap">
									<input
										type="checkbox"
										class="size-4 accent-brand-blue"
										bind:checked={changeAtFirstLogin}
									/>
									{m.email_users_change_first()}
								</span>
							</span>
							{#if passwordError}
								<span class="mt-1 block text-xs font-medium text-danger-ink">{passwordError}</span>
							{/if}
						{/if}
					</span>
				</label>
			</fieldset>
		{/if}
	</form>
	{#snippet footer()}
		{#if inviting && sender}
			<p class="mr-auto text-xs text-ink-muted">{m.email_users_sender({ sender })}</p>
		{/if}
		<button type="button" class="btn btn-secondary" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="user-form"
			class="btn btn-primary"
			disabled={busy || (!editing && (!email.trim() || (mode === 'password' && !password)))}
		>
			{#if inviting}<ArrowRight class="size-4" aria-hidden="true" />{m.email_users_send()}{:else}
				{editing ? m.common_save() : m.users_create()}{/if}
		</button>
	{/snippet}
</Modal>
