<script lang="ts">
	import { secretField } from '#lib/autofill.ts';
	import { Wand2 } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import CopyButton from './CopyButton.svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import RoleSelect from './RoleSelect.svelte';
	import Toggle from './Toggle.svelte';
	import {
		errorMessage,
		type IdentityProvider,
		type IdentityProviderKind,
		type IdentityProviderRequest,
		type LdapConfig,
		type OidcConfig
	} from '#lib/api/client.ts';
	import { ACTIVE_DIRECTORY_PRESET, idpKindLabel, serverIdps, tenantIdps } from '#lib/idp.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		provider,
		tenant = false,
		onsaved
	}: {
		open?: boolean;
		/** Provider to edit; undefined creates a new one. */
		provider?: IdentityProvider;
		/** A provider of the active cloud tenant: only OIDC, only https. */
		tenant?: boolean;
		onsaved: (p: IdentityProvider) => void;
	} = $props();

	const uid = $props.id();

	type SecretMode = 'keep' | 'replace' | 'clear';

	let name = $state('');
	let kind = $state<IdentityProviderKind>('oidc');
	let enabled = $state(true);
	let jit = $state(false);
	let defaultRole = $state('viewer');
	let sortOrder = $state('0');
	let secret = $state('');
	let secretMode = $state<SecretMode>('replace');
	let busy = $state(false);
	let failure = $state('');

	// OIDC
	let issuer = $state('');
	let clientId = $state('');
	let scopes = $state('');
	let usernameClaim = $state('');
	let emailClaim = $state('');
	let nameClaim = $state('');
	let groupsClaim = $state('');
	let allowedGroups = $state('');
	let allowInsecureHttp = $state(false);

	// LDAP
	let url = $state('');
	let startTls = $state(false);
	let allowPlaintext = $state(false);
	let insecureSkipVerify = $state(false);
	let rootCas = $state('');
	let bindDn = $state('');
	let userBaseDn = $state('');
	let userFilter = $state('');
	let usernameAttribute = $state('');
	let emailAttribute = $state('');
	let nameAttribute = $state('');
	let groupBaseDn = $state('');
	let groupFilter = $state('');
	let groupNameAttribute = $state('');
	let useMemberOf = $state(false);
	let timeoutSeconds = $state('');

	const lines = (v: string) =>
		v
			.split(/[\n,]/)
			.map((x) => x.trim())
			.filter(Boolean);

	function reset(p: IdentityProvider | undefined) {
		name = p?.name ?? '';
		kind = p?.kind ?? 'oidc';
		enabled = p?.enabled ?? true;
		jit = p?.jitProvisioning ?? tenant;
		defaultRole = p?.defaultRole || 'viewer';
		sortOrder = String(p?.sortOrder ?? 0);
		secret = '';
		secretMode = p?.secretSet ? 'keep' : 'replace';
		const o: Partial<OidcConfig> = p?.oidc ?? {};
		issuer = o.issuer ?? '';
		clientId = o.clientId ?? '';
		scopes = (o.scopes ?? []).join(' ');
		usernameClaim = o.usernameClaim ?? '';
		emailClaim = o.emailClaim ?? '';
		nameClaim = o.nameClaim ?? '';
		groupsClaim = o.groupsClaim ?? '';
		allowedGroups = (o.allowedGroups ?? []).join('\n');
		allowInsecureHttp = o.allowInsecureHttp ?? false;
		applyLdap(p?.ldap ?? {});
	}

	function applyLdap(l: Partial<LdapConfig>) {
		url = l.url ?? url;
		startTls = l.startTls ?? false;
		allowPlaintext = l.allowPlaintext ?? false;
		insecureSkipVerify = l.insecureSkipVerify ?? false;
		rootCas = l.rootCas ?? '';
		bindDn = l.bindDn ?? '';
		userBaseDn = l.userBaseDn ?? '';
		userFilter = l.userFilter ?? '';
		usernameAttribute = l.usernameAttribute ?? '';
		emailAttribute = l.emailAttribute ?? '';
		nameAttribute = l.nameAttribute ?? '';
		groupBaseDn = l.groupBaseDn ?? '';
		groupFilter = l.groupFilter ?? '';
		groupNameAttribute = l.groupNameAttribute ?? '';
		useMemberOf = l.useMemberOf ?? false;
		timeoutSeconds = l.timeoutSeconds ? String(l.timeoutSeconds) : '';
	}

	/** Fills the attribute and filter fields with the Active Directory defaults. */
	function activeDirectory() {
		const p = ACTIVE_DIRECTORY_PRESET;
		userFilter = p.userFilter ?? '';
		usernameAttribute = p.usernameAttribute ?? '';
		emailAttribute = p.emailAttribute ?? '';
		nameAttribute = p.nameAttribute ?? '';
		groupFilter = p.groupFilter ?? '';
		groupNameAttribute = p.groupNameAttribute ?? '';
		useMemberOf = p.useMemberOf ?? false;
	}

	$effect(() => {
		if (!open) return;
		untrack(() => {
			failure = '';
			url = '';
			reset(provider);
		});
	});

	const errors = $derived.by(() => {
		const e: Record<string, string | undefined> = {};
		if (!name.trim()) e.name = m.notify_required();
		if (!/^-?\d+$/.test(sortOrder.trim())) e.sortOrder = m.idp_invalid_number();
		if (kind === 'oidc') {
			if (tenant && !/^https:\/\/\S+$/i.test(issuer.trim())) e.issuer = m.csso_https();
			else if (!/^https?:\/\/\S+$/i.test(issuer.trim())) e.issuer = m.notify_invalid_url();
			if (!clientId.trim()) e.clientId = m.notify_required();
		} else {
			if (!/^ldaps?:\/\/\S+$/i.test(url.trim())) e.url = m.idp_invalid_ldap_url();
			if (!userBaseDn.trim()) e.userBaseDn = m.notify_required();
			if (userFilter.trim() && !userFilter.includes('{username}'))
				e.userFilter = m.idp_filter_needs_username({ placeholder: '{username}' });
			if (timeoutSeconds.trim() && !/^\d+$/.test(timeoutSeconds.trim()))
				e.timeoutSeconds = m.idp_invalid_number();
		}
		return e;
	});
	const ready = $derived(Object.values(errors).every((x) => !x) && !busy);

	const opt = (v: string) => v.trim() || undefined;

	function body(): IdentityProviderRequest {
		const req: IdentityProviderRequest = {
			name: name.trim(),
			kind,
			enabled,
			jitProvisioning: jit,
			defaultRole: jit ? defaultRole : undefined,
			sortOrder: Number(sortOrder.trim())
		};
		if (secretMode === 'replace' && secret) req.secret = secret;
		if (secretMode === 'clear') req.clearSecret = true;
		if (kind === 'oidc') {
			req.oidc = {
				issuer: issuer.trim(),
				clientId: clientId.trim(),
				scopes: lines(scopes.replace(/\s+/g, ',')),
				usernameClaim: opt(usernameClaim),
				emailClaim: opt(emailClaim),
				nameClaim: opt(nameClaim),
				groupsClaim: opt(groupsClaim),
				allowedGroups: lines(allowedGroups),
				allowInsecureHttp: tenant ? undefined : allowInsecureHttp
			};
		} else {
			req.ldap = {
				url: url.trim(),
				startTls,
				allowPlaintext,
				insecureSkipVerify,
				rootCas: opt(rootCas),
				bindDn: opt(bindDn),
				userBaseDn: userBaseDn.trim(),
				userFilter: opt(userFilter),
				usernameAttribute: opt(usernameAttribute),
				emailAttribute: opt(emailAttribute),
				nameAttribute: opt(nameAttribute),
				groupBaseDn: opt(groupBaseDn),
				groupFilter: opt(groupFilter),
				groupNameAttribute: opt(groupNameAttribute),
				useMemberOf,
				timeoutSeconds: timeoutSeconds.trim() ? Number(timeoutSeconds.trim()) : undefined
			};
		}
		return req;
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!ready) return;
		busy = true;
		failure = '';
		try {
			const idps = tenant ? tenantIdps : serverIdps;
			const saved = provider ? await idps.update(provider.id, body()) : await idps.create(body());
			onsaved(saved);
			open = false;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

{#snippet check(label: string, value: boolean, set: (v: boolean) => void, hint?: string)}
	<div class="flex flex-col gap-0.5">
		<Toggle checked={value} {label} showLabel onchange={set} />
		{#if hint}<p class="text-xs text-ink-faint">{hint}</p>{/if}
	</div>
{/snippet}

<Modal
	bind:open
	title={provider ? m.idp_edit_title({ name: provider.name }) : m.idp_create_title()}
	size="xl"
>
	<form id="{uid}-form" class="flex flex-col gap-5" onsubmit={save} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}

		{#if !provider && !tenant}
			<fieldset class="flex flex-col gap-1.5">
				<legend class="mb-1.5 text-sm font-medium">{m.idp_field_kind()}</legend>
				<div class="flex flex-wrap gap-4 text-sm">
					{#each ['oidc', 'ldap'] as const as k (k)}
						<label class="flex items-center gap-2">
							<input type="radio" name="{uid}-kind" value={k} bind:group={kind} />
							{idpKindLabel(k)}
						</label>
					{/each}
				</div>
			</fieldset>
		{/if}

		<div class="grid gap-4 sm:grid-cols-[1fr_8rem]">
			<Field
				label={m.idp_field_name()}
				bind:value={name}
				hint={tenant ? m.csso_dialog_name_hint() : m.idp_field_name_hint()}
				error={errors.name}
				maxlength={100}
				required
			/>
			<Field
				label={m.idp_field_sort()}
				bind:value={sortOrder}
				inputmode="numeric"
				hint={tenant ? m.csso_sort_hint() : undefined}
				error={errors.sortOrder}
			/>
		</div>
		{@render check(m.idp_field_enabled(), enabled, (v) => (enabled = v))}

		{#if kind === 'oidc'}
			<h3 class="text-sm font-semibold">{m.idp_section_oidc()}</h3>
			<Field
				label={m.idp_field_issuer()}
				bind:value={issuer}
				placeholder="https://sso.example.com/realms/main"
				hint={m.idp_field_issuer_hint()}
				error={errors.issuer}
				spellcheck={false}
				required
			/>
			<div class="grid gap-4 sm:grid-cols-2">
				<Field
					label={m.idp_field_client_id()}
					bind:value={clientId}
					error={errors.clientId}
					spellcheck={false}
					required
				/>
				<Field
					label={m.idp_field_scopes()}
					bind:value={scopes}
					placeholder="openid profile email"
					hint={m.idp_field_scopes_hint()}
					spellcheck={false}
				/>
			</div>
			{#if provider?.callbackUrl}
				<div class="flex flex-col gap-1.5">
					<span class="text-sm font-medium">{m.idp_field_callback()}</span>
					<div class="flex items-center gap-2">
						<code class="min-w-0 flex-1 truncate rounded-md bg-chip-neutral px-2 py-1.5 text-xs">
							{provider.callbackUrl}
						</code>
						<CopyButton text={provider.callbackUrl} />
					</div>
					<p class="text-xs text-ink-faint">{m.idp_field_callback_hint()}</p>
				</div>
			{:else}
				<p class="text-xs text-ink-faint">{m.idp_field_callback_later()}</p>
			{/if}
			<div class="grid gap-4 sm:grid-cols-2">
				{#if !tenant}
					<Field
						label={m.idp_field_username_claim()}
						bind:value={usernameClaim}
						placeholder="preferred_username"
						spellcheck={false}
					/>
				{/if}
				<Field
					label={m.idp_field_email_claim()}
					bind:value={emailClaim}
					placeholder="email"
					spellcheck={false}
				/>
				<Field
					label={m.idp_field_name_claim()}
					bind:value={nameClaim}
					placeholder="name"
					spellcheck={false}
				/>
				<Field
					label={m.idp_field_groups_claim()}
					bind:value={groupsClaim}
					placeholder="groups"
					hint={m.idp_field_groups_claim_hint()}
					spellcheck={false}
				/>
			</div>
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-allowed" class="text-sm font-medium">
					{m.idp_field_allowed_groups()}
				</label>
				<textarea
					id="{uid}-allowed"
					class="input min-h-16 font-mono text-xs"
					bind:value={allowedGroups}
					spellcheck={false}></textarea>
				<p class="text-xs text-ink-faint">{m.idp_field_allowed_groups_hint()}</p>
			</div>
			{#if !tenant}
				{@render check(
					m.idp_field_insecure_http(),
					allowInsecureHttp,
					(v) => (allowInsecureHttp = v),
					m.idp_field_insecure_http_hint()
				)}
			{/if}
		{:else}
			<div class="flex flex-wrap items-center justify-between gap-2">
				<h3 class="text-sm font-semibold">{m.idp_section_ldap()}</h3>
				<button type="button" class="btn btn-secondary btn-sm" onclick={activeDirectory}>
					<Wand2 class="size-4" aria-hidden="true" />{m.idp_ad_preset()}
				</button>
			</div>
			<Field
				label={m.idp_field_url()}
				bind:value={url}
				placeholder="ldaps://dc1.example.com"
				error={errors.url}
				spellcheck={false}
				required
			/>
			<div class="grid gap-3 sm:grid-cols-2">
				{@render check(m.idp_field_starttls(), startTls, (v) => (startTls = v))}
				{@render check(
					m.idp_field_plaintext(),
					allowPlaintext,
					(v) => (allowPlaintext = v),
					m.idp_field_plaintext_hint()
				)}
				{@render check(
					m.idp_field_skip_verify(),
					insecureSkipVerify,
					(v) => (insecureSkipVerify = v),
					m.idp_field_skip_verify_hint()
				)}
			</div>
			<div class="flex flex-col gap-1.5">
				<label for="{uid}-cas" class="text-sm font-medium">{m.idp_field_root_cas()}</label>
				<textarea
					id="{uid}-cas"
					class="input min-h-16 font-mono text-xs"
					bind:value={rootCas}
					placeholder="-----BEGIN CERTIFICATE-----"
					spellcheck={false}></textarea>
			</div>
			<div class="grid gap-4 sm:grid-cols-2">
				<Field
					label={m.idp_field_bind_dn()}
					bind:value={bindDn}
					placeholder="CN=svc-con10er,OU=Service,DC=example,DC=com"
					hint={m.idp_field_bind_dn_hint()}
					spellcheck={false}
				/>
				<Field
					label={m.idp_field_user_base()}
					bind:value={userBaseDn}
					placeholder="OU=Users,DC=example,DC=com"
					error={errors.userBaseDn}
					spellcheck={false}
					required
				/>
				<Field
					label={m.idp_field_user_filter()}
					bind:value={userFilter}
					placeholder={'(&(objectClass=person)(uid={username}))'}
					error={errors.userFilter}
					spellcheck={false}
				/>
				<Field
					label={m.idp_field_username_attr()}
					bind:value={usernameAttribute}
					placeholder="uid"
					spellcheck={false}
				/>
				<Field
					label={m.idp_field_email_attr()}
					bind:value={emailAttribute}
					placeholder="mail"
					spellcheck={false}
				/>
				<Field
					label={m.idp_field_name_attr()}
					bind:value={nameAttribute}
					placeholder="cn"
					spellcheck={false}
				/>
				<Field
					label={m.idp_field_group_base()}
					bind:value={groupBaseDn}
					placeholder="OU=Groups,DC=example,DC=com"
					hint={m.idp_field_group_base_hint()}
					spellcheck={false}
				/>
				<Field
					label={m.idp_field_group_filter()}
					bind:value={groupFilter}
					placeholder={'(&(objectClass=groupOfNames)(member={dn}))'}
					spellcheck={false}
				/>
				<Field
					label={m.idp_field_group_name_attr()}
					bind:value={groupNameAttribute}
					placeholder="cn"
					spellcheck={false}
				/>
				<Field
					label={m.idp_field_timeout()}
					bind:value={timeoutSeconds}
					inputmode="numeric"
					placeholder="10"
					error={errors.timeoutSeconds}
				/>
			</div>
			{@render check(
				m.idp_field_member_of(),
				useMemberOf,
				(v) => (useMemberOf = v),
				m.idp_field_member_of_hint()
			)}
		{/if}

		<div class="flex flex-col gap-1.5">
			<label for="{uid}-secret" class="text-sm font-medium">
				{kind === 'oidc' ? m.idp_field_client_secret() : m.idp_field_bind_password()}
			</label>
			{#if provider?.secretSet}
				<div class="flex flex-wrap gap-4 text-sm">
					{#each [['keep', m.idp_secret_keep()], ['replace', m.idp_secret_replace()], ['clear', m.idp_secret_clear()]] as [mode, label] (mode)}
						<label class="flex items-center gap-2">
							<input type="radio" name="{uid}-secret-mode" value={mode} bind:group={secretMode} />
							{label}
						</label>
					{/each}
				</div>
			{/if}
			{#if secretMode === 'replace'}
				<input
					id="{uid}-secret"
					class="input"
					bind:value={secret}
					{...secretField('idp-client-secret')}
				/>
			{/if}
			<p class="text-xs text-ink-faint">{m.idp_secret_hint()}</p>
		</div>

		<h3 class="text-sm font-semibold">{m.idp_section_accounts()}</h3>
		{@render check(
			m.idp_field_jit(),
			jit,
			(v) => (jit = v),
			tenant ? m.csso_jit_hint() : m.idp_field_jit_hint()
		)}
		{#if jit}
			<RoleSelect bind:value={defaultRole} label={m.idp_field_default_role()} />
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={!ready}>
			{busy ? m.idp_saving() : m.common_save()}
		</button>
	{/snippet}
</Modal>
