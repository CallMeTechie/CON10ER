<script lang="ts">
	import { Check, Info, Mail, TriangleAlert } from '@lucide/svelte';
	import { goto } from '$app/navigation';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import UserAvatar from './UserAvatar.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '../api/schema';
	import { session } from '#lib/session.svelte.ts';
	import { isPlatformAdmin } from '#lib/tenants.ts';
	import { formatDate, m } from '#lib/i18n.ts';

	type Report = components['schemas']['EmailLoginReport'];

	/**
	 * One-time notice to platform administrators after the update to sign-in with the
	 * e-mail address (0.10.0): how many accounts are ready, which have no address and
	 * which share one. Dismissed per administrator on the server.
	 */
	let report = $state<Report | undefined>();
	let open = $state(false);
	let failure = $state('');
	let checked = '';
	/** Addresses typed for accounts without one, by user ID. */
	let typed = $state<Record<string, string>>({});
	let saving = $state('');

	const fix = $derived((report?.withoutEmail.length ?? 0) + (report?.shared.length ?? 0));
	const sharedAddress = $derived(report?.shared[0]?.email ?? '');

	$effect(() => {
		const id = session.user?.id ?? '';
		if (!id || checked === id || !isPlatformAdmin() || !session.can('user:manage')) return;
		checked = id;
		call(api.GET('/auth/email-login'))
			.then((r) => {
				report = r;
				open = r.notice;
			})
			.catch(() => undefined);
	});

	async function dismiss() {
		open = false;
		try {
			await call(api.DELETE('/auth/email-login/notice'));
		} catch {
			// Shown again on the next visit.
		}
	}

	async function fixNow() {
		await dismiss();
		await goto('/settings/tenant/users?tab=users&fix=1');
	}

	async function addEmail(id: string) {
		const email = (typed[id] ?? '').trim();
		if (!email) return;
		saving = id;
		failure = '';
		try {
			await call(
				api.PATCH('/users/{userId}', { params: { path: { userId: id } }, body: { email } })
			);
			report = await call(api.GET('/auth/email-login'));
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			saving = '';
		}
	}
</script>

{#if report}
	<Modal bind:open title={m.email_notice_title()} size="wide" onclose={() => void dismiss()}>
		{#snippet leading()}
			<span class="grid size-10 place-items-center rounded-lg bg-brand-blue text-white">
				<Mail class="size-5" aria-hidden="true" />
			</span>
		{/snippet}
		{#snippet subheader()}
			<p class="text-xs text-ink-muted">{m.email_notice_kicker()}</p>
		{/snippet}
		<div class="flex flex-col gap-4 text-sm">
			<p>{m.email_notice_intro({ count: report.total })}</p>
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<section class="rounded-lg border border-dot-ok/50 bg-chip-ok/50 p-4">
				<h3 class="flex items-center gap-2 font-semibold">
					<Check class="size-4 text-success-ink" aria-hidden="true" />
					<span class="flex-1">{m.email_notice_ready()}</span>
					<span class="font-display text-xl text-success-ink">{report.ready}</span>
				</h3>
				<p class="mt-2">
					{m.email_notice_ready_text({
						date: report.usernameUntil ? formatDate(report.usernameUntil) : '–'
					})}
				</p>
			</section>
			{#if report.withoutEmail.length}
				<section class="rounded-lg border border-status-warning/50 bg-chip-warn/50 p-4">
					<h3 class="flex items-center gap-2 font-semibold">
						<TriangleAlert class="size-4 text-warning-ink" aria-hidden="true" />
						<span class="flex-1">{m.email_notice_missing()}</span>
						<span class="font-display text-xl text-warning-ink">{report.withoutEmail.length}</span>
					</h3>
					<p class="mt-2">{m.email_notice_missing_text()}</p>
					<ul class="mt-3 flex flex-col gap-2">
						{#each report.withoutEmail as a (a.id)}
							<li
								class="flex flex-wrap items-center gap-3 rounded-lg border border-status-warning/40 bg-surface px-3 py-2"
							>
								<UserAvatar
									user={{ id: a.id, username: a.username, displayName: a.displayName }}
									size="sm"
								/>
								<span class="font-semibold">{a.displayName}</span>
								<code class="text-ink-muted">{a.username}</code>
								{#if a.tenantName}<span class="text-xs text-ink-faint">{a.tenantName}</span>{/if}
								<form
									class="ml-auto flex items-center gap-2"
									onsubmit={(e) => {
										e.preventDefault();
										void addEmail(a.id);
									}}
								>
									<input
										class="input w-64"
										type="email"
										placeholder={m.email_notice_add_placeholder()}
										aria-label={m.email_notice_add_label({ name: a.displayName })}
										bind:value={typed[a.id]}
									/>
									{#if typed[a.id]?.trim()}
										<button
											type="submit"
											class="btn btn-secondary btn-sm"
											disabled={saving === a.id}
										>
											{m.common_save()}
										</button>
									{/if}
								</form>
							</li>
						{/each}
					</ul>
				</section>
			{/if}
			{#if report.shared.length}
				<section class="rounded-lg border border-status-warning/50 bg-chip-warn/50 p-4">
					<h3 class="flex items-center gap-2 font-semibold">
						<TriangleAlert class="size-4 text-warning-ink" aria-hidden="true" />
						<span class="flex-1">{m.email_notice_shared()}</span>
						<span class="font-display text-xl text-warning-ink">{report.shared.length}</span>
					</h3>
					<p class="mt-2">{m.email_notice_shared_text()}</p>
					<div
						class="mt-3 flex flex-wrap items-center gap-3 rounded-lg border border-status-warning/40 bg-surface px-3 py-2"
					>
						{#each report.shared as a (a.id)}
							<span class="flex items-center gap-2">
								<UserAvatar
									user={{ id: a.id, username: a.username, displayName: a.displayName }}
									size="sm"
								/>
								<span class="font-semibold">{a.displayName}</span>
								<code class="text-ink-muted">{a.username}</code>
							</span>
						{/each}
						{#if sharedAddress}
							<span class="ml-auto text-ink-muted">
								{m.email_notice_shared_both({ email: sharedAddress })}
							</span>
						{/if}
					</div>
				</section>
			{/if}
			<section class="rounded-lg border border-line bg-page p-4">
				<h3 class="flex items-center gap-2 font-semibold">
					<Info class="size-4 text-brand-blue" aria-hidden="true" />
					<span class="flex-1">{m.email_notice_sso()}</span>
					<span class="font-display text-xl text-brand-blue">SSO</span>
				</h3>
				<p class="mt-2">{m.email_notice_sso_text()}</p>
			</section>
			<p class="text-xs text-ink-muted">{m.email_notice_footnote()}</p>
		</div>
		{#snippet footer()}
			<p class="mr-auto text-xs text-ink-muted">
				{#if fix}{m.email_notice_stays({ count: fix })}{/if}
			</p>
			<button type="button" class="btn btn-secondary" onclick={dismiss}>
				{fix ? m.email_notice_later() : m.email_notice_ok()}
			</button>
			{#if fix}
				<button type="button" class="btn btn-primary" onclick={fixNow}>
					{m.email_notice_fix({ count: fix })}
				</button>
			{/if}
		{/snippet}
	</Modal>
{/if}
