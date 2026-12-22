<script lang="ts">
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Notice from './Notice.svelte';
	import SearchField from './SearchField.svelte';
	import Spinner from './Spinner.svelte';
	import TokenTable from './TokenTable.svelte';
	import { api, call, errorMessage, type ApiToken } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let tokens = $state<ApiToken[] | undefined>();
	let failure = $state('');
	let query = $state('');
	let kind = $state<'' | 'user' | 'service'>('');
	let showExpired = $state(true);
	let revoking = $state<ApiToken | undefined>();
	let revokeOpen = $state(false);
	let busy = $state(false);
	const id = $props.id();

	async function load() {
		try {
			tokens = (await call(api.GET('/api-tokens'))).sort((a, b) =>
				b.createdAt.localeCompare(a.createdAt)
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (tokens ?? []).filter(
			(t) =>
				(!kind || t.ownerKind === kind) &&
				(showExpired || !t.expired) &&
				(!q ||
					t.name.toLowerCase().includes(q) ||
					t.ownerName.toLowerCase().includes(q) ||
					t.prefix.toLowerCase().includes(q))
		);
	});

	function askRevoke(t: ApiToken) {
		revoking = t;
		revokeOpen = true;
	}

	async function confirmRevoke() {
		const t = revoking;
		if (!t) return;
		busy = true;
		try {
			await call(api.DELETE('/api-tokens/{tokenId}', { params: { path: { tokenId: t.id } } }));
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

<div class="flex flex-col gap-4">
	<p class="max-w-3xl text-sm text-ink-muted">{m.tokens_intro()}</p>
	<div class="flex flex-wrap items-end gap-3">
		<SearchField bind:value={query} label={m.tokens_search()} placeholder={m.tokens_search()} />
		<div class="flex flex-col gap-1">
			<label for="{id}-kind" class="text-xs font-medium text-ink-muted">
				{m.token_col_owner()}
			</label>
			<select id="{id}-kind" class="input h-10" bind:value={kind}>
				<option value="">{m.bindings_filter_all()}</option>
				<option value="user">{m.tokens_owner_users()}</option>
				<option value="service">{m.sa_caption()}</option>
			</select>
		</div>
		<label class="flex h-10 items-center gap-2 text-sm">
			<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={showExpired} />
			{m.tokens_show_expired()}
		</label>
	</div>

	{#if failure}<Notice kind="error" title={m.tokens_load_failed()}>{failure}</Notice>{/if}

	<div class="card relative overflow-x-auto">
		{#if !tokens}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<TokenTable tokens={visible} caption={m.tokens_caption()} showOwner onrevoke={askRevoke} />
		{/if}
	</div>
	<p class="sr-only" aria-live="polite">
		{tokens ? m.tokens_count({ count: visible.length }) : ''}
	</p>
</div>

<ConfirmDialog
	bind:open={revokeOpen}
	title={m.token_revoke_title({ name: revoking?.name ?? '' })}
	description={m.token_revoke_description()}
	confirmLabel={m.token_revoke()}
	danger
	{busy}
	onconfirm={confirmRevoke}
>
	{#if revoking}
		<p class="text-sm">{m.tokens_revoke_owner({ name: revoking.ownerName })}</p>
	{/if}
</ConfirmDialog>
