<script lang="ts">
	import {
		BellRing,
		Check,
		Clock,
		ImageUp,
		Lock,
		Mail,
		Monitor,
		RefreshCw,
		Trash2
	} from '@lucide/svelte';
	import Field from './Field.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import Toggle from './Toggle.svelte';
	import UserAvatar from './UserAvatar.svelte';
	import { api, call, errorMessage, type Session } from '#lib/api/client.ts';
	import type { components } from '../api/schema';
	import { MIN_PASSWORD_LENGTH } from '#lib/passwords.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import {
		formatDate,
		formatDateTime,
		formatRelative,
		getLocale,
		m,
		roleLabel,
		setLocale
	} from '#lib/i18n.ts';
	import { withStepUp, StepUpCancelled } from '#lib/stepup.svelte.ts';

	type Profile = components['schemas']['Profile'];

	/**
	 * Part of the personal settings this panel shows (0.6.0: one page each under
	 * Einstellungen › Persönlich).
	 */
	let {
		part = 'profile'
	}: { part?: 'profile' | 'appearance' | 'security' | 'notifications' | 'sessions' } = $props();
	type Prefs = components['schemas']['NotificationPrefs'];

	let profile = $state<Profile | undefined>();
	let loadFailure = $state('');

	// Profile form.
	let displayName = $state('');
	let locale = $state<'' | 'de' | 'en'>('');
	let timezone = $state('');
	let savingProfile = $state(false);
	let profileFailure = $state('');

	// E-mail.
	let newEmail = $state('');
	let emailPassword = $state('');
	let emailBusy = $state(false);
	let emailFailure = $state('');
	let changingEmail = $state(false);

	// Avatar.
	let fileInput: HTMLInputElement | undefined = $state();
	let avatarBusy = $state(false);
	let avatarFailure = $state('');

	// Password.
	let current = $state('');
	let next = $state('');
	let repeat = $state('');
	let saving = $state(false);
	let pwFailure = $state('');

	let sessions = $state<Session[] | undefined>();
	let sessionsFailure = $state('');

	const tooShort = $derived(next.length > 0 && next.length < MIN_PASSWORD_LENGTH);
	const mismatch = $derived(repeat.length > 0 && repeat !== next);
	const user = $derived(profile?.user);
	const verified = $derived(!!user?.email && !!user?.emailVerified);
	const canMail = $derived(!!profile?.mailAvailable && verified);
	const zones = (() => {
		try {
			return Intl.supportedValuesOf('timeZone');
		} catch {
			return ['UTC', 'Europe/Berlin'];
		}
	})();
	const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone;

	function apply(p: Profile) {
		profile = p;
		displayName = p.user.displayName;
		locale = (p.user.locale ?? '') as '' | 'de' | 'en';
		timezone = p.user.timezone ?? '';
	}

	async function load() {
		try {
			apply(await call(api.GET('/auth/me/profile')));
			loadFailure = '';
		} catch (err) {
			loadFailure = errorMessage(err);
		}
	}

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
		void load();
		void loadSessions();
	});

	async function saveProfile(e: SubmitEvent) {
		e.preventDefault();
		savingProfile = true;
		profileFailure = '';
		try {
			const before = profile?.user.locale ?? '';
			apply(
				await call(
					api.PATCH('/auth/me/profile', {
						body: { displayName: displayName.trim(), locale, timezone }
					})
				)
			);
			await session.refresh();
			toasts.success(m.prof_saved());
			if (locale && locale !== before && locale !== getLocale()) setLocale(locale);
		} catch (err) {
			profileFailure = errorMessage(err);
		} finally {
			savingProfile = false;
		}
	}

	async function savePrefs(change: Partial<Prefs>) {
		if (!profile) return;
		const notifications = { ...profile.notifications, ...change };
		try {
			apply(await call(api.PATCH('/auth/me/profile', { body: { notifications } })));
		} catch (err) {
			toasts.error(m.prof_save_failed(), errorMessage(err));
		}
	}

	async function changeEmail(e: SubmitEvent) {
		e.preventDefault();
		emailBusy = true;
		emailFailure = '';
		try {
			// The address is the login name: with a second factor set up, it is asked for again.
			apply(
				await withStepUp(
					() =>
						call(
							api.PUT('/auth/me/email', {
								body: {
									email: newEmail.trim(),
									currentPassword: profile?.passwordLocal ? emailPassword : undefined
								}
							})
						),
					m.email_change_stepup()
				)
			);
			await session.refresh();
			const pending = profile?.user.pendingEmail;
			if (pending)
				toasts.success(m.prof_email_sent(), m.prof_email_sent_detail({ email: pending }));
			else toasts.success(m.prof_saved());
			newEmail = emailPassword = '';
			changingEmail = false;
		} catch (err) {
			if (!(err instanceof StepUpCancelled)) emailFailure = errorMessage(err);
		} finally {
			emailBusy = false;
		}
	}

	async function resend() {
		try {
			await call(api.POST('/auth/me/email/resend'));
			toasts.success(m.prof_email_resent());
		} catch (err) {
			toasts.error(m.prof_save_failed(), errorMessage(err));
		}
	}

	async function cancelPending() {
		try {
			apply(await call(api.DELETE('/auth/me/email/pending')));
		} catch (err) {
			toasts.error(m.prof_save_failed(), errorMessage(err));
		}
	}

	// Shrinks any picture in the browser to a square of at most 512 px (centre crop)
	// and re-encodes it, so large photos work and the upload stays under the
	// server limit of 256 KB.
	async function shrinkAvatar(file: File): Promise<Blob> {
		const img = await createImageBitmap(file);
		const side = Math.min(img.width, img.height);
		const size = Math.min(512, side);
		const canvas = document.createElement('canvas');
		canvas.width = size;
		canvas.height = size;
		const ctx = canvas.getContext('2d');
		if (!ctx) throw new Error(m.prof_avatar_invalid());
		ctx.drawImage(
			img,
			(img.width - side) / 2,
			(img.height - side) / 2,
			side,
			side,
			0,
			0,
			size,
			size
		);
		img.close();
		for (const q of [0.9, 0.8, 0.65, 0.5]) {
			const blob = await new Promise<Blob | null>((res) => canvas.toBlob(res, 'image/webp', q));
			const out =
				blob && blob.type === 'image/webp'
					? blob
					: await new Promise<Blob | null>((res) => canvas.toBlob(res, 'image/jpeg', q));
			if (out && out.size <= 256 * 1024) return out;
		}
		throw new Error(m.prof_avatar_invalid());
	}

	async function uploadAvatar(e: Event) {
		const file = (e.currentTarget as HTMLInputElement).files?.[0];
		if (!file) return;
		avatarFailure = '';
		if (file.size > 20 * 1024 * 1024 || !file.type.startsWith('image/')) {
			avatarFailure = m.prof_avatar_invalid();
			if (fileInput) fileInput.value = '';
			return;
		}
		avatarBusy = true;
		try {
			const small = await shrinkAvatar(file);
			const bytes = new Uint8Array(await small.arrayBuffer());
			let bin = '';
			for (const b of bytes) bin += String.fromCharCode(b);
			apply(await call(api.PUT('/auth/me/avatar', { body: { image: btoa(bin) } })));
			await session.refresh();
		} catch (err) {
			avatarFailure =
				err instanceof Error && err.message === m.prof_avatar_invalid()
					? err.message
					: errorMessage(err);
		} finally {
			avatarBusy = false;
			if (fileInput) fileInput.value = '';
		}
	}

	async function removeAvatar() {
		avatarBusy = true;
		try {
			apply(await call(api.DELETE('/auth/me/avatar')));
			await session.refresh();
		} catch (err) {
			avatarFailure = errorMessage(err);
		} finally {
			avatarBusy = false;
		}
	}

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
			// Clears "Passwort beim ersten Anmelden ändern" (0.10.0).
			if (session.passwordChangeRequired) await session.refresh();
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

	const prefRows: { key: keyof Prefs; label: () => string; hint: () => string }[] = [
		{ key: 'approvals', label: m.prof_n_approvals, hint: m.prof_n_approvals_hint },
		{ key: 'ownRequests', label: m.prof_n_own, hint: m.prof_n_own_hint },
		{ key: 'alerts', label: m.prof_n_alerts, hint: m.prof_n_alerts_hint },
		{ key: 'certificates', label: m.prof_n_certs, hint: m.prof_n_certs_hint },
		{ key: 'supportRequests', label: m.sr06_pref, hint: m.sr06_pref_hint }
	];
