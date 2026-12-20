<script lang="ts">
	import { ArrowLeft, CircleCheck } from '@lucide/svelte';
	import { page } from '$app/state';
	import Field from '#lib/components/Field.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { MIN_PASSWORD_LENGTH } from '#lib/passwords.ts';
	import { m } from '#lib/i18n.ts';

	const token = page.url.searchParams.get('token') ?? '';
	/** The link of an invitation (0.10.0): sets the first password and confirms the address. */
	const invite = page.url.searchParams.get('invite') === '1';
	let password = $state('');
	let repeat = $state('');
	let busy = $state(false);
	let done = $state(false);
	let failure = $state('');

	const tooShort = $derived(password.length > 0 && password.length < MIN_PASSWORD_LENGTH);
	const mismatch = $derived(repeat.length > 0 && repeat !== password);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (password.length < MIN_PASSWORD_LENGTH || password !== repeat) return;
		busy = true;
		failure = '';
		try {
			await call(api.POST('/auth/password/reset', { body: { token, newPassword: password } }));
			done = true;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head>
	<title>{invite ? m.email_invite_title() : m.prof_reset_title()} · CON10ER</title>
</svelte:head>

<h1 class="text-center font-display text-2xl font-bold">
	{invite ? m.email_invite_title() : m.prof_reset_title()}
</h1>
{#if done}
	<div class="mt-8 flex flex-col items-center gap-3 text-center" role="status">
		<span class="grid size-12 place-items-center rounded-full bg-chip-ok text-success-ink">
			<CircleCheck class="size-6" aria-hidden="true" />
		</span>
		<p class="text-sm text-ink-muted">{invite ? m.email_invite_done() : m.prof_reset_done()}</p>
	</div>
	<a href="/login" class="btn btn-primary mt-6 w-full">{m.prof_back_to_login()}</a>
{:else if !token}
	<div class="mt-8"><Notice kind="error">{m.prof_link_invalid()}</Notice></div>
	{#if !invite}
		<a href="/forgot-password" class="btn btn-secondary mt-6 w-full">{m.prof_reset_new_link()}</a>
	{/if}
{:else}
	<p class="mt-2 text-center text-sm text-ink-muted">
		{invite ? m.email_invite_intro() : m.prof_reset_intro()}
	</p>
	<form class="mt-8 flex flex-col gap-5" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">
				{failure}{#if invite}<br />{m.email_invite_expired_hint()}{/if}
			</Notice>{/if}
		<Field
			label={m.users_new_password()}
			hint={m.password_rule({ min: MIN_PASSWORD_LENGTH })}
			error={tooShort ? m.password_too_short({ min: MIN_PASSWORD_LENGTH }) : undefined}
			type="password"
			autocomplete="new-password"
			bind:value={password}
			required
		/>
		<Field
			label={m.field_password_repeat()}
			error={mismatch ? m.password_mismatch() : undefined}
			type="password"
			autocomplete="new-password"
			bind:value={repeat}
			required
		/>
		<button
			type="submit"
			class="btn btn-primary w-full"
			disabled={busy || password.length < MIN_PASSWORD_LENGTH || password !== repeat}
		>
			{m.prof_reset_submit()}
		</button>
	</form>
	{#if !invite}<p class="mt-4 text-center text-xs text-ink-faint">{m.prof_reset_note()}</p>{/if}
	<a href="/login" class="btn btn-ghost mt-6 w-full">
		<ArrowLeft class="size-4" aria-hidden="true" />{m.prof_back_to_login()}
	</a>
{/if}
