<script lang="ts">
	import Field from '../Field.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { planLimit } from '#lib/cloud.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';
	import type { Tenant } from '#lib/tenants.ts';

	/** Creates a person (e.g. the administrator) in a tenant. */
	let {
		open = $bindable(false),
		tenant,
		oncreated,
		providerMode = false
	}: {
		open?: boolean;
		tenant: Pick<Tenant, 'id' | 'name'>;
		oncreated: () => void;
		/** A provider administrator creates the person in a sub-tenant (0.6.0). */
		providerMode?: boolean;
	} = $props();

	let email = $state('');
	let displayName = $state('');
	let password = $state('');
	/** Invitation by e-mail (the person sets the password) or a password set now (0.10.0). */
	let invite = $state(true);
	const mailAvailable = $derived(session.status?.passwordReset ?? false);
	let role = $state('administrator');
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();
	const roles = ['administrator', 'operator', 'deployer', 'viewer', 'auditor'];

	$effect(() => {
		if (!open) return;
		email = displayName = password = '';
		invite = session.status?.passwordReset ?? false;
		role = 'administrator';
		failure = '';
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		failure = '';
		try {
			const body = {
				email: email.trim(),
				displayName: displayName.trim() || undefined,
				role,
				...(invite ? { invite: true } : { password, passwordChangeRequired: true })
			};
			const params = { path: { tenantId: tenant.id } };
			const u = providerMode
				? await call(api.POST('/provider/sub-tenants/{tenantId}/users', { params, body }))
				: await call(api.POST('/tenants/{tenantId}/users', { params, body }));
			toasts.success(m.ten_invited({ name: u.email || u.username, tenant: tenant.name }));
			open = false;
			oncreated();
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
	title={m.ten_invite_title({ name: tenant.name })}
	description={m.ten_invite_text()}
	size="md"
>
	<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<Field
			label={m.email_login_field()}
			hint={m.email_users_email_hint()}
			bind:value={email}
			type="email"
			maxlength={254}
			autocomplete="off"
			autocapitalize="none"
			spellcheck={false}
			required
		/>
		<Field
			label={m.field_display_name()}
			hint={m.field_optional()}
			bind:value={displayName}
			maxlength={128}
			autocomplete="off"
		/>
		<fieldset class="flex flex-col gap-2 text-sm">
			<legend class="mb-1 font-medium">{m.field_password()}</legend>
			<label class="flex items-start gap-2 {mailAvailable ? '' : 'opacity-60'}">
				<input
					type="radio"
					class="mt-0.5 size-4 accent-brand-blue"
					bind:group={invite}
					value={true}
					disabled={!mailAvailable}
				/>
				<span>
					{m.email_users_invite()}
					<span class="block text-xs text-ink-muted">
						{mailAvailable ? m.email_ten_invite_hint() : m.email_users_invite_unavailable()}
					</span>
				</span>
			</label>
			<label class="flex items-start gap-2">
				<input
					type="radio"
					class="mt-0.5 size-4 accent-brand-blue"
					bind:group={invite}
					value={false}
				/>
				<span>{m.email_users_set_now()}</span>
			</label>
		</fieldset>
		{#if !invite}
			<Field
				label={m.ten_password()}
				hint={m.email_ten_password_hint()}
				type="password"
				bind:value={password}
				autocomplete="new-password"
				required
			/>
		{/if}
		<div class="flex flex-col gap-1.5">
			<label for="{id}-role" class="text-sm font-medium">{m.field_role()}</label>
			<select id="{id}-role" class="input" bind:value={role}>
				{#each roles as r (r)}
					<option value={r}>{r === 'administrator' ? m.ten_tenant_admin() : roleLabel(r)}</option>
				{/each}
			</select>
		</div>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{id}-form"
			class="btn btn-primary"
			disabled={busy || !email.trim() || (!invite && !password)}
		>
			{m.ten_invite()}
		</button>
	{/snippet}
</Modal>
