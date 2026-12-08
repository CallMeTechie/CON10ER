<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import Field from '#lib/components/Field.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { safeNext, session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let username = $state('');
	let password = $state('');
	let busy = $state(false);
	let failure = $state('');
	// Set when the password was right and a second factor is required.
	let mfa = $state(false);
	let code = $state('');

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
				mfa = true;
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

	async function submitCode(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		failure = '';
		const c = code.trim();
		// Recovery codes look like "abcde-fghij"; TOTP codes are six digits.
		const method = /^\d{6}$/.test(c.replaceAll(' ', '')) ? 'totp' : 'recovery';
		try {
			await call(api.POST('/auth/login/mfa', { body: { method, code: c } }));
			await done();
		} catch (err) {
			failure = errorMessage(err);
			code = '';
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>{m.login_title()} · CON10ER</title></svelte:head>

<h1 class="text-center font-display text-2xl font-bold">{m.login_title()}</h1>
<p class="mt-2 text-center text-sm text-ink-muted">{m.login_intro()}</p>

{#if mfa}
	<form class="mt-8 flex flex-col gap-5" onsubmit={submitCode}>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<p class="text-sm text-ink-muted">
			<strong>{m.login_mfa_title()}:</strong>
			{m.login_mfa_hint()}
		</p>
		<Field
			label={m.field_mfa_code()}
			bind:value={code}
			name="code"
			autocomplete="one-time-code"
			autocapitalize="none"
			spellcheck={false}
			required
		/>
		<button type="submit" class="btn btn-primary mt-2 w-full" disabled={busy}>
			{busy ? m.login_busy() : m.login_mfa_submit()}
		</button>
	</form>
{:else}
	<form class="mt-8 flex flex-col gap-5" onsubmit={submit}>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<Field
			label={m.field_username()}
			bind:value={username}
			name="username"
			autocomplete="username"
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
		<button type="submit" class="btn btn-primary mt-2 w-full" disabled={busy}>
			{busy ? m.login_busy() : m.login_submit()}
		</button>
	</form>
{/if}
