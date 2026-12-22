<script lang="ts">
	import { FlaskConical, MoreHorizontal, Network, Pencil, Plus, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import GroupMappingsDialog from './GroupMappingsDialog.svelte';
	import IdentityProviderDialog from './IdentityProviderDialog.svelte';
	import IdentityProviderTestDialog from './IdentityProviderTestDialog.svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import StatusChip from './StatusChip.svelte';
	import EditionBadge from './EditionBadge.svelte';
	import { licenseInfo } from '#lib/license.svelte.ts';
	import {
		ApiFailure,
		api,
		call,
		errorMessage,
		type AuthSettings,
		type IdentityProvider
	} from '#lib/api/client.ts';
	import { idpKindLabel } from '#lib/idp.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';

	type Policy = AuthSettings['mfaPolicy'];

	let providers = $state<IdentityProvider[] | undefined>();
	// Without the licence value sso the providers stay visible but locked.
	const ssoLocked = $derived(!licenseInfo.has('sso') || !!providers?.some((p) => p.licenseLocked));
	let failure = $state('');
	let policy = $state<Policy | undefined>();
	let savedPolicy = $state<Policy | undefined>();
	let policyBusy = $state(false);
	let policyFailure = $state('');

	let editOpen = $state(false);
	let editing = $state<IdentityProvider | undefined>();
	let mappingsOpen = $state(false);
	let testOpen = $state(false);
	let target = $state<IdentityProvider | undefined>();
	let deleteOpen = $state(false);
	let busy = $state(false);

	const policies: { value: Policy; label: () => string; hint: () => string }[] = [
		{ value: 'off', label: m.idp_policy_off, hint: m.idp_policy_off_hint },
		{ value: 'local', label: m.idp_policy_local, hint: m.idp_policy_local_hint },
		{ value: 'all', label: m.idp_policy_all, hint: m.idp_policy_all_hint }
	];

	async function load() {
		try {
			providers = await call(api.GET('/identity-providers'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	async function loadPolicy() {
		try {
			const s = await call(api.GET('/settings/auth'));
			policy = savedPolicy = s.mfaPolicy;
		} catch (err) {
			policyFailure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
		void loadPolicy();
	});

	async function savePolicy(e: SubmitEvent) {
		e.preventDefault();
		if (!policy) return;
		policyBusy = true;
		policyFailure = '';
		try {
			const s = await call(api.PUT('/settings/auth', { body: { mfaPolicy: policy } }));
			policy = savedPolicy = s.mfaPolicy;
			toasts.success(m.idp_policy_saved());
		} catch (err) {
			policyFailure =
				err instanceof ApiFailure && err.code === 'own_mfa_missing'
					? m.idp_policy_own_mfa()
					: errorMessage(err);
		} finally {
			policyBusy = false;
		}
	}

	function create() {
		editing = undefined;
		editOpen = true;
	}

	function actions(p: IdentityProvider): MenuEntry[] {
		return [
			{
				label: m.idp_action_mappings(),
				icon: Network,
				onselect: () => {
					target = p;
					mappingsOpen = true;
				}
			},
			{
				label: m.idp_action_test(),
				icon: FlaskConical,
				onselect: () => {
					target = p;
					testOpen = true;
				}
			},
			'separator',
			{
				label: m.common_delete(),
				icon: Trash2,
				danger: true,
				onselect: () => {
					target = p;
					deleteOpen = true;
				}
			}
		];
	}

	async function confirmDelete() {
		const p = target;
		if (!p) return;
		busy = true;
		try {
			await call(
				api.DELETE('/identity-providers/{providerId}', { params: { path: { providerId: p.id } } })
			);
			toasts.success(m.idp_deleted({ name: p.name }));
			deleteOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.idp_delete_failed({ name: p.name }), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	function saved(p: IdentityProvider) {
		toasts.success(m.idp_saved({ name: p.name }));
		void load();
	}
</script>

<div class="flex flex-col gap-6">
	<section class="card flex flex-col gap-4 p-5" aria-labelledby="login-policy-heading">
		<div>
			<h2 id="login-policy-heading" class="font-display text-lg font-semibold">
				{m.idp_policy_title()}
			</h2>
			<p class="mt-1 text-sm text-ink-muted">{m.idp_policy_intro()}</p>
		</div>
		{#if policyFailure}<Notice kind="error">{policyFailure}</Notice>{/if}
		{#if !policy}
			<Spinner label={m.common_loading()} />
		{:else}
			<form class="flex flex-col gap-4" onsubmit={savePolicy}>
				<fieldset class="flex flex-col gap-2">
					<legend class="sr-only">{m.idp_policy_title()}</legend>
					{#each policies as p (p.value)}
						<label
							class="flex cursor-pointer items-start gap-3 rounded-lg border px-3 py-2.5 text-sm
								{policy === p.value ? 'border-select-line bg-select' : 'border-line'}"
						>
							<input
								type="radio"
								name="mfa-policy"
								value={p.value}
								bind:group={policy}
								class="mt-0.5"
							/>
							<span>
								<span class="font-medium">{p.label()}</span>
								<span class="block text-xs text-ink-muted">{p.hint()}</span>
							</span>
						</label>
					{/each}
				</fieldset>
				<div>
					<button
						type="submit"
						class="btn btn-primary"
						disabled={policyBusy || policy === savedPolicy}
					>
						{policyBusy ? m.idp_saving() : m.common_save()}
					</button>
				</div>
			</form>
		{/if}
	</section>

	<section class="flex flex-col gap-4" aria-labelledby="login-providers-heading">
		<div class="flex flex-wrap items-center justify-between gap-3">
			<div>
				<h2
					id="login-providers-heading"
					class="flex items-center gap-2 font-display text-lg font-semibold"
				>
					{m.idp_providers_title()}
					{#if ssoLocked}<EditionBadge edition="pro" />{/if}
				</h2>
				<p class="mt-1 text-sm text-ink-muted">{m.idp_providers_intro()}</p>
			</div>
			<button type="button" class="btn btn-primary" onclick={create} disabled={ssoLocked}>
				<Plus class="size-4" aria-hidden="true" />{m.idp_create()}
			</button>
		</div>

		{#if ssoLocked}
			<Notice kind="warning">
				{m.lic_idp_locked()}
				<a href="/settings/server/license" class="font-semibold text-brand-blue underline">
					{m.lic_banner_link()}
				</a>
			</Notice>
		{/if}
		{#if failure}<Notice kind="error" title={m.idp_load_failed()}>{failure}</Notice>{/if}

		<div class="card relative overflow-x-auto">
			{#if !providers}
				<div class="p-6"><Spinner label={m.common_loading()} /></div>
			{:else}
				<table class="data-table min-w-[720px]">
					<caption class="sr-only">{m.idp_providers_title()}</caption>
					<thead>
						<tr>
							<th scope="col">{m.idp_field_name()}</th>
							<th scope="col">{m.idp_field_kind()}</th>
							<th scope="col">{m.idp_col_status()}</th>
							<th scope="col">{m.idp_col_accounts()}</th>
							<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
						</tr>
					</thead>
					<tbody>
						{#each providers as p (p.id)}
							<tr>
								<td class="font-medium">
									{p.name}
									<span class="block text-xs font-normal text-ink-faint">
										{p.kind === 'oidc' ? p.oidc?.issuer : p.ldap?.url}
									</span>
								</td>
								<td>{idpKindLabel(p.kind)}</td>
								<td>
									<StatusChip
										small
										tone={p.enabled ? 'ok' : 'neutral'}
										label={p.enabled ? m.idp_status_enabled() : m.idp_status_disabled()}
									/>
								</td>
								<td class="text-ink-muted">
									{p.jitProvisioning
										? m.idp_jit_on({ role: roleLabel(p.defaultRole ?? '') })
										: m.idp_jit_off()}
								</td>
								<td class="text-right whitespace-nowrap">
									<button
										type="button"
										class="btn-ghost inline-grid size-8 place-items-center rounded-md"
										aria-label={m.idp_edit_label({ name: p.name })}
										disabled={!!p.licenseLocked}
										onclick={() => {
											editing = p;
											editOpen = true;
										}}
									>
										<Pencil class="size-4" aria-hidden="true" />
									</button>
									<Menu
										label={m.idp_more_actions({ name: p.name })}
										items={actions(p)}
										triggerClass="btn-ghost inline-grid size-8 place-items-center rounded-md align-middle"
									>
										{#snippet trigger()}<MoreHorizontal
												class="size-4"
												aria-hidden="true"
											/>{/snippet}
									</Menu>
								</td>
							</tr>
						{:else}
							<tr>
								<td colspan="5" class="py-8 text-center text-ink-muted">{m.idp_empty()}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</div>
	</section>
</div>

<IdentityProviderDialog bind:open={editOpen} provider={editing} onsaved={saved} />
<GroupMappingsDialog bind:open={mappingsOpen} provider={target} />
<IdentityProviderTestDialog bind:open={testOpen} provider={target} />

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.idp_delete_title({ name: target?.name ?? '' })}
	description={m.idp_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	{busy}
	onconfirm={confirmDelete}
/>
