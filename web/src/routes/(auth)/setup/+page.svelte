<script lang="ts">
	import { goto } from '$app/navigation';
	import Field from '#lib/components/Field.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { MIN_PASSWORD_LENGTH } from '#lib/passwords.ts';

	let setupToken = $state('');
	let username = $state('');
	let displayName = $state('');
	let email = $state('');
	let password = $state('');
	let repeat = $state('');
	let busy = $state(false);
	let failure = $state('');
	let touched = $state(false);

	const tooShort = $derived(password.length > 0 && password.length < MIN_PASSWORD_LENGTH);
	const mismatch = $derived(repeat.length > 0 && repeat !== password);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		if (password.length < MIN_PASSWORD_LENGTH || password !== repeat) return;
		busy = true;
		failure = '';
		try {
			await call(
				api.POST('/auth/setup', {
					body: {
						setupToken: setupToken.trim(),
						username: username.trim(),
						displayName: displayName.trim() || undefined,
						email: email.trim() || undefined,
						password
					}
				})
			);
			await session.refresh();
			await goto('/', { replace: true });
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>{m.setup_title()} · CON10ER</title></svelte:head>

<h1 class="text-center font-display text-2xl font-bold">{m.setup_title()}</h1>
<p class="mt-2 text-center text-sm text-ink-muted">{m.setup_intro()}</p>

<a
	href="/setup/restore"
	class="mt-6 flex items-center justify-between gap-3 rounded-lg border border-line px-4 py-3 text-sm hover:bg-select"
>
	<span>
		<b class="block">{m.fb_fresh_restore()}</b><span class="text-xs text-ink-muted">
			{m.fb_fresh_link_hint()}
		</span>
	</span>
	<span aria-hidden="true" class="text-brand-blue">→</span>
</a>

<form class="mt-6 flex flex-col gap-5" onsubmit={submit} novalidate>
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	<Field
		label={m.field_setup_token()}
		hint={m.setup_token_hint()}
		bind:value={setupToken}
		name="setupToken"
		autocomplete="off"
		spellcheck={false}
		class="input font-mono"
		required
	/>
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
		label={m.field_display_name()}
		hint={m.field_optional()}
		bind:value={displayName}
		name="displayName"
		autocomplete="name"
	/>
	<Field
		label={m.prof_field_email()}
		hint={m.prof_setup_email_hint()}
		bind:value={email}
		type="email"
		name="email"
		autocomplete="email"
		spellcheck={false}
	/>
	<Field
		label={m.field_password()}
		hint={m.password_rule({ min: MIN_PASSWORD_LENGTH })}
		error={tooShort || (touched && password.length < MIN_PASSWORD_LENGTH)
			? m.password_too_short({ min: MIN_PASSWORD_LENGTH })
			: undefined}
		bind:value={password}
		type="password"
		name="password"
		autocomplete="new-password"
		required
	/>
	<Field
		label={m.field_password_repeat()}
		error={mismatch || (touched && repeat !== password) ? m.password_mismatch() : undefined}
		bind:value={repeat}
		type="password"
		name="passwordRepeat"
		autocomplete="new-password"
		required
	/>
	<button
		type="submit"
		class="btn btn-primary mt-2 w-full"
		disabled={busy || !setupToken.trim() || !username.trim()}
	>
		{busy ? m.setup_busy() : m.setup_submit()}
	</button>
</form>
