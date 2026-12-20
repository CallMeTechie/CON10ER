<script lang="ts">
	import { ArrowLeft, Mail, MailCheck } from '@lucide/svelte';
	import IconField from '#lib/components/IconField.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let login = $state('');
	let busy = $state(false);
	let sent = $state(false);
	let failure = $state('');

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!login.trim()) return;
		busy = true;
		failure = '';
		try {
			await call(api.POST('/auth/password/forgot', { body: { login: login.trim() } }));
			sent = true;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>{m.prof_forgot_title()} · CON10ER</title></svelte:head>

<h1 class="text-center font-display text-2xl font-bold">{m.prof_forgot_title()}</h1>
{#if sent}
	<div class="mt-8 flex flex-col items-center gap-3 text-center">
		<span class="grid size-12 place-items-center rounded-full bg-select text-brand-blue">
			<MailCheck class="size-6" aria-hidden="true" />
		</span>
		<p class="text-sm text-ink-muted" role="status">{m.prof_forgot_sent()}</p>
	</div>
{:else if !session.status?.passwordReset}
	<div class="mt-8">
		<Notice kind="warning">{m.prof_forgot_unavailable()}</Notice>
	</div>
{:else}
	<p class="mt-2 text-center text-sm text-ink-muted">{m.prof_forgot_intro()}</p>
	<form class="mt-8 flex flex-col gap-5" onsubmit={submit}>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<IconField
			label={m.email_login_field()}
			icon={Mail}
			bind:value={login}
			name="login"
			type="text"
			inputmode="email"
			autocomplete="username"
			autocapitalize="none"
			spellcheck={false}
			placeholder={m.email_login_placeholder()}
			required
		/>
		<button type="submit" class="btn btn-primary w-full" disabled={busy || !login.trim()}>
			{busy ? m.prof_forgot_busy() : m.prof_forgot_submit()}
		</button>
	</form>
	<p class="mt-4 text-center text-xs text-ink-faint">{m.prof_forgot_local_only()}</p>
{/if}
<a href="/login" class="btn btn-ghost mt-6 w-full">
	<ArrowLeft class="size-4" aria-hidden="true" />{m.prof_back_to_login()}
</a>
