<script lang="ts">
	import { KeyRound } from '@lucide/svelte';
	import { tick } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import Field from '#lib/components/Field.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import SecondFactorForm from '#lib/components/SecondFactorForm.svelte';
	import { ApiFailure, api, call, errorMessage, type SecondFactorMethod } from '#lib/api/client.ts';
	import { safeNext, session } from '#lib/session.svelte.ts';
	import { getAssertion, webauthnErrorMessage } from '#lib/webauthn.ts';
	import { m } from '#lib/i18n.ts';

	let username = $state('');
	let password = $state('');
	let busy = $state(false);
	let passkeyBusy = $state(false);
	let failure = $state('');
	/** Set when the password was right and a second factor is required. */
	let methods = $state<SecondFactorMethod[] | undefined>();
	let heading: HTMLHeadingElement | undefined = $state();

	async function done() {
		await session.refresh();
		await goto(safeNext(page.url.searchParams.get('next')), { replace: true });
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		failure = '';
		try {
			const res = await call(
				api.POST('/auth/login', { body: { username: username.trim(), password } })
			);
			if (res && 'mfaRequired' in res && res.mfaRequired) {
				methods = res.methods.length ? res.methods : ['totp', 'recovery'];
				password = '';
				await tick();
				heading?.focus();
				return;
			}
			await done();
		} catch (err) {
			failure = errorMessage(err);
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
	<p class="mt-2 text-center text-sm text-ink-muted">{m.login_intro()}</p>
	<form class="mt-8 flex flex-col gap-5" onsubmit={submit}>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<Field
			label={m.field_username()}
			bind:value={username}
			name="username"
			autocomplete="username webauthn"
			autocapitalize="none"
			spellcheck={false}
			required
		/>
		<Field
			label={m.field_password()}
			bind:value={password}
			type="password"
			name="password"
			autocomplete="current-password"
			required
		/>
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
{/if}
