<script lang="ts">
	import { Building2, KeyRound, Lock, LogIn, Mail } from '@lucide/svelte';
	import { onMount, tick } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import Field from '#lib/components/Field.svelte';
	import IconField from '#lib/components/IconField.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import SecondFactorForm from '#lib/components/SecondFactorForm.svelte';
	import {
		API_BASE,
		ApiFailure,
		api,
		call,
		errorMessage,
		type LoginProvider,
		type SecondFactorMethod
	} from '#lib/api/client.ts';
	import { idpLoginError } from '#lib/idp.ts';
	import { safeNext, serverPath, session } from '#lib/session.svelte.ts';
	import { getAssertion, webauthnErrorMessage } from '#lib/webauthn.ts';
	import { getLocale, m, setLocale } from '#lib/i18n.ts';

	let username = $state('');
	let password = $state('');
	let busy = $state(false);
	let passkeyBusy = $state(false);
	let failure = $state('');
	/** The address or password was wrong (the answer never tells which). */
	let wrongCredentials = $state(false);
	/** Set when the password was right and a second factor is required. */
	let methods = $state<SecondFactorMethod[] | undefined>();
	let heading: HTMLHeadingElement | undefined = $state();
	let providers = $state<LoginProvider[]>([]);
	/** Where the username/password form signs in: '' is the local account, else an LDAP provider. */
	let directory = $state('');

	/** Sign-in with the company account of a cloud tenant (only with CON10ER Cloud). */
	let companyOpen = $state(false);
	let companyFailure = $state('');
	let slug = $state('');
	const SLUG_KEY = 'con10er.login.company';

	const oidcProviders = $derived(providers.filter((p) => p.kind === 'oidc'));
	const ldapProviders = $derived(providers.filter((p) => p.kind === 'ldap'));
	const next = $derived(safeNext(page.url.searchParams.get('next')));

	function startUrl(p: LoginProvider): string {
		const q = next === '/' ? '' : `?next=${encodeURIComponent(next)}`;
		return `${API_BASE}/auth/oidc/${encodeURIComponent(p.id)}/start${q}`;
	}

	async function showSecondFactor(list: SecondFactorMethod[]) {
		methods = list.length ? list : ['totp', 'recovery'];
		password = '';
		await tick();
		heading?.focus();
	}

	onMount(() => {
		const code = page.url.searchParams.get('error');
		if (code === 'sso_unavailable') {
			companyFailure = idpLoginError(code);
			companyOpen = true;
		} else if (code) failure = idpLoginError(code);
		slug = localStorage.getItem(SLUG_KEY) ?? '';
		// Back from an identity provider whose account needs a second factor.
		if (page.url.searchParams.get('mfa') === '1') {
			call(api.GET('/auth/login/pending'))
				.then((res) => showSecondFactor(res.methods))
				.catch((err) => (failure = errorMessage(err)));
		}
		call(api.GET('/auth/providers'))
			.then((list) => {
				providers = list;
				const last = localStorage.getItem('con10er.login.directory') ?? '';
				if (list.some((p) => p.kind === 'ldap' && p.id === last)) directory = last;
			})
			.catch(() => (providers = []));
	});

	async function openCompany() {
		companyOpen = !companyOpen;
		companyFailure = '';
		if (!companyOpen) return;
		await tick();
		document.querySelector<HTMLInputElement>('input[name="company"]')?.focus();
	}

	function companyLogin(e: SubmitEvent) {
		e.preventDefault();
		const name = slug.trim().toLowerCase();
		if (!name) return;
		try {
			localStorage.setItem(SLUG_KEY, name);
		} catch {
			// Without storage the short name is not remembered.
		}
		const q = next === '/' ? '' : `?next=${encodeURIComponent(next)}`;
		window.location.assign(`/sso/${encodeURIComponent(name)}${q}`);
	}

	function pickDirectory(id: string) {
		directory = id;
		failure = '';
		try {
			localStorage.setItem('con10er.login.directory', id);
		} catch {
			// Storage may be unavailable (private mode); the choice is then not remembered.
		}
	}

	async function done() {
		await session.refresh();
		// The language chosen in the profile applies from the sign-in on.
		const lang = session.me?.user.locale;
		if ((lang === 'de' || lang === 'en') && lang !== getLocale())
			setLocale(lang, { reload: false });
		if (serverPath(next)) window.location.replace(next);
		else await goto(next, { replace: true });
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		failure = '';
		wrongCredentials = false;
		try {
			// The local form sends the e-mail address (0.10.0); directories keep their username.
			const res = directory
				? await call(
						api.POST('/auth/ldap/{providerId}/login', {
							params: { path: { providerId: directory } },
							body: { username: username.trim(), password }
						})
					)
				: await call(api.POST('/auth/login', { body: { email: username.trim(), password } }));
			if (res && 'mfaRequired' in res && res.mfaRequired) {
				await showSecondFactor(res.methods);
				return;
			}
			await done();
		} catch (err) {
			wrongCredentials =
				!directory && err instanceof ApiFailure && err.code === 'invalid_credentials';
			failure = wrongCredentials ? m.email_login_wrong() : errorMessage(err);
			password = '';
		} finally {
			busy = false;
		}
	}

	/** Back to the password form, e.g. after the pending sign-in expired. */
	function restart(message = '') {
		methods = undefined;
		failure = message;
	}

	async function verify(body: {
		method: SecondFactorMethod;
		code?: string;
		credential?: Record<string, unknown>;
	}) {
		try {
			await call(api.POST('/auth/login/mfa', { body }));
		} catch (err) {
			// The pending sign-in is gone (expired or too many attempts): start over.
			if (err instanceof ApiFailure && err.code === 'mfa_expired') {
				restart(err.message);
				return;
			}
			throw err;
		}
		await done();
	}

	async function getOptions() {
		try {
			return (await call(api.POST('/auth/login/webauthn/options'))).publicKey;
		} catch (err) {
			if (err instanceof ApiFailure && err.code === 'mfa_expired') restart(err.message);
			throw err;
		}
	}

	async function passkey() {
		passkeyBusy = true;
		failure = '';
		try {
			const options = await call(api.POST('/auth/passkey/options'));
			const credential = await getAssertion(options.publicKey);
			await call(api.POST('/auth/passkey/login', { body: { credential } }));
			await done();
		} catch (err) {
			failure = webauthnErrorMessage(err) ?? errorMessage(err);
		} finally {
			passkeyBusy = false;
		}
	}
