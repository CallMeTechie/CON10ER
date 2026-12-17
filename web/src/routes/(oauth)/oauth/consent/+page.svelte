<script lang="ts">
	import { ExternalLink, Plug, ShieldCheck, TriangleAlert } from '@lucide/svelte';
	import { page } from '$app/state';
	import Field from '#lib/components/Field.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type OAuthApproveRequest,
		type OAuthConsentRequest,
		type User
	} from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	type ConsentRequest = OAuthConsentRequest;

	const errorCode = $derived(page.url.searchParams.get('error'));
	const requestId = $derived(page.url.searchParams.get('request') ?? '');

	let req = $state<ConsentRequest | undefined>();
	let failure = $state('');
	let busy = $state(false);
	let leaving = $state('');
	/** Chosen service account id, or 'new'. */
	let choice = $state('');
	let newName = $state('');
	let nameError = $state<string | undefined>();

	const errorTexts: Record<string, () => string> = {
		invalid_client_id: m.oauth_error_invalid_client_id,
		client_unreachable: m.oauth_error_client_unreachable,
		client_invalid: m.oauth_error_client_invalid,
		invalid_redirect_uri: m.oauth_error_invalid_redirect_uri,
		invalid_request: m.oauth_error_invalid_request,
		rate_limited: m.oauth_error_rate_limited
	};

	function suggestName(host: string): string {
		const base = host
			.replace(/:\d+$/, '')
			.toLowerCase()
			.replace(/[^a-z0-9._-]+/g, '-')
			.replace(/\./g, '-')
			.slice(0, 48);
		return base || 'mcp-client';
	}

	async function load(id: string) {
		try {
			const r = await call(
				api.GET('/oauth/requests/{requestId}', { params: { path: { requestId: id } } })
			);
			req = r;
			choice = 'auto';
			newName = suggestName(r.client.host);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		if (!errorCode && requestId) void load(requestId);
	});

	async function decide(allow: boolean) {
		if (!req || busy) return;
		let body: OAuthApproveRequest = {};
		if (allow && choice !== 'auto') {
			if (choice === 'new') {
				if (!newName.trim()) {
					nameError = m.oauth_name_required();
					return;
				}
				body = { newServiceAccountName: newName.trim() };
			} else body = { serviceAccountId: choice };
		}
		nameError = undefined;
		busy = true;
		try {
			const path = { params: { path: { requestId: req.id } } };
			const res = allow
				? await call(api.POST('/oauth/requests/{requestId}/approve', { ...path, body }))
				: await call(api.POST('/oauth/requests/{requestId}/deny', path));
			leaving = req.redirectHost;
			// A navigation, not a form post: CSP form-action stays 'self'.
			window.location.assign(res.redirectUrl);
		} catch (err) {
			failure = errorMessage(err);
			busy = false;
		}
	}

	const canAllow = $derived(
		!!req && req.canConsent && req.assistantEnabled && !session.mfaSetupRequired
	);
	const accounts = $derived<User[]>(req?.serviceAccounts ?? []);
</script>

