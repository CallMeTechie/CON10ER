<script lang="ts">
	import { userLabel } from '#lib/users.ts';
	import { Link2, Unlink } from '@lucide/svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type IdentityProvider,
		type User,
		type UserIdentity
	} from '#lib/api/client.ts';
	import { idpKindLabel } from '#lib/idp.ts';
	import { companyLoginAdmin } from '#lib/cloud.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		user,
		onchange
	}: {
		open?: boolean;
		user?: User;
		onchange: () => void;
	} = $props();

	const id = $props.id();
	/** Providers of the server need settings:manage; administrators of a cloud tenant link its own. */
	const server = $derived(session.can('settings:manage'));
	const canLink = $derived(server || companyLoginAdmin());

	let identities = $state<UserIdentity[] | undefined>();
	let providers = $state<IdentityProvider[]>([]);
	let providerId = $state('');
	let externalId = $state('');
	let busy = $state(false);
	let failure = $state('');

	async function load(u: User) {
		try {
			identities = await call(
				api.GET('/users/{userId}/identities', { params: { path: { userId: u.id } } })
			);
		} catch (err) {
			failure = errorMessage(err);
			identities = [];
		}
	}

	onOpen(
		() => open && !!user,
		() => {
			const u = user;
			if (!u) return;
			identities = undefined;
			failure = '';
			providerId = '';
			externalId = '';
			void load(u);
			if (canLink) {
				providers = [];
				if (server)
					call(api.GET('/identity-providers'))
						.then((list) => (providers = [...providers, ...list]))
						.catch(() => undefined);
				if (companyLoginAdmin())
					call(api.GET('/cloud/workspace/sso'))
						.then((sso) => (providers = [...providers, ...sso.providers]))
						.catch(() => undefined);
			}
		}
	);

	async function link(e: SubmitEvent) {
		e.preventDefault();
		if (!user || !providerId || !externalId.trim()) return;
		busy = true;
		failure = '';
		try {
			await call(
				api.POST('/users/{userId}/identities', {
					params: { path: { userId: user.id } },
					body: { providerId, externalId: externalId.trim() }
				})
			);
			toasts.success(m.idp_identity_linked({ name: userLabel(user) }));
			externalId = '';
			await load(user);
			onchange();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function unlink(i: UserIdentity) {
		if (!user) return;
		busy = true;
		failure = '';
		try {
			await call(
				api.DELETE('/users/{userId}/identities/{identityId}', {
					params: { path: { userId: user.id, identityId: i.id } }
				})
			);
			toasts.success(m.idp_identity_unlinked({ provider: i.providerName }));
			await load(user);
			onchange();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={m.idp_identities_title({ name: user ? userLabel(user) : '' })}
	description={m.idp_identities_intro()}
	size="lg"
>
	<div class="flex flex-col gap-4">
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if !identities}
			<Spinner label={m.common_loading()} />
		{:else}
			<ul
				class="divide-y divide-line-soft rounded-lg border border-line"
				aria-label={m.idp_identities_list()}
			>
				{#each identities as i (i.id)}
					<li class="flex items-center gap-3 px-4 py-2.5 text-sm">
						<span class="min-w-0 flex-1">
							<span class="font-medium">{i.providerName}</span>
							<span class="text-ink-muted">· {idpKindLabel(i.providerKind)}</span>
							<span class="block truncate text-xs text-ink-faint" title={i.externalId}>
								{i.username} · {i.externalId}
							</span>
							<span class="block text-xs text-ink-faint">
								{#if i.lastLoginAt}
									<span title={formatDateTime(i.lastLoginAt)}>
										{m.idp_identity_last_login({ when: formatRelative(i.lastLoginAt) })}
									</span>
								{:else}
									{m.idp_identity_never()}
								{/if}
							</span>
						</span>
						{#if canLink}
							<button
								type="button"
								class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
								aria-label={m.idp_identity_unlink_label({ provider: i.providerName })}
								disabled={busy}
								onclick={() => unlink(i)}
							>
								<Unlink class="size-4" aria-hidden="true" />
							</button>
						{/if}
					</li>
				{:else}
					<li class="px-4 py-6 text-center text-sm text-ink-muted">{m.idp_identities_empty()}</li>
				{/each}
			</ul>
		{/if}

		{#if canLink && providers.length}
			<form class="flex flex-wrap items-end gap-2" onsubmit={link}>
				<div class="flex min-w-40 flex-1 flex-col gap-1.5">
					<label for="{id}-provider" class="text-sm font-medium">{m.idp_identity_provider()}</label>
					<select id="{id}-provider" class="input" bind:value={providerId}>
						<option value="" disabled>{m.binding_choose()}</option>
						{#each providers as p (p.id)}
							<option value={p.id}>{p.name}</option>
						{/each}
					</select>
				</div>
				<div class="flex min-w-56 flex-[2] flex-col gap-1.5">
					<label for="{id}-external" class="text-sm font-medium">
						{m.idp_identity_external_id()}
					</label>
					<input
						id="{id}-external"
						class="input"
						bind:value={externalId}
						autocomplete="off"
						spellcheck={false}
					/>
				</div>
				<button
					type="submit"
					class="btn btn-secondary"
					disabled={busy || !providerId || !externalId.trim()}
				>
					<Link2 class="size-4" aria-hidden="true" />{m.idp_identity_link()}
				</button>
			</form>
			<p class="text-xs text-ink-faint">
				{server ? m.idp_identity_external_hint() : m.csso_link_hint()}
			</p>
		{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-primary" onclick={() => (open = false)}>
			{m.common_done()}
		</button>
	{/snippet}
</Modal>
