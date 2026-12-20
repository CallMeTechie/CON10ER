<script lang="ts">
	import { CircleCheck } from '@lucide/svelte';
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/** "Das war ich nicht" (0.10.0): the link to the old address undoes a change. */
	const revert = page.url.searchParams.get('revert') === '1';
	let confirmed = $state('');
	let failure = $state('');
	let busy = $state(true);

	onMount(async () => {
		const token = page.url.searchParams.get('token') ?? '';
		if (!token) {
			failure = m.prof_link_invalid();
			busy = false;
			return;
		}
		try {
			if (revert) {
				confirmed = (await call(api.POST('/auth/email/revert', { body: { token } }))).email;
				// Every session ended, this one included.
				session.me = undefined;
			} else {
				confirmed = (await call(api.POST('/auth/email/confirm', { body: { token } }))).email;
				if (session.me) await session.refresh();
			}
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	});
</script>

<svelte:head>
	<title>{revert ? m.email_revert_title() : m.prof_confirm_title()} · CON10ER</title>
</svelte:head>

<h1 class="text-center font-display text-2xl font-bold">
	{revert ? m.email_revert_title() : m.prof_confirm_title()}
</h1>
<div class="mt-8 flex flex-col items-center gap-3 text-center">
	{#if busy}
		<Spinner label={m.common_loading()} />
	{:else if confirmed}
		<span class="grid size-12 place-items-center rounded-full bg-chip-ok text-success-ink">
			<CircleCheck class="size-6" aria-hidden="true" />
		</span>
		<p class="text-sm text-ink-muted" role="status">
			{revert
				? m.email_revert_done({ email: confirmed })
				: m.email_confirm_done({ email: confirmed })}
		</p>
	{:else}
		<div class="w-full text-left"><Notice kind="error">{failure}</Notice></div>
	{/if}
</div>
{#if !busy}
	<a href={session.me ? '/settings/profile' : '/login'} class="btn btn-primary mt-6 w-full">
		{session.me ? m.prof_to_account() : m.prof_back_to_login()}
	</a>
{/if}