</script>

<svelte:head><title>{m.login_title()} · CON10ER</title></svelte:head>

{#if methods}
	<h1 bind:this={heading} tabindex="-1" class="text-center font-display text-2xl font-bold">
		{m.login_mfa_title()}
	</h1>
	<p class="mt-2 text-center text-sm text-ink-muted">{m.login_mfa_intro()}</p>
	<div class="mt-8">
		<SecondFactorForm {methods} {getOptions} {verify} />
	</div>
	<button type="button" class="btn btn-ghost mt-4 w-full" onclick={() => restart()}>
		{m.login_mfa_back()}
	</button>
{:else}
	<h1 class="text-center font-display text-2xl font-bold">{m.login_title()}</h1>
	<p class="mt-2 text-center text-sm text-ink-muted">{m.email_login_intro()}</p>
	{#if oidcProviders.length}
		<div class="mt-8 flex flex-col gap-3">
			{#each oidcProviders as p (p.id)}
				<a class="btn btn-secondary w-full" href={startUrl(p)} data-sveltekit-reload>
					<LogIn class="size-4" aria-hidden="true" />
					{m.idp_login_with({ name: p.name })}
				</a>
			{/each}
		</div>
		<div class="mt-5 flex items-center gap-3 text-xs text-ink-faint" aria-hidden="true">
			<span class="h-px flex-1 bg-line"></span>
			{m.login_or()}
			<span class="h-px flex-1 bg-line"></span>
		</div>
	{/if}
	<form class="mt-8 flex flex-col gap-5" onsubmit={submit}>
		{#if failure && wrongCredentials}
			<Notice kind="error" title={failure}>{m.email_login_wrong_hint()}</Notice>
		{:else if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if ldapProviders.length}
			<div class="flex flex-col gap-1.5">
				<label for="login-directory" class="text-sm font-medium">{m.idp_login_directory()}</label>
				<select
					id="login-directory"
					class="input"
					value={directory}
					onchange={(e) => pickDirectory(e.currentTarget.value)}
				>
					<option value="">{m.idp_login_local()}</option>
					{#each ldapProviders as p (p.id)}
						<option value={p.id}>{p.name}</option>
					{/each}
				</select>
			</div>
		{/if}
		{#if directory}
			<Field
				label={m.field_username()}
				bind:value={username}
				name="username"
				autocomplete="username"
				autocapitalize="none"
				spellcheck={false}
				required
			/>
		{:else}
			<!-- type="text": during the transition the old username works in this field too. -->
			<IconField
				label={m.email_login_field()}
				icon={Mail}
				bind:value={username}
				name="username"
				type="text"
				inputmode="email"
				autocomplete="username webauthn"
				autocapitalize="none"
				spellcheck={false}
				placeholder={m.email_login_placeholder()}
				invalid={wrongCredentials}
				required
			/>
		{/if}
		<IconField
			label={m.field_password()}
			icon={Lock}
			bind:value={password}
			type="password"
			name="password"
			autocomplete="current-password"
			required
		/>
		{#if session.status?.passwordReset && !directory}
			<a
				href="/forgot-password"
				class="-mt-3 self-end text-xs font-medium text-brand-blue hover:underline"
			>
				{m.prof_forgot_link()}
			</a>
		{/if}
		<button type="submit" class="btn btn-primary mt-2 w-full" disabled={busy || passkeyBusy}>
			{busy ? m.login_busy() : m.login_submit()}
		</button>
	</form>
	<div class="my-5 flex items-center gap-3 text-xs text-ink-faint" aria-hidden="true">
		<span class="h-px flex-1 bg-line"></span>
		{m.login_or()}
		<span class="h-px flex-1 bg-line"></span>
	</div>
	<button
		type="button"
		class="btn btn-secondary w-full"
		disabled={busy || passkeyBusy}
		onclick={passkey}
	>
		<KeyRound class="size-4" aria-hidden="true" />
		{passkeyBusy ? m.login_passkey_waiting() : m.login_passkey()}
	</button>
	<p class="mt-2 text-center text-xs text-ink-faint">{m.login_passkey_hint()}</p>
	{#if session.status?.companyLogin}
		<button
			type="button"
			class="btn btn-secondary mt-4 w-full"
			aria-expanded={companyOpen}
			aria-controls="company-login"
			onclick={openCompany}
		>
			<Building2 class="size-4" aria-hidden="true" />{m.csso_login_button()}
		</button>
		{#if companyOpen}
			<form id="company-login" class="mt-4 flex flex-col gap-4" onsubmit={companyLogin}>
				{#if companyFailure}<Notice kind="error">{companyFailure}</Notice>{/if}
				<Field
					label={m.csso_login_slug()}
					bind:value={slug}
					name="company"
					hint={m.csso_login_hint()}
					placeholder="acme"
					autocomplete="organization"
					autocapitalize="none"
					spellcheck={false}
					maxlength={32}
					required
				/>
				<button type="submit" class="btn btn-primary w-full" disabled={!slug.trim()}>
					{m.csso_login_go()}
				</button>
			</form>
		{/if}
	{/if}
{/if}