</script>

{#snippet mailUnavailable()}
	{m.prof_mail_unavailable()}
	{#if session.can('settings:manage')}
		<a href="/settings/server/mail" class="font-semibold text-brand-blue hover:underline">
			{m.mail_setup_link()}
		</a>
	{/if}
{/snippet}

{#if loadFailure}
	<Notice kind="error">{loadFailure}</Notice>
{:else if !profile || !user}
	<Spinner label={m.common_loading()} />
{:else}
	<div class="flex flex-col gap-5">
		{#if part === 'appearance'}
			<section class="card p-6" aria-labelledby="acc-appearance">
				<h2 id="acc-appearance" class="font-display text-base font-semibold">
					{m.ia06_appearance_title()}
				</h2>
				<p class="mt-1 text-sm text-ink-muted">{m.ia06_appearance_hint()}</p>
				<form class="mt-4 grid content-start gap-4 sm:grid-cols-2" onsubmit={saveProfile}>
					{#if profileFailure}
						<div class="sm:col-span-2"><Notice kind="error">{profileFailure}</Notice></div>
					{/if}
					<div class="flex flex-col gap-1.5">
						<label for="prof-locale" class="text-sm font-medium">{m.prof_language()}</label>
						<select id="prof-locale" class="input" bind:value={locale}>
							<option value="">{m.prof_language_browser()}</option>
							<option value="de">Deutsch</option>
							<option value="en">English</option>
						</select>
					</div>
					<div class="flex flex-col gap-1.5">
						<label for="prof-tz" class="text-sm font-medium">{m.prof_timezone()}</label>
						<select id="prof-tz" class="input" bind:value={timezone}>
							<option value="">{m.prof_timezone_browser({ zone: browserZone })}</option>
							{#each zones as z (z)}
								<option value={z}>{z}</option>
							{/each}
						</select>
					</div>
					<div class="sm:col-span-2">
						<button type="submit" class="btn btn-primary" disabled={savingProfile}>
							{m.prof_save()}
						</button>
					</div>
				</form>
			</section>
		{/if}
		{#if part === 'profile'}
			<!-- E-mail: the login name (0.10.0) -->
			<section class="card p-6" aria-labelledby="acc-email">
				<h2
					id="acc-email"
					class="flex scroll-mt-24 items-center gap-2 font-display text-base font-semibold"
				>
					<Mail class="size-4 text-ink-faint" aria-hidden="true" />{m.email_account_title()}
				</h2>
				<p class="mt-1 text-sm text-ink-muted">{m.email_account_hint()}</p>
				<dl
					class="mt-5 grid gap-x-6 gap-y-4 border-t border-line-soft pt-5 sm:grid-cols-[180px_1fr]"
				>
					<dt class="text-sm text-ink-muted">{m.email_account_current()}</dt>
					<dd class="flex flex-wrap items-center gap-2">
						<span class="min-w-0 truncate font-semibold" class:text-ink-muted={!user.email}>
							{user.email || m.prof_email_none()}
						</span>
						{#if user.email}
							{#if verified}
								<span
									class="inline-flex items-center gap-1 rounded-full bg-chip-ok px-2 py-0.5 text-[11px] font-semibold tracking-wide text-success-ink uppercase"
								>
									<Check class="size-3" aria-hidden="true" />{m.prof_email_verified()}
								</span>
							{:else}
								<span
									class="rounded-full bg-chip-warn px-2 py-0.5 text-[11px] font-semibold tracking-wide text-warning-ink uppercase"
								>
									{m.prof_email_unverified()}
								</span>
							{/if}
							{#if !user.emailShared}
								<span class="text-sm text-ink-faint">{m.email_account_your_login()}</span>
							{/if}
						{/if}
					</dd>
					{#if user.pendingEmail}
						<dt class="text-sm text-ink-muted">{m.email_account_new()}</dt>
						<dd>
							<div
								class="flex gap-3 rounded-lg border border-status-warning/50 bg-chip-warn/60 p-4 text-sm"
								role="status"
							>
								<Clock class="mt-0.5 size-4 shrink-0 text-warning-ink" aria-hidden="true" />
								<div class="min-w-0">
									<p class="font-semibold">
										{m.email_account_pending_title({ email: user.pendingEmail })}
									</p>
									<p class="mt-1">
										{m.email_account_pending_text({
											email: user.pendingEmail,
											current: user.email || user.loginName || user.username
										})}
									</p>
									<div class="mt-3 flex flex-wrap gap-2">
										<button type="button" class="btn btn-secondary btn-sm" onclick={resend}>
											<RefreshCw class="size-3.5" aria-hidden="true" />{m.email_account_resend()}
										</button>
										<button
											type="button"
											class="btn btn-secondary btn-sm border-status-danger/60 text-danger-ink"
											onclick={cancelPending}
										>
											{m.email_account_discard()}
										</button>
									</div>
								</div>
							</div>
						</dd>
					{/if}
				</dl>
				{#if user.pendingEmail}
					<ol class="mt-5 grid gap-3 md:grid-cols-[1fr_auto_1.4fr]">
						<li class="rounded-lg border border-dot-ok/50 bg-chip-ok/60 p-4 text-sm">
							<p class="flex items-center gap-2 font-semibold">
								<Check class="size-4 text-success-ink" aria-hidden="true" />{m.email_step1()}
							</p>
							<p class="mt-1 text-ink-muted">{m.email_step1_text()}</p>
						</li>
						<li class="rounded-lg border border-status-warning/50 bg-chip-warn/60 p-4 text-sm">
							<p class="flex items-center gap-2 font-semibold">
								<span
									class="grid size-5 place-items-center rounded-full bg-chip-warn text-xs text-warning-ink"
								>
									2
								</span>{m.email_step2()}
							</p>
							<p class="mt-1 text-ink-muted">{m.email_step2_text()}</p>
						</li>
						<li class="rounded-lg border border-line p-4 text-sm">
							<p class="flex items-center gap-2 font-semibold">
								<span
									class="grid size-5 place-items-center rounded-full bg-line-soft text-xs text-ink-muted"
								>
									3
								</span>{m.email_step3()}
							</p>
							<p class="mt-1 text-ink-muted">{m.email_step3_text()}</p>
						</li>
					</ol>
				{:else if user.email && !verified && profile.mailAvailable}
					<div class="mt-3 flex flex-wrap items-center gap-3">
						<p class="flex-1 text-sm text-ink-muted">{m.prof_email_confirm_needed()}</p>
						<button type="button" class="btn btn-secondary btn-sm" onclick={resend}>
							{m.prof_email_send_link()}
						</button>
					</div>
				{/if}
				{#if !profile.mailAvailable}
					<div class="mt-3">
						<Notice kind="warning">{@render mailUnavailable()}</Notice>
					</div>
				{/if}
				{#if profile.emailManaged}
					<p class="mt-4 flex items-center gap-2 text-sm text-ink-muted">
						<Lock class="size-3.5" aria-hidden="true" />{m.prof_email_managed()}
					</p>
				{:else if changingEmail}
					<form class="mt-4 flex max-w-xl flex-col gap-4" onsubmit={changeEmail}>
						{#if emailFailure}<Notice kind="error">{emailFailure}</Notice>{/if}
						<Field
							label={m.prof_email_new()}
							type="email"
							autocomplete="email"
							spellcheck={false}
							bind:value={newEmail}
							hint={profile.mailAvailable ? m.email_account_new_hint() : undefined}
						/>
						{#if profile.passwordLocal}
							<Field
								label={m.account_current_password()}
								type="password"
								autocomplete="current-password"
								bind:value={emailPassword}
								required
							/>
						{/if}
						<div class="flex flex-wrap gap-2">
							<button
								type="submit"
								class="btn btn-primary"
								disabled={emailBusy || (profile.passwordLocal && !emailPassword)}
							>
								{newEmail.trim() ? m.prof_email_submit() : m.prof_email_remove()}
							</button>
							<button
								type="button"
								class="btn btn-ghost"
								onclick={() => {
									changingEmail = false;
									emailFailure = '';
								}}
							>
								{m.common_cancel()}
							</button>
						</div>
					</form>
				{:else if !user.pendingEmail}
					<div class="mt-4">
						<button
							type="button"
							class="btn btn-secondary btn-sm"
							onclick={() => {
								changingEmail = true;
								newEmail = user?.email ?? '';
							}}
						>
							{user.email ? m.prof_email_change() : m.prof_email_add()}
						</button>
					</div>
				{/if}
			</section>
		{/if}
		{#if part === 'profile'}
			<!-- Profile -->
			<section class="card p-6" aria-labelledby="acc-profile">
				<h2 id="acc-profile" class="font-display text-base font-semibold">{m.account_profile()}</h2>
				<p class="mt-1 text-sm text-ink-muted">{m.prof_profile_hint()}</p>
				<div class="mt-5 grid gap-6 @main-lg:grid-cols-[200px_1fr]">
					<div class="flex flex-col items-center gap-3 @main-lg:items-start">
						<UserAvatar {user} size="lg" />
						<div class="flex flex-wrap gap-2">
							<label class="btn btn-secondary btn-sm cursor-pointer" class:opacity-50={avatarBusy}>
								<ImageUp class="size-3.5" aria-hidden="true" />{m.prof_avatar_upload()}
								<input
									bind:this={fileInput}
									type="file"
									accept="image/*"
									class="sr-only"
									disabled={avatarBusy}
									onchange={uploadAvatar}
								/>
							</label>
							{#if user.avatarAt}
								<button
									type="button"
									class="btn btn-ghost btn-sm"
									disabled={avatarBusy}
									onclick={removeAvatar}
									aria-label={m.prof_avatar_remove()}
									title={m.prof_avatar_remove()}
								>
									<Trash2 class="size-3.5" aria-hidden="true" />
								</button>
							{/if}
						</div>
						<p class="text-center text-xs text-ink-faint @main-lg:text-left">
							{m.prof_avatar_hint()}
						</p>
						{#if avatarFailure}<Notice kind="error">{avatarFailure}</Notice>{/if}
					</div>
					<form class="grid content-start gap-4 sm:grid-cols-2" onsubmit={saveProfile}>
						{#if profileFailure}
							<div class="sm:col-span-2"><Notice kind="error">{profileFailure}</Notice></div>
						{/if}
						<div class="flex flex-col gap-1.5">
							<span class="text-sm font-medium">{m.email_account_login()}</span>
							<p class="input flex items-center truncate bg-line-soft text-ink-muted">
								{user.loginName || user.email || user.username}
							</p>
						</div>
						<div class="flex flex-col gap-1.5">
							<span class="text-sm font-medium">{m.field_role()}</span>
							<p class="input flex items-center bg-line-soft text-ink-muted">
								{roleLabel(user.role)}
							</p>
						</div>
						<div class="sm:col-span-2">
							<Field
								label={m.field_display_name()}
								bind:value={displayName}
								maxlength={128}
								autocomplete="name"
							/>
						</div>
						<div class="flex flex-wrap items-end gap-3 sm:col-span-2">
							<p class="min-w-0 flex-1 text-xs text-ink-faint">
								{#if user.usernameLogin && user.usernameLoginUntil && user.email}
									{m.email_account_old_username({
										name: user.username,
										date: formatDate(user.usernameLoginUntil)
									})}
								{:else if !user.email && user.authSource !== 'external'}
									{m.email_account_no_email({ name: user.username })}
								{/if}
							</p>
							<button type="submit" class="btn btn-primary" disabled={savingProfile}>
								{m.prof_save()}
							</button>
						</div>
					</form>
				</div>
			</section>
		{/if}
		{#if part === 'notifications'}
			<!-- Notifications -->
			<section class="card p-6" aria-labelledby="acc-notify">
				<h2 id="acc-notify" class="flex items-center gap-2 font-display text-base font-semibold">
					<BellRing class="size-4 text-ink-faint" aria-hidden="true" />{m.prof_notify_title()}
				</h2>
				<p class="mt-1 text-sm text-ink-muted">{m.prof_notify_hint()}</p>
				{#if !canMail}
					<div class="mt-3">
						<Notice kind="warning">
							{#if profile.mailAvailable}{m.prof_notify_need_email()}{:else}{@render mailUnavailable()}{/if}
						</Notice>
					</div>
				{/if}
				<ul class="mt-2 divide-y divide-line-soft">
					{#each prefRows as r (r.key)}
						<li class="flex items-start gap-3 py-3">
							<div class="min-w-0 flex-1">
								<p class="text-sm font-medium">{r.label()}</p>
								<p class="text-xs text-ink-faint">{r.hint()}</p>
							</div>
							<Toggle
								checked={profile.notifications[r.key] ?? true}
								label={r.label()}
								disabled={!canMail}
								onchange={(on) => savePrefs({ [r.key]: on })}
							/>
						</li>
					{/each}
					<li class="flex items-start gap-3 py-3">
						<div class="min-w-0 flex-1">
							<p class="flex items-center gap-1.5 text-sm font-medium">
								{m.prof_n_security()}
								<Lock class="size-3 text-ink-faint" aria-hidden="true" />
							</p>
							<p class="text-xs text-ink-faint">{m.prof_n_security_hint()}</p>
						</div>
						<Toggle checked={true} label={m.prof_n_security()} disabled onchange={() => {}} />
					</li>
				</ul>
			</section>
		{/if}
		{#if part === 'security'}
			<!-- Security -->
			<section class="card p-6" aria-labelledby="password">
				<h2 id="password" class="scroll-mt-24 font-display text-base font-semibold">
					{m.account_change_password()}
				</h2>
				{#if profile.passwordLocal}
					<p class="mt-1 text-sm text-ink-muted">{m.account_change_password_hint()}</p>
					<form class="mt-4 flex flex-col gap-4" onsubmit={changePassword} novalidate>
						{#if pwFailure}<Notice kind="error">{pwFailure}</Notice>{/if}
						<input
							type="text"
							class="hidden"
							autocomplete="username"
							value={user.email || user.username}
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
								disabled={saving ||
									!current ||
									next.length < MIN_PASSWORD_LENGTH ||
									next !== repeat}
							>
								{m.account_change_password_submit()}
							</button>
						</div>
					</form>
				{:else}
					<p class="mt-1 text-sm text-ink-muted">{m.prof_password_external()}</p>
				{/if}
			</section>
		{/if}
		{#if part === 'sessions'}
			<section class="card overflow-hidden" aria-labelledby="sessions">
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
		{/if}
	</div>
{/if}
