<script lang="ts">
	import { Plus } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import TokenCreateDialog from './TokenCreateDialog.svelte';
	import TokenTable from './TokenTable.svelte';
	import { api, call, errorMessage, type ApiToken, type User } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		account,
		create = false
	}: {
		open?: boolean;
		account?: User;
		/** Open the "new token" dialog right away (after creating the account). */
		create?: boolean;
	} = $props();

	let tokens = $state<ApiToken[] | undefined>();
	let failure = $state('');
	let createOpen = $state(false);
	let revoking = $state<ApiToken | undefined>();
	let revokeOpen = $state(false);
	let busy = $state(false);

	async function load() {
		const a = account;
		if (!a) return;
		try {
			tokens = (
				await call(
					api.GET('/service-accounts/{userId}/tokens', { params: { path: { userId: a.id } } })
				)
			).sort((x, y) => y.createdAt.localeCompare(x.createdAt));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	onOpen(
		() => open && !!account,
		() => {
			tokens = undefined;
			void load();
			if (create) createOpen = true;
		}
	);

	function askRevoke(t: ApiToken) {
		revoking = t;
		revokeOpen = true;
	}

	async function confirmRevoke() {
		const t = revoking;
		const a = account;
		if (!t || !a) return;
		busy = true;
		try {
			await call(
				api.DELETE('/service-accounts/{userId}/tokens/{tokenId}', {
					params: { path: { userId: a.id, tokenId: t.id } }
				})
			);
			toasts.success(m.token_revoked());
			revokeOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.token_revoke_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.sa_tokens_title({ name: account?.username ?? '' })} size="xl">
	{#if failure}
		<Notice kind="error">{failure}</Notice>
	{:else if !tokens}
		<Spinner label={m.common_loading()} />
	{:else}
		<div class="overflow-x-auto rounded-lg border border-line">
			<TokenTable
				{tokens}
				caption={m.sa_tokens_title({ name: account?.username ?? '' })}
				onrevoke={askRevoke}
			/>
		</div>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_close()}
		</button>
		<button type="button" class="btn btn-primary" onclick={() => (createOpen = true)}>
			<Plus class="size-4" aria-hidden="true" />{m.token_create()}
		</button>
	{/snippet}
</Modal>

{#if account}
	{@const a = account}
	<TokenCreateDialog
		bind:open={createOpen}
		title={m.sa_token_new({ name: a.username })}
		description={m.sa_token_new_description()}
		service
		create={(body) =>
			call(
				api.POST('/service-accounts/{userId}/tokens', { params: { path: { userId: a.id } }, body })
			)}
		ondone={load}
	/>
{/if}

<ConfirmDialog
	bind:open={revokeOpen}
	title={m.token_revoke_title({ name: revoking?.name ?? '' })}
	description={m.token_revoke_description()}
	confirmLabel={m.token_revoke()}
	danger
	{busy}
	onconfirm={confirmRevoke}
/>
