<script lang="ts">
	import {
		KeyRound,
		Pencil,
		Plus,
		RefreshCw,
		ShieldCheck,
		Smartphone,
		Trash2
	} from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PasskeyDialog from '#lib/components/PasskeyDialog.svelte';
	import RecoveryCodesView from '#lib/components/RecoveryCodesView.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import TokenCreateDialog from '#lib/components/TokenCreateDialog.svelte';
	import TokenTable from '#lib/components/TokenTable.svelte';
	import TotpDisableDialog from '#lib/components/TotpDisableDialog.svelte';
	import TotpSetupDialog from '#lib/components/TotpSetupDialog.svelte';
	import {
		api,
		call,
		errorMessage,
		type ApiToken,
		type MfaStatus,
		type WebAuthnCredential
	} from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { StepUpCancelled, withStepUp } from '#lib/stepup.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	// Second factors (Einstellungen › Persönlich › Sicherheit) or the own API tokens
	// (Meine API-Zugänge), 0.6.0; formerly the page Kontosicherheit.
	let { part = 'factors' }: { part?: 'factors' | 'tokens' } = $props();

	let status = $state<MfaStatus | undefined>();
	let statusFailure = $state('');
	let credentials = $state<WebAuthnCredential[] | undefined>();
	let credFailure = $state('');
	let tokens = $state<ApiToken[] | undefined>();
	let tokenFailure = $state('');

	let totpOpen = $state(false);
	let totpDisableOpen = $state(false);
	let passkeyOpen = $state(false);
	let renaming = $state<WebAuthnCredential | undefined>();
	let deleteCred = $state<WebAuthnCredential | undefined>();
	let deleteCredOpen = $state(false);
	let regenOpen = $state(false);
	let newCodes = $state<string[]>([]);
	let codesOpen = $state(false);
	let tokenOpen = $state(false);
	let revoking = $state<ApiToken | undefined>();
	let revokeOpen = $state(false);
	let busy = $state(false);

	const isSession = $derived(session.me?.authMethod !== 'token');
	/** Everything the user holds anywhere: a token can be restricted to these. */
	const ownPermissions = $derived([
		...new Set([
			...(session.me?.permissions ?? []),
			...Object.values(session.me?.environmentPermissions ?? {}).flat()
		])
	]);

	async function loadStatus() {
		try {
			status = await call(api.GET('/auth/mfa'));
			statusFailure = '';
		} catch (err) {
			statusFailure = errorMessage(err);
		}
	}

	async function loadCredentials() {
		try {
			credentials = (await call(api.GET('/auth/webauthn/credentials'))).sort((a, b) =>
				a.createdAt.localeCompare(b.createdAt)
			);
			credFailure = '';
		} catch (err) {
			credFailure = errorMessage(err);
		}
	}

	async function loadTokens() {
		try {
			tokens = (await call(api.GET('/auth/tokens'))).sort((a, b) =>
				b.createdAt.localeCompare(a.createdAt)
			);
			tokenFailure = '';
		} catch (err) {
			tokenFailure = errorMessage(err);
		}
	}

	/** After a change of second factors: reload and refresh the session (2FA duty). */
	async function factorsChanged() {
		await Promise.all([loadStatus(), loadCredentials(), session.refresh().catch(() => undefined)]);
	}

	$effect(() => {
		if (part === 'tokens') {
			void loadTokens();
		} else {
			void loadStatus();
			void loadCredentials();
		}
	});

	function rename(c: WebAuthnCredential) {
		renaming = c;
		passkeyOpen = true;
	}

	function addPasskey() {
		renaming = undefined;
		passkeyOpen = true;
	}

	function askDeleteCred(c: WebAuthnCredential) {
		deleteCred = c;
		deleteCredOpen = true;
	}

	async function confirmDeleteCred() {
		const c = deleteCred;
		if (!c) return;
		busy = true;
		try {
			await withStepUp(
				() =>
					call(
						api.DELETE('/auth/webauthn/credentials/{credentialId}', {
							params: { path: { credentialId: c.id } }
						})
					),
				m.passkey_delete_title({ name: c.name })
			);
			toasts.success(m.passkey_deleted({ name: c.name }));
			deleteCredOpen = false;
			await factorsChanged();
		} catch (err) {
			if (!(err instanceof StepUpCancelled))
				toasts.error(m.passkey_delete_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function regenerate() {
		busy = true;
		try {
			const res = await withStepUp(
				() => call(api.POST('/auth/mfa/recovery-codes')),
				m.recovery_regenerate()
			);
			regenOpen = false;
			newCodes = res.codes;
			codesOpen = true;
			await loadStatus();
		} catch (err) {
			if (!(err instanceof StepUpCancelled))
				toasts.error(m.recovery_regenerate_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	function askRevoke(t: ApiToken) {
		revoking = t;
		revokeOpen = true;
	}

	async function confirmRevoke() {
		const t = revoking;
		if (!t) return;
		busy = true;
		try {
			await call(api.DELETE('/auth/tokens/{tokenId}', { params: { path: { tokenId: t.id } } }));
			toasts.success(m.token_revoked());
			revokeOpen = false;
			await loadTokens();
		} catch (err) {
			toasts.error(m.token_revoke_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const verifiedText = $derived(
		status?.verifiedAt
			? m.security_verified_at({ when: formatRelative(status.verifiedAt) })
			: m.security_verified_never()
	);
</script>

<div class="flex flex-col gap-6">
	{#if !isSession}
		<Notice kind="warning">{m.security_token_session()}</Notice>
	{/if}

	{#if part === 'factors'}
		<!-- Overview -->
		<section class="card p-6" aria-labelledby="sec-overview">
			<h2 id="sec-overview" class="font-display text-base font-semibold">
				{m.security_overview()}
			</h2>
			{#if statusFailure}
				<div class="mt-4"><Notice kind="error">{statusFailure}</Notice></div>
			{:else if !status}
				<div class="mt-4"><Spinner label={m.common_loading()} /></div>
			{:else}
				{@const enabled = status.totpEnabled || status.webauthnCredentials > 0}
				{#if status.setupRequired}
					<div class="mt-4">
						<Notice kind="warning" title={m.mfa_setup_required_title()}>
							{m.security_required_setup()}
						</Notice>
					</div>
				{:else if !enabled}
					<div class="mt-4"><Notice kind="info">{m.security_recommend()}</Notice></div>
				{/if}
				<dl class="mt-4 grid gap-x-6 gap-y-3 text-sm sm:grid-cols-2 @main-lg:grid-cols-4">
					<div>
						<dt class="label-caps">{m.security_second_factor()}</dt>
						<dd class="mt-1">
							<StatusChip
								tone={enabled ? 'ok' : status.required ? 'error' : 'neutral'}
								label={enabled ? m.security_active() : m.security_inactive()}
							/>
						</dd>
					</div>
					<div>
						<dt class="label-caps">{m.security_requirement()}</dt>
						<dd class="mt-1">
							{status.required ? m.security_required_by_role() : m.security_optional()}
						</dd>
					</div>
					<div>
						<dt class="label-caps">{m.security_recovery_left()}</dt>
						<dd
							class="mt-1 {enabled && status.recoveryCodesRemaining < 3
								? 'font-semibold text-warning-ink'
								: ''}"
						>
							{enabled ? m.security_codes_count({ count: status.recoveryCodesRemaining }) : '–'}
						</dd>
					</div>
					<div>
						<dt class="label-caps">{m.security_last_verified()}</dt>
						<dd class="mt-1">
							<span title={formatDateTime(status.verifiedAt)}>{verifiedText}</span>
						</dd>
					</div>
				</dl>
			{/if}
		</section>

		<div class="grid gap-6 @main-xl:grid-cols-2">
			<!-- TOTP -->
			<section class="card flex min-w-0 flex-col p-6" aria-labelledby="sec-totp">
				<div class="flex items-start gap-3">
					<span
						class="grid size-10 shrink-0 place-items-center rounded-lg bg-select text-brand-blue"
					>
						<Smartphone class="size-5" aria-hidden="true" />
					</span>
					<div class="min-w-0 flex-1">
						<h2 id="sec-totp" class="font-display text-base font-semibold">
							{m.mfa_method_totp()}
						</h2>
						<p class="mt-1 text-sm text-ink-muted">{m.security_totp_hint()}</p>
					</div>
					{#if status}
						<StatusChip
							small
							tone={status.totpEnabled ? 'ok' : 'neutral'}
							label={status.totpEnabled ? m.security_active() : m.security_inactive()}
						/>
					{/if}
				</div>
				<div class="mt-5 flex flex-wrap gap-2">
					{#if status?.totpEnabled}
						<button
							type="button"
							class="btn btn-secondary"
							onclick={() => (totpDisableOpen = true)}
						>
							{m.totp_disable()}
						</button>
					{:else}
						<button
							type="button"
							class="btn btn-primary"
							disabled={!status || !isSession}
							onclick={() => (totpOpen = true)}
						>
							<Plus class="size-4" aria-hidden="true" />{m.security_totp_setup()}
						</button>
					{/if}
				</div>
			</section>

			<!-- Recovery codes -->
			<section class="card flex min-w-0 flex-col p-6" aria-labelledby="sec-recovery">
				<div class="flex items-start gap-3">
					<span
						class="grid size-10 shrink-0 place-items-center rounded-lg bg-select text-brand-blue"
					>
						<ShieldCheck class="size-5" aria-hidden="true" />
					</span>
					<div class="min-w-0 flex-1">
						<h2 id="sec-recovery" class="font-display text-base font-semibold">
							{m.recovery_list_label()}
						</h2>
						<p class="mt-1 text-sm text-ink-muted">{m.security_recovery_hint()}</p>
					</div>
				</div>
				{#if status && (status.totpEnabled || status.webauthnCredentials > 0)}
					<p class="mt-4 text-sm">
						{m.security_codes_count({ count: status.recoveryCodesRemaining })}
					</p>
					<div class="mt-4">
						<button type="button" class="btn btn-secondary" onclick={() => (regenOpen = true)}>
							<RefreshCw class="size-4" aria-hidden="true" />{m.recovery_regenerate()}
						</button>
					</div>
				{:else if status}
					<p class="mt-4 text-sm text-ink-muted">{m.security_recovery_after_setup()}</p>
				{/if}
			</section>
		</div>

		<!-- Passkeys -->
		<section class="card overflow-hidden" aria-labelledby="sec-keys">
			<div class="flex flex-wrap items-start justify-between gap-3 px-6 pt-5 pb-3">
				<div class="flex min-w-0 items-start gap-3">
					<span
						class="grid size-10 shrink-0 place-items-center rounded-lg bg-select text-brand-blue"
					>
						<KeyRound class="size-5" aria-hidden="true" />
					</span>
					<div>
						<h2 id="sec-keys" class="font-display text-base font-semibold">{m.security_keys()}</h2>
						<p class="mt-1 text-sm text-ink-muted">{m.security_keys_hint()}</p>
					</div>
				</div>
				<button type="button" class="btn btn-primary" disabled={!isSession} onclick={addPasskey}>
					<Plus class="size-4" aria-hidden="true" />{m.security_keys_add()}
				</button>
			</div>
			{#if credFailure}
				<div class="px-6 pb-5"><Notice kind="error">{credFailure}</Notice></div>
			{:else if !credentials}
				<div class="px-6 pb-5"><Spinner label={m.common_loading()} /></div>
			{:else}
				<div class="overflow-x-auto">
					<table class="data-table min-w-[640px]">
						<caption class="sr-only">{m.security_keys()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.passkey_name()}</th>
								<th scope="col">{m.security_col_added()}</th>
								<th scope="col">{m.security_col_last_used()}</th>
								<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
							</tr>
						</thead>
						<tbody>
							{#each credentials as c (c.id)}
								<tr>
									<td class="font-medium">{c.name}</td>
									<td class="whitespace-nowrap">{formatDateTime(c.createdAt)}</td>
									<td class="whitespace-nowrap text-ink-muted">
										{#if c.lastUsedAt}
											<time datetime={c.lastUsedAt} title={formatDateTime(c.lastUsedAt)}>
												{formatRelative(c.lastUsedAt)}
											</time>
										{:else}{m.users_never()}{/if}
									</td>
									<td class="text-right whitespace-nowrap">
										<button
											type="button"
											class="btn-ghost inline-grid size-8 place-items-center rounded-md"
											aria-label={m.passkey_rename_label({ name: c.name })}
											onclick={() => rename(c)}
										>
											<Pencil class="size-4" aria-hidden="true" />
										</button>
										<button
											type="button"
											class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
											aria-label={m.passkey_delete_label({ name: c.name })}
											onclick={() => askDeleteCred(c)}
										>
											<Trash2 class="size-4" aria-hidden="true" />
										</button>
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="4" class="py-8 text-center text-ink-muted">
										{m.security_keys_empty()}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</section>
	{:else}
		<!-- API tokens -->
		<section class="card overflow-hidden" aria-labelledby="sec-tokens">
			<div class="flex flex-wrap items-start justify-between gap-3 px-6 pt-5 pb-3">
				<div>
					<h2 id="sec-tokens" class="font-display text-base font-semibold">
						{m.security_tokens()}
					</h2>
					<p class="mt-1 text-sm text-ink-muted">{m.security_tokens_hint()}</p>
				</div>
				<button
					type="button"
					class="btn btn-primary"
					disabled={!isSession || session.mfaSetupRequired}
					onclick={() => (tokenOpen = true)}
				>
					<Plus class="size-4" aria-hidden="true" />{m.token_create()}
				</button>
			</div>
			{#if tokenFailure}
				<div class="px-6 pb-5"><Notice kind="error">{tokenFailure}</Notice></div>
			{:else if !tokens}
				<div class="px-6 pb-5"><Spinner label={m.common_loading()} /></div>
			{:else}
				<div class="overflow-x-auto">
					<TokenTable {tokens} caption={m.security_tokens()} onrevoke={askRevoke} />
				</div>
			{/if}
		</section>
	{/if}
</div>

<TotpSetupDialog bind:open={totpOpen} ondone={factorsChanged} />
<TotpDisableDialog bind:open={totpDisableOpen} ondone={factorsChanged} />
<PasskeyDialog bind:open={passkeyOpen} credential={renaming} ondone={factorsChanged} />

<ConfirmDialog
	bind:open={deleteCredOpen}
	title={m.passkey_delete_title({ name: deleteCred?.name ?? '' })}
	description={m.passkey_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	{busy}
	onconfirm={confirmDeleteCred}
/>

<ConfirmDialog
	bind:open={regenOpen}
	title={m.recovery_regenerate_title()}
	description={m.recovery_regenerate_description()}
	confirmLabel={m.recovery_regenerate()}
	{busy}
	onconfirm={regenerate}
/>

<Modal bind:open={codesOpen} title={m.recovery_new_title()} size="md">
	<RecoveryCodesView codes={newCodes} />
	{#snippet footer()}
		<button type="button" class="btn btn-primary" onclick={() => (codesOpen = false)}>
			{m.recovery_saved_close()}
		</button>
	{/snippet}
</Modal>

<TokenCreateDialog
	bind:open={tokenOpen}
	title={m.security_token_new()}
	description={m.security_token_new_description()}
	allowed={ownPermissions}
	create={(body) => call(api.POST('/auth/tokens', { body }))}
	ondone={loadTokens}
/>

<ConfirmDialog
	bind:open={revokeOpen}
	title={m.token_revoke_title({ name: revoking?.name ?? '' })}
	description={m.token_revoke_description()}
	confirmLabel={m.token_revoke()}
	danger
	{busy}
	onconfirm={confirmRevoke}
/>