{#if errorCode}
	<div class="flex flex-col gap-4" data-testid="oauth-error">
		<h1 class="flex items-center gap-2 font-display text-xl font-bold">
			<TriangleAlert class="size-5 text-danger-ink" aria-hidden="true" />{m.oauth_error_title()}
		</h1>
		<Notice kind="error">{(errorTexts[errorCode] ?? m.oauth_error_server_error)()}</Notice>
		<p class="text-sm text-ink-muted">{m.oauth_error_restart()}</p>
		<a href="/" class="btn btn-secondary self-start">{m.oauth_back_home()}</a>
	</div>
{:else if leaving}
	<Spinner label={m.oauth_redirecting({ host: leaving })} />
{:else if !req}
	{#if failure}
		<div class="flex flex-col gap-4">
			<h1 class="font-display text-xl font-bold">{m.oauth_error_title()}</h1>
			<Notice kind="error">{failure}</Notice>
			<a href="/" class="btn btn-secondary self-start">{m.oauth_back_home()}</a>
		</div>
	{:else}
		<Spinner label={m.common_loading()} />
	{/if}
{:else}
	<div class="flex flex-col gap-6" data-testid="oauth-consent">
		<div class="flex items-start gap-4">
			{#if req.client.logo}
				<img
					src={req.client.logo}
					alt=""
					class="size-14 shrink-0 rounded-xl border border-line bg-card object-contain p-1.5"
				/>
			{:else}
				<span
					class="flex size-14 shrink-0 items-center justify-center rounded-xl border border-line bg-page"
					aria-hidden="true"
				>
					<Plug class="size-6 text-ink-muted" />
				</span>
			{/if}
			<div class="min-w-0">
				<h1 class="font-display text-xl leading-snug font-bold">
					{m.oauth_heading({ client: req.client.name })}
				</h1>
				<p class="mt-1 text-sm">
					{m.oauth_from_host()}&#32;<strong class="font-mono text-[13px]">{req.client.host}</strong>
				</p>
				<p class="mt-1 text-xs text-ink-faint">
					{m.oauth_self_asserted()}
					{#if req.client.uri}
						<a
							href={req.client.uri}
							target="_blank"
							rel="noopener noreferrer"
							class="inline-flex items-center gap-1 text-brand-blue hover:underline"
						>
							{m.oauth_client_site()}<ExternalLink class="size-3" aria-hidden="true" />
						</a>
					{/if}
				</p>
			</div>
		</div>

		<div class="rounded-lg border border-line-strong bg-page px-4 py-3">
			<p class="text-xs font-semibold text-ink-muted">{m.oauth_redirect_label()}</p>
			<p class="mt-0.5 font-mono text-base font-bold break-all" data-testid="oauth-redirect-host">
				{req.redirectHost}
			</p>
		</div>
		{#if req.loopbackOnly}
			<Notice kind="warning" title={m.oauth_loopback_title()}>{m.oauth_loopback_text()}</Notice>
		{/if}
		{#if !req.assistantEnabled}
			<Notice kind="error" title={m.oauth_killswitch_title()}>{m.oauth_killswitch_text()}</Notice>
		{:else if !req.canConsent}
			<Notice kind="error" title={m.oauth_no_permission_title()}>
				{session.mfaSetupRequired ? m.oauth_mfa_text() : m.oauth_no_permission_text()}
			</Notice>
		{/if}

		<section aria-labelledby="oauth-what">
			<h2 id="oauth-what" class="flex items-center gap-1.5 text-sm font-bold">
				<ShieldCheck class="size-4 text-brand-blue" aria-hidden="true" />{m.oauth_what_title()}
			</h2>
			<ul
				class="mt-2 flex list-disc flex-col gap-1.5 pl-5 text-[13px] leading-[1.55] text-ink-muted"
			>
				<li class="text-ink" data-testid="oauth-rights">
					<strong>{m.oauth_rights_label()}:</strong>
					{req.access === 'read'
						? m.oauth_rights_read()
						: m.oauth_rights_propose()}{#if req.tenantName}{' · '}{m.oauth_what_tenant({
							tenant: req.tenantName
						})}{/if}
				</li>
				<li>
					{m.oauth_what_expiry({ minutes: req.accessTokenMinutes, days: req.refreshDays })}
				</li>
				<li>{m.oauth_what_revoke()}</li>
			</ul>
		</section>

		{#if canAllow}
			<details class="rounded-lg border border-line px-3 py-2" data-testid="oauth-advanced">
				<summary class="cursor-pointer text-[13px] font-semibold text-ink-muted">
					{m.oauth_advanced()}
				</summary>
				<fieldset class="mt-3 flex flex-col gap-2">
					<legend class="mb-2 text-sm font-bold">{m.oauth_account_legend()}</legend>
					<label
						class="flex cursor-pointer items-center gap-3 rounded-lg border px-3 py-2.5 {choice ===
						'auto'
							? 'border-brand-blue bg-select'
							: 'border-line hover:border-line-strong'}"
					>
						<input
							type="radio"
							name="oauth-account"
							value="auto"
							bind:group={choice}
							class="size-4 accent-brand-blue"
						/>
						<span class="text-[13px] font-semibold">
							{m.oauth_account_auto({ name: req.autoAccount })}
						</span>
					</label>
					{#each accounts as u (u.id)}
						<label
							class="flex cursor-pointer items-center gap-3 rounded-lg border px-3 py-2.5 {choice ===
							u.id
								? 'border-brand-blue bg-select'
								: 'border-line hover:border-line-strong'}"
						>
							<input
								type="radio"
								name="oauth-account"
								value={u.id}
								bind:group={choice}
								class="size-4 accent-brand-blue"
							/>
							<span class="min-w-0 flex-1">
								<span class="block font-mono text-[13px] font-semibold">{u.username}</span>
								{#if u.displayName && u.displayName !== u.username}
									<span class="block text-xs text-ink-muted">{u.displayName}</span>
								{/if}
							</span>
							<span class="text-xs text-ink-muted">{m.oauth_account_role()}</span>
						</label>
					{/each}
					<label
						class="flex cursor-pointer items-center gap-3 rounded-lg border px-3 py-2.5 {choice ===
						'new'
							? 'border-brand-blue bg-select'
							: 'border-line hover:border-line-strong'}"
					>
						<input
							type="radio"
							name="oauth-account"
							value="new"
							bind:group={choice}
							class="size-4 accent-brand-blue"
						/>
						<span class="text-[13px] font-semibold">{m.oauth_account_new()}</span>
					</label>
					{#if choice === 'new'}
						<div class="pl-7">
							<Field
								label={m.oauth_account_new_name()}
								bind:value={newName}
								hint={m.oauth_account_new_hint()}
								error={nameError}
								autocomplete="off"
								maxlength={64}
							/>
						</div>
					{/if}
				</fieldset>
			</details>
		{/if}

		{#if failure}<Notice kind="error" title={m.oauth_failed()}>{failure}</Notice>{/if}

		<div class="flex flex-col gap-3 border-t border-line pt-5 sm:flex-row sm:items-center">
			<p class="text-xs text-ink-muted sm:flex-1">
				{m.oauth_signed_in_as({ name: req.signedInAs })} ·
				<time datetime={req.expiresAt} title={formatDateTime(req.expiresAt)}>
					{m.oauth_expires({ when: formatRelative(req.expiresAt) })}
				</time>
			</p>
			<button type="button" class="btn btn-secondary" disabled={busy} onclick={() => decide(false)}>
				{m.oauth_deny()}
			</button>
			{#if canAllow}
				<button
					type="button"
					class="btn btn-primary"
					disabled={busy}
					onclick={() => decide(true)}
					data-testid="oauth-allow"
				>
					{m.oauth_allow()}
				</button>
			{/if}
		</div>
	</div>
{/if}
