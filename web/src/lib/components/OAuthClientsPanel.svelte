<script lang="ts">
	import { Plug, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage, type OAuthGrant } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	type Grant = OAuthGrant;

	let { mcpUrl }: { mcpUrl: string } = $props();

	let grants = $state<Grant[] | undefined>();
	let failure = $state('');
	let revoking = $state<Grant | undefined>();
	let revokeOpen = $state(false);
	let busy = $state(false);
	const canTokens = $derived(session.can('token:manage'));

	async function load() {
		try {
			grants = await call(api.GET('/oauth/grants'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		if (canTokens) void load();
	});

	function askRevoke(g: Grant) {
		revoking = g;
		revokeOpen = true;
	}

	async function confirmRevoke() {
		const g = revoking;
		if (!g) return;
		busy = true;
		try {
			await call(api.DELETE('/oauth/grants/{grantId}', { params: { path: { grantId: g.id } } }));
			toasts.success(m.oauth_revoked());
			revokeOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.oauth_revoke_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<section class="card flex flex-col gap-4 p-5" aria-labelledby="oauth-clients-title">
	<div>
		<h2 id="oauth-clients-title" class="font-display text-base font-bold">
			{m.oauth_clients_title()}
		</h2>
		<p class="mt-1 max-w-[720px] text-[13px] text-ink-muted">{m.oauth_clients_intro()}</p>
	</div>
	{#if !canTokens}
		<p class="text-[13px] text-ink-muted">{m.oauth_clients_no_permission()}</p>
	{:else if failure}
		<Notice kind="error">{failure}</Notice>
	{:else if !grants}
		<Spinner label={m.common_loading()} />
	{:else}
		<div class="overflow-x-auto">
			<table class="data-table min-w-[860px]" data-testid="oauth-grants">
				<caption class="sr-only">{m.oauth_clients_title()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.oauth_col_client()}</th>
						<th scope="col">{m.oauth_col_account()}</th>
						<th scope="col">{m.oauth_col_approved()}</th>
						<th scope="col">{m.oauth_col_last_used()}</th>
						<th scope="col">{m.oauth_col_valid()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each grants as g (g.id)}
						<tr>
							<td>
								<span class="flex items-center gap-3">
									{#if g.client.logo}
										<img
											src={g.client.logo}
											alt=""
											class="size-8 shrink-0 rounded-lg border border-line object-contain p-0.5"
										/>
									{:else}
										<span
											class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-line bg-page"
											aria-hidden="true"
										>
											<Plug class="size-4 text-ink-muted" />
										</span>
									{/if}
									<span class="min-w-0">
										<span class="block font-medium">{g.client.name}</span>
										<span class="block font-mono text-xs text-ink-faint">{g.client.host}</span>
										<span class="block text-xs text-ink-faint">
											{m.oauth_redirect_to({ host: g.redirectHost })}
										</span>
									</span>
								</span>
							</td>
							<td class="font-mono text-[13px]">{g.serviceAccountName}</td>
							<td class="whitespace-nowrap text-ink-muted">
								<time datetime={g.createdAt} title={formatDateTime(g.createdAt)}>
									{formatRelative(g.createdAt)}
								</time>
								<span class="block text-xs">{m.oauth_by({ name: g.approvedBy })}</span>
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								{#if g.lastUsedAt}
									<time datetime={g.lastUsedAt} title={formatDateTime(g.lastUsedAt)}>
										{formatRelative(g.lastUsedAt)}
									</time>
									{#if g.lastUsedIp}<span class="block font-mono text-xs">{g.lastUsedIp}</span>{/if}
								{:else}
									{m.oauth_unused()}
								{/if}
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								<time datetime={g.expiresAt} title={formatDateTime(g.expiresAt)}>
									{formatRelative(g.expiresAt)}
								</time>
							</td>
							<td class="text-right">
								<button
									type="button"
									class="btn btn-secondary btn-sm"
									aria-label={m.oauth_revoke_label({ name: g.client.name })}
									onclick={() => askRevoke(g)}
								>
									<Trash2 class="size-3.5" aria-hidden="true" />{m.oauth_revoke()}
								</button>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="6" class="py-8 text-center text-ink-muted">
								{m.oauth_clients_empty({ url: mcpUrl })}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</section>

<ConfirmDialog
	bind:open={revokeOpen}
	title={m.oauth_revoke_title()}
	description={revoking ? m.oauth_revoke_text({ name: revoking.client.name }) : ''}
	confirmLabel={m.oauth_revoke()}
	danger
	{busy}
	onconfirm={confirmRevoke}
/>
