<script lang="ts">
	import { IGNORE_MANAGERS, secretField } from '#lib/autofill.ts';
	import { ChevronDown, MailCheck, Send } from '@lucide/svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '../api/schema';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/** Server setting (0.4.3): SMTP server and sender of the system mail. */
	type Settings = components['schemas']['SystemEmailSettings'];
	type Tls = components['schemas']['SystemEmailTls'];
	type SecretMode = 'keep' | 'replace' | 'clear';

	const uid = $props.id();

	let data = $state<Settings | undefined>();
	let failure = $state('');
	let busy = $state(false);
	let testing = $state(false);
	let tried = $state(false);
	let myEmail = $state<string | undefined>();
	let testResult = $state<{ ok: boolean; text: string } | undefined>();

	let host = $state('');
	let tls = $state<Tls>('starttls');
	let port = $state('');
	let username = $state('');
	let password = $state('');
	let pwMode = $state<SecretMode>('replace');
	let from = $state('');
	let replyTo = $state('');

	function fill(d: Settings) {
		host = d.host ?? '';
		tls = d.tls;
		port = d.port ? String(d.port) : '';
		username = d.username ?? '';
		password = '';
		pwMode = d.passwordSet ? 'keep' : 'replace';
		from = d.from ?? '';
		replyTo = d.replyTo ?? '';
		tried = false;
	}

	async function load() {
		try {
			const [d, prof] = await Promise.all([
				call(api.GET('/settings/system-email')),
				call(api.GET('/auth/me/profile'))
			]);
			data = d;
			myEmail = prof.user.email || prof.user.pendingEmail || undefined;
			fill(d);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	const stored = $derived(!!data?.host);
	const defaultPort = $derived(tls === 'tls' ? 465 : tls === 'starttls' ? 587 : 25);
	const isEmail = (v: string) => /^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/.test(v);
	const addrOf = (v: string) => /<([^<>]+)>\s*$/.exec(v)?.[1]?.trim() ?? v.trim();
	const isLocal = (h: string) => /^(localhost|127(\.\d{1,3}){3}|::1)$/i.test(h.trim());
	const hasPassword = $derived(
		pwMode === 'keep' || (pwMode === 'replace' && password.trim() !== '')
	);

	const errors = $derived.by(() => {
		const e: Record<string, string> = {};
		const h = host.trim();
		if (!h) e.host = m.mail_err_host_required();
		else if (/[\s/@]/.test(h) || (h.includes(':') && !/^[0-9a-f:]+$/i.test(h)))
			e.host = m.mail_err_host();
		if (port.trim()) {
			const n = Number(port);
			if (!Number.isInteger(n) || n < 1 || n > 65535) e.port = m.notify_invalid_port();
		}
		if (!from.trim()) e.from = m.mail_err_from_required();
		else if (!isEmail(addrOf(from))) e.from = m.mail_err_from();
		if (replyTo.trim() && !isEmail(replyTo.trim())) e.replyTo = m.mail_err_reply_to();
		if (username.trim() && !hasPassword) e.password = m.mail_err_password();
		if (username.trim() && tls === 'none' && h && !isLocal(h)) e.tls = m.mail_err_plain_auth();
		return e;
	});
	const valid = $derived(Object.keys(errors).length === 0);
	const show = (k: string) => (tried || k === 'port' || k === 'tls' ? errors[k] : undefined);

	const dirty = $derived(
		!data ||
			host.trim() !== (data.host ?? '') ||
			tls !== data.tls ||
			(port.trim() ? Number(port) : 0) !== (data.port ?? 0) ||
			username.trim() !== (data.username ?? '') ||
			from.trim() !== (data.from ?? '') ||
			replyTo.trim() !== (data.replyTo ?? '') ||
			pwMode === 'clear' ||
			(pwMode === 'replace' && password !== '')
	);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		tried = true;
		if (!valid) return;
		busy = true;
		testResult = undefined;
		try {
			data = await call(
				api.PUT('/settings/system-email', {
					body: {
						host: host.trim(),
						tls,
						port: port.trim() ? Number(port) : undefined,
						username: username.trim() || undefined,
						password: pwMode === 'replace' && password ? password : undefined,
						clearPassword: pwMode === 'clear' || undefined,
						from: from.trim(),
						replyTo: replyTo.trim() || undefined
					}
				})
			);
			fill(data);
			toasts.success(m.mail_saved());
		} catch (err) {
			toasts.error(m.prof_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function remove() {
		if (!confirm(m.mail_remove_confirm())) return;
		busy = true;
		testResult = undefined;
		try {
			await call(api.DELETE('/settings/system-email'));
			data = await call(api.GET('/settings/system-email'));
			fill(data);
			toasts.success(m.mail_removed());
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function test() {
		testing = true;
		testResult = undefined;
		try {
			await call(api.POST('/settings/system-email/test'));
			testResult = { ok: true, text: m.mail_test_ok({ email: myEmail ?? '' }) };
		} catch (err) {
			testResult = { ok: false, text: errorMessage(err) };
		} finally {
			testing = false;
		}
	}
</script>

{#if !data}
	{#if failure}
		<Notice kind="error">{failure}</Notice>
	{:else}
		<div class="p-6"><Spinner label={m.common_loading()} /></div>
	{/if}
{:else}
	<div class="grid items-start gap-4 @main-lg:grid-cols-[minmax(0,1.6fr)_minmax(300px,1fr)]">
		<form class="flex min-w-0 flex-col gap-4" onsubmit={save} novalidate>
			<section
				class="flex flex-col gap-4 rounded-xl border border-line bg-card p-5"
				aria-labelledby="{uid}-title"
			>
				<div class="flex items-start justify-between gap-4">
					<div>
						<h2 id="{uid}-title" class="font-display text-base font-bold">{m.mail_smtp_title()}</h2>
						<p class="mt-1 text-[13px] text-ink-muted">{m.mail_smtp_text()}</p>
					</div>
					{#if data.configured}
						<span class="mail-badge bg-chip-ok text-success-ink">
							<span class="size-1.5 rounded-full bg-dot-ok" aria-hidden="true"></span>
							{m.prof_sys_on()}
						</span>
					{:else}
						<span class="mail-badge bg-chip-neutral text-ink-muted">
							<span class="size-1.5 rounded-full bg-dot-neutral" aria-hidden="true"></span>
							{m.prof_sys_off()}
						</span>
					{/if}
				</div>
				<div class="grid grid-cols-1 gap-x-4 gap-y-3.5 md:grid-cols-2">
					<div class="flex flex-col gap-1.5 md:col-span-2">
						<label for="{uid}-host" class="text-xs font-semibold text-ink-muted">
							{m.notify_f_smtp_host()}
						</label>
						<input
							id="{uid}-host"
							class="input font-mono text-[13px]"
							bind:value={host}
							placeholder="smtp.example.com"
							autocomplete="off"
							{...IGNORE_MANAGERS}
							disabled={busy}
							aria-invalid={show('host') ? 'true' : undefined}
							aria-describedby={show('host') ? `${uid}-host-err` : undefined}
						/>
						{#if show('host')}
							<span id="{uid}-host-err" class="text-xs font-medium text-danger-ink">
								{show('host')}
							</span>
						{/if}
					</div>
					<div class="flex flex-col gap-1.5">
						<label for="{uid}-tls" class="text-xs font-semibold text-ink-muted">
							{m.notify_f_tls()}
						</label>
						<span class="relative">
							<select
								id="{uid}-tls"
								class="input appearance-none pr-9"
								bind:value={tls}
								disabled={busy}
								aria-invalid={show('tls') ? 'true' : undefined}
								aria-describedby="{uid}-tls-hint"
							>
								<option value="tls">{m.notify_f_tls_tls()}</option>
								<option value="starttls">{m.notify_f_tls_starttls()}</option>
								<option value="none">{m.mail_tls_none()}</option>
							</select>
							<ChevronDown
								class="pointer-events-none absolute top-1/2 right-3 size-4 -translate-y-1/2 text-ink-muted"
								aria-hidden="true"
							/>
						</span>
						{#if show('tls')}
							<span id="{uid}-tls-hint" class="text-xs font-medium text-danger-ink">
								{show('tls')}
							</span>
						{:else}
							<span id="{uid}-tls-hint" class="text-xs text-ink-muted">{m.mail_tls_hint()}</span>
						{/if}
					</div>
					<div class="flex flex-col gap-1.5">
						<label for="{uid}-port" class="text-xs font-semibold text-ink-muted">
							{m.notify_f_port()} <span class="font-normal">({m.notify_optional()})</span>
						</label>
						<input
							id="{uid}-port"
							class="input"
							inputmode="numeric"
							bind:value={port}
							placeholder={String(defaultPort)}
							disabled={busy}
							aria-invalid={show('port') ? 'true' : undefined}
							aria-describedby="{uid}-port-hint"
						/>
						{#if show('port')}
							<span id="{uid}-port-hint" class="text-xs font-medium text-danger-ink">
								{show('port')}
							</span>
						{:else}
							<span id="{uid}-port-hint" class="text-xs text-ink-muted">
								{m.mail_port_hint({ port: defaultPort })}
							</span>
						{/if}
					</div>
					<div class="flex flex-col gap-1.5">
						<label for="{uid}-user" class="text-xs font-semibold text-ink-muted">
							{m.notify_f_username()} <span class="font-normal">({m.notify_optional()})</span>
						</label>
						<input
							id="{uid}-user"
							class="input"
							bind:value={username}
							autocomplete="off"
							{...IGNORE_MANAGERS}
							disabled={busy}
							aria-describedby="{uid}-user-hint"
						/>
						<span id="{uid}-user-hint" class="text-xs text-ink-muted">
							{m.mail_username_hint()}
						</span>
					</div>
					<div class="flex flex-col gap-1.5">
						<label
							for="{uid}-pw"
							class="flex items-center gap-2 text-xs font-semibold text-ink-muted"
						>
							{m.notify_f_password()}
							{#if data.passwordSet}
								<span
									class="rounded-full px-2 py-px text-[11px] font-semibold {pwMode === 'clear'
										? 'bg-chip-warn text-warning-ink'
										: 'bg-chip-ok text-success-ink'}"
								>
									{pwMode === 'clear' ? m.notify_secret_cleared() : m.notify_secret_set()}
								</span>
							{/if}
						</label>
						{#if data.passwordSet && pwMode !== 'replace'}
							<div class="flex min-h-10 flex-wrap items-center gap-2" id="{uid}-pw">
								<button
									type="button"
									class="btn btn-secondary btn-sm"
									disabled={busy}
									onclick={() => (pwMode = 'replace')}
								>
									{m.notify_secret_replace()}
								</button>
								{#if pwMode === 'clear'}
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										onclick={() => (pwMode = 'keep')}
									>
										{m.notify_secret_keep()}
									</button>
								{:else}
									<button
										type="button"
										class="btn btn-ghost btn-sm text-danger-ink"
										disabled={busy}
										onclick={() => (pwMode = 'clear')}
									>
										{m.notify_secret_clear()}
									</button>
								{/if}
							</div>
						{:else}
							<div class="flex items-center gap-2">
								<input
									id="{uid}-pw"
									class="input font-mono text-[13px]"
									bind:value={password}
									disabled={busy}
									aria-invalid={show('password') ? 'true' : undefined}
									aria-describedby={show('password') ? `${uid}-pw-err` : undefined}
									{...secretField('smtp-auth-secret')}
								/>
								{#if data.passwordSet}
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										onclick={() => {
											pwMode = 'keep';
											password = '';
										}}
									>
										{m.common_cancel()}
									</button>
								{/if}
							</div>
						{/if}
						{#if show('password')}
							<span id="{uid}-pw-err" class="text-xs font-medium text-danger-ink">
								{show('password')}
							</span>
						{:else if data.passwordSet && pwMode !== 'replace'}
							<span class="text-xs text-ink-muted">
								{pwMode === 'clear' ? m.notify_secret_will_clear() : m.notify_secret_kept()}
							</span>
						{:else}
							<span class="text-xs text-ink-muted">{m.mail_password_hint()}</span>
						{/if}
					</div>
					<div class="flex flex-col gap-1.5">
						<label for="{uid}-from" class="text-xs font-semibold text-ink-muted">
							{m.notify_f_from()}
						</label>
						<input
							id="{uid}-from"
							class="input"
							bind:value={from}
							placeholder="CON10ER <hello@example.com>"
							autocomplete="off"
							disabled={busy}
							aria-invalid={show('from') ? 'true' : undefined}
							aria-describedby="{uid}-from-hint"
						/>
						{#if show('from')}
							<span id="{uid}-from-hint" class="text-xs font-medium text-danger-ink">
								{show('from')}
							</span>
						{:else}
							<span id="{uid}-from-hint" class="text-xs text-ink-muted">{m.mail_from_hint()}</span>
						{/if}
					</div>
					<div class="flex flex-col gap-1.5">
						<label for="{uid}-reply" class="text-xs font-semibold text-ink-muted">
							{m.mail_reply_to()} <span class="font-normal">({m.notify_optional()})</span>
						</label>
						<input
							id="{uid}-reply"
							class="input"
							type="email"
							bind:value={replyTo}
							placeholder="support@example.com"
							autocomplete="off"
							{...IGNORE_MANAGERS}
							disabled={busy}
							aria-invalid={show('replyTo') ? 'true' : undefined}
							aria-describedby="{uid}-reply-hint"
						/>
						{#if show('replyTo')}
							<span id="{uid}-reply-hint" class="text-xs font-medium text-danger-ink">
								{show('replyTo')}
							</span>
						{:else}
							<span id="{uid}-reply-hint" class="text-xs text-ink-muted">
								{m.mail_reply_to_hint()}
							</span>
						{/if}
					</div>
				</div>
			</section>
			<div class="flex flex-wrap items-center justify-end gap-2.5">
				{#if stored}
					<button
						type="button"
						class="btn btn-ghost mr-auto text-[13px] text-danger-ink"
						disabled={busy}
						onclick={remove}
					>
						{m.mail_remove()}
					</button>
				{/if}
				{#if tried && !valid}
					<span class="text-xs font-medium text-danger-ink">{m.mail_fix_errors()}</span>
				{/if}
				<button
					type="submit"
					class="btn btn-primary shrink-0 text-[13px]"
					disabled={busy || !dirty}
				>
					{#if busy}<Spinner />{/if}
					{m.common_save()}
				</button>
			</div>
		</form>

		<div class="flex flex-col gap-4">
			<section
				class="flex flex-col gap-3 rounded-xl border border-line bg-card p-5"
				aria-labelledby="{uid}-what"
			>
				<h2 id="{uid}-what" class="flex items-center gap-2 font-display text-base font-bold">
					<MailCheck class="size-4 text-ink-faint" aria-hidden="true" />{m.mail_what_title()}
				</h2>
				<p class="text-[13px] text-ink-muted">{m.prof_sys_hint()}</p>
				<ul class="flex list-disc flex-col gap-1 pl-5 text-[13px]">
					<li>{m.mail_use_confirm()}</li>
					<li>{m.mail_use_reset()}</li>
					<li>{m.mail_use_security()}</li>
					<li>{m.mail_use_personal()}</li>
					<li>{m.mail_use_channels()}</li>
				</ul>
			</section>
			<section
				class="flex flex-col gap-3 rounded-xl border border-line bg-card p-5"
				aria-labelledby="{uid}-test"
			>
				<h2 id="{uid}-test" class="font-display text-base font-bold">{m.mail_test_title()}</h2>
				{#if !myEmail}
					<Notice kind="info">
						{m.mail_test_no_email()}
						<a
							href="/settings/profile#acc-email"
							class="font-semibold text-brand-blue hover:underline"
						>
							{m.mail_test_no_email_link()}
						</a>
					</Notice>
				{:else}
					<p class="text-[13px] text-ink-muted">
						{m.mail_test_text()} <b class="font-semibold break-all text-ink">{myEmail}</b>
					</p>
				{/if}
				{#if data.configured && dirty && stored}
					<p class="text-xs text-warning-ink">{m.mail_test_unsaved()}</p>
				{:else if !data.configured}
					<p class="text-xs text-ink-muted">{m.mail_test_need_config()}</p>
				{/if}
				<div>
					<button
						type="button"
						class="btn btn-secondary text-[13px]"
						disabled={testing || busy || !data.configured || !myEmail}
						onclick={test}
					>
						{#if testing}<Spinner />{:else}<Send class="size-4" aria-hidden="true" />{/if}
						{m.prof_sys_test()}
					</button>
				</div>
				{#if testResult}
					<div aria-live="polite">
						<Notice kind={testResult.ok ? 'success' : 'error'}>
							{#if !testResult.ok}<b class="block">{m.prof_sys_test_failed()}</b>{/if}
							<span class="break-words">{testResult.text}</span>
						</Notice>
					</div>
				{/if}
			</section>
		</div>
	</div>
{/if}

<style>
	.mail-badge {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 4px 10px;
		border-radius: 999px;
		font-size: 11px;
		font-weight: 700;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		white-space: nowrap;
	}
</style>
