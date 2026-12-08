<script lang="ts">
	import { Monitor, ShieldCheck } from '@lucide/svelte';
	import Field from './Field.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage, type Session } from '#lib/api/client.ts';
	import { MIN_PASSWORD_LENGTH } from '#lib/passwords.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m, roleLabel } from '#lib/i18n.ts';

	let current = $state('');
	let next = $state('');
	let repeat = $state('');
	let saving = $state(false);
	let pwFailure = $state('');

	let sessions = $state<Session[] | undefined>();
	let sessionsFailure = $state('');

	const tooShort = $derived(next.length > 0 && next.length < MIN_PASSWORD_LENGTH);
	const mismatch = $derived(repeat.length > 0 && repeat !== next);

	async function loadSessions() {
		try {
			sessions = (await call(api.GET('/auth/sessions'))).sort(
				(a, b) => Number(b.current) - Number(a.current) || b.lastSeenAt.localeCompare(a.lastSeenAt)
			);
			sessionsFailure = '';
		} catch (err) {
			sessionsFailure = errorMessage(err);
		}
	}

	$effect(() => {
		void loadSessions();
	});

	async function changePassword(e: SubmitEvent) {
		e.preventDefault();
		if (next.length < MIN_PASSWORD_LENGTH || next !== repeat) return;
		saving = true;
		pwFailure = '';
		try {
			await call(
				api.PUT('/auth/me/password', { body: { currentPassword: current, newPassword: next } })
			);
			current = next = repeat = '';
			toasts.success(m.account_password_changed(), m.account_password_changed_detail());
			await loadSessions();
		} catch (err) {
			pwFailure = errorMessage(err);
		} finally {
			saving = false;
		}
	}

	async function revoke(s: Session) {
		try {
			await call(
				api.DELETE('/auth/sessions/{sessionId}', { params: { path: { sessionId: s.id } } })
			);
			toasts.success(m.account_session_revoked());
			await loadSessions();
		} catch (err) {
			toasts.error(m.account_session_revoke_failed(), errorMessage(err));
		}
	}

	/** Rough, readable description of a user agent string. */
	function describeAgent(ua: string | undefined): string {
		if (!ua) return m.account_unknown_device();
		const browser = /Edg\//.test(ua)
			? 'Edge'
			: /Firefox\//.test(ua)
				? 'Firefox'
				: /Chrome\//.test(ua)
					? 'Chrome'
					: /Safari\//.test(ua)
						? 'Safari'
						: /curl\//.test(ua)
							? 'curl'
							: '';
		const os = /Windows/.test(ua)
			? 'Windows'
			: /Android/.test(ua)
				? 'Android'
				: /iPhone|iPad/.test(ua)
					? 'iOS'
					: /Mac OS X/.test(ua)
						? 'macOS'
						: /Linux/.test(ua)
							? 'Linux'
							: '';
		return [browser, os].filter(Boolean).join(' · ') || ua.slice(0, 60);
	}
</script>

<div class="grid gap-5 xl:grid-cols-2">
	<section class="card p-6" aria-labelledby="acc-profile">
		<h2 id="acc-profile" class="font-display text-base font-semibold">{m.account_profile()}</h2>
		<dl class="mt-4 grid grid-cols-[auto_1fr] gap-x-6 gap-y-2.5 text-sm">
			<dt class="text-ink-muted">{m.field_username()}</dt>
			<dd class="font-medium">{session.user?.username}</dd>
			<dt class="text-ink-muted">{m.field_display_name()}</dt>
			<dd>{session.user?.displayName || '–'}</dd>
			<dt class="text-ink-muted">{m.field_role()}</dt>
			<dd>{roleLabel(session.user?.role ?? '')}</dd>
		</dl>
		<div class="mt-5 flex flex-wrap items-center gap-3 border-t border-line-soft pt-4">
			<p class="flex-1 text-sm text-ink-muted">
				{session.me?.mfa?.enabled ? m.account_mfa_on() : m.account_mfa_off()}
			</p>
			<a href="/account/security" class="btn btn-secondary btn-sm">
				<ShieldCheck class="size-3.5" aria-hidden="true" />{m.user_menu_security()}
			</a>
		</div>
	</section>

	<section class="card p-6" aria-labelledby="password">
		<h2 id="password" class="scroll-mt-24 font-display text-base font-semibold">
			{m.account_change_password()}
		</h2>
		<p class="mt-1 text-sm text-ink-muted">{m.account_change_password_hint()}</p>
		<form class="mt-4 flex flex-col gap-4" onsubmit={changePassword} novalidate>
			{#if pwFailure}<Notice kind="error">{pwFailure}</Notice>{/if}
			<input
				type="text"
				class="hidden"
				autocomplete="username"
				value={session.user?.username}
				readonly
			/>
			<Field
				label={m.account_current_password()}
				type="password"
				autocomplete="current-password"
				bind:value={current}
				required
			/>
			<Field
				label={m.users_new_password()}
				hint={m.password_rule({ min: MIN_PASSWORD_LENGTH })}
				error={tooShort ? m.password_too_short({ min: MIN_PASSWORD_LENGTH }) : undefined}
				type="password"
				autocomplete="new-password"
				bind:value={next}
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
			<div>
				<button
					type="submit"
					class="btn btn-primary"
					disabled={saving || !current || next.length < MIN_PASSWORD_LENGTH || next !== repeat}
				>
					{m.account_change_password_submit()}
				</button>
			</div>
		</form>
	</section>

	<section class="card overflow-hidden xl:col-span-2" aria-labelledby="sessions">
		<div class="px-6 pt-5 pb-2">
			<h2 id="sessions" class="scroll-mt-24 font-display text-base font-semibold">
				{m.account_sessions()}
			</h2>
			<p class="mt-1 text-sm text-ink-muted">{m.account_sessions_hint()}</p>
		</div>
		{#if sessionsFailure}
			<div class="px-6 pb-5"><Notice kind="error">{sessionsFailure}</Notice></div>
		{:else if !sessions}
			<div class="px-6 pb-5"><Spinner label={m.common_loading()} /></div>
		{:else}
			<div class="overflow-x-auto">
				<table class="data-table min-w-[720px]">
					<thead>
						<tr>
							<th scope="col">{m.account_col_device()}</th>
							<th scope="col">{m.account_col_ip()}</th>
							<th scope="col">{m.account_col_last_seen()}</th>
							<th scope="col">{m.account_col_expires()}</th>
							<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
						</tr>
					</thead>
					<tbody>
						{#each sessions as s (s.id)}
							<tr>
								<td>
									<span class="flex items-center gap-2">
										<Monitor class="size-4 text-ink-faint" aria-hidden="true" />
										<span title={s.userAgent}>{describeAgent(s.userAgent)}</span>
										{#if s.current}
											<span
												class="rounded-full bg-select px-2 py-0.5 text-[11px] font-semibold text-brand-blue"
											>
												{m.account_this_session()}
											</span>
										{/if}
									</span>
								</td>
								<td class="font-mono text-[13px]">{s.ip || '–'}</td>
								<td title={formatDateTime(s.lastSeenAt)}>{formatRelative(s.lastSeenAt)}</td>
								<td>{formatDateTime(s.expiresAt)}</td>
								<td class="text-right">
									{#if !s.current}
										<button
											type="button"
											class="btn btn-secondary btn-sm"
											onclick={() => revoke(s)}
										>
											{m.account_revoke()}
										</button>
									{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</section>
</div>
