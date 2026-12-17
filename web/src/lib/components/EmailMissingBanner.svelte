<script lang="ts">
	import { Mail, X } from '@lucide/svelte';
	import { page } from '$app/state';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Asks administrators without an e-mail address to add one (forgotten password,
	 * notifications). Dismissed per browser and account.
	 */
	const key = $derived(`con10er.emailBanner.${session.user?.id ?? ''}`);
	let dismissed = $state(false);

	$effect(() => {
		try {
			dismissed = localStorage.getItem(key) === '1';
		} catch {
			dismissed = false;
		}
	});

	const show = $derived(
		!dismissed &&
			!!session.user &&
			session.user.kind === 'user' &&
			session.user.role === 'administrator' &&
			!session.user.email &&
			!session.user.pendingEmail &&
			session.user.authSource !== 'external' &&
			!(page.url.pathname === '/settings' && page.url.searchParams.get('tab') === 'account')
	);

	function dismiss() {
		dismissed = true;
		try {
			localStorage.setItem(key, '1');
		} catch {
			// Without storage the banner returns on the next visit.
		}
	}
</script>

{#if show}
	<div
		class="mb-6 flex flex-wrap items-center gap-3 rounded-lg border border-select-line bg-select px-4 py-3 text-sm"
		role="status"
	>
		<Mail class="size-4 shrink-0 text-brand-blue" aria-hidden="true" />
		<span class="min-w-0 flex-1">{m.prof_banner_text()}</span>
		<a href="/settings?tab=account" class="font-semibold text-brand-blue underline">
			{m.prof_banner_link()}
		</a>
		<button
			type="button"
			class="btn btn-ghost btn-sm"
			onclick={dismiss}
			aria-label={m.prof_banner_dismiss()}
			title={m.prof_banner_dismiss()}
		>
			<X class="size-4" aria-hidden="true" />
		</button>
	</div>
{/if}
